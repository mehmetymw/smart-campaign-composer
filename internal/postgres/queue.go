package postgres

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"smart-campaign-composer/internal/app"
	"smart-campaign-composer/internal/domain"
)

const (
	// maxRunning is how many messages of a channel a worker works on at once. At 90 requests per
	// second a single worker keeps up as long as the provider answers within about 2 seconds.
	maxRunning   = 200
	claimSize    = 20
	idleWait     = 500 * time.Millisecond
	brokenWait   = time.Second
	claimTimeout = 5 * time.Second
	// claimPeriod is how long a worker may keep a message. It covers a whole request to the
	// provider, because the period starts again with every attempt.
	claimPeriod = time.Minute

	// slotInterval makes 90 slots per second. PostgreSQL counts in microseconds.
	slotInterval = time.Second/90 + time.Microsecond
	// slotLength is how late a request may leave. Together with as much delay on the way to the
	// provider, a second then still sees at most 100 requests.
	slotLength = 50 * time.Millisecond
)

// Consume takes waiting messages from the queue and hands them to handle, until ctx ends.
// It returns when handle is done with every message taken before, also with those it gets after ctx ended.
func (s *Store) Consume(ctx context.Context, handle func(context.Context, app.QueuedMessage)) {
	var channels sync.WaitGroup
	for _, channel := range domain.Channels() {
		channels.Go(func() { s.consumeChannel(ctx, channel, handle) })
	}
	channels.Wait()
}

func (s *Store) consumeChannel(ctx context.Context, channel domain.Channel, handle func(context.Context, app.QueuedMessage)) {
	var running sync.WaitGroup
	defer running.Wait()
	places := make(chan struct{}, maxRunning)
	for {
		// Wait for one free place and use the others that are free by then.
		select {
		case <-ctx.Done():
			return
		case places <- struct{}{}:
		}
		free := 1
		for free < claimSize && len(places) < maxRunning {
			places <- struct{}{}
			free++
		}

		messages, err := s.claimMessages(ctx, channel, free)
		for _, m := range messages {
			running.Go(func() {
				defer func() { <-places }()
				handle(ctx, m)
			})
		}
		for range free - len(messages) {
			<-places
		}
		switch {
		case err != nil:
			slog.Error("claim messages", "channel", channel, "error", err)
			sleep(ctx, brokenWait)
		case len(messages) == 0:
			sleep(ctx, idleWait)
		}
	}
}

func sleep(ctx context.Context, d time.Duration) {
	select {
	case <-ctx.Done():
	case <-time.After(d):
	}
}

// claimMessages takes messages that are due, including those whose worker has not finished in time.
// Other workers skip the rows it has locked. A paused channel has none that are due.
func (s *Store) claimMessages(ctx context.Context, channel domain.Channel, limit int) ([]app.QueuedMessage, error) {
	// A shutdown must not interrupt the claim: the rows could be marked without being handed out.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), claimTimeout)
	defer cancel()
	// A request that was on its way when the previous worker disappeared may have been accepted.
	rows, err := s.pool.Query(ctx, `
		WITH next AS (
			SELECT id FROM messages
			WHERE channel = $1 AND status IN ('pending', 'sending') AND available_at <= now()
			  AND (SELECT paused_until FROM send_slots WHERE channel = $1) <= now()
			ORDER BY available_at
			LIMIT $2
			FOR UPDATE SKIP LOCKED
		)
		UPDATE messages m
		SET status = 'sending', claim = m.claim + 1, available_at = now() + $3,
		    maybe_accepted = m.maybe_accepted OR m.requesting, requesting = false
		FROM next, campaigns c, campaign_contents t
		WHERE m.id = next.id AND c.id = m.campaign_id
		  AND t.campaign_id = m.campaign_id AND t.channel = m.channel
		RETURNING m.id::text, m.claim, m.attempts, m.first_attempt_at, m.maybe_accepted,
		          m.address, coalesce(m.first_name, ''), c.salutation, m.channel, t.subject, t.body`,
		channel, limit, claimPeriod)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (app.QueuedMessage, error) {
		var m app.QueuedMessage
		var first *time.Time
		err := row.Scan(&m.ID, &m.Number, &m.Attempts.Count, &first, &m.Attempts.MaybeAccepted,
			&m.Address, &m.FirstName, &m.Salutation, &m.Template.Channel, &m.Template.Subject, &m.Template.Body)
		if first != nil {
			m.Attempts.First = *first
		}
		return m, err
	})
}

func (s *Store) ReserveSlot(ctx context.Context, channel domain.Channel) (app.Slot, bool, error) {
	// Waiting for a connection must not count as time spent on the query.
	conn, err := s.pool.Acquire(ctx)
	if err != nil {
		return app.Slot{}, false, err
	}
	defer conn.Release()
	asked := time.Now()
	// All requests of a channel change this row one after another. Waiting for the disk each time
	// would make them late. The price: a database crash may forget the last slots and give them out again.
	var (
		start time.Time
		wait  time.Duration
	)
	err = conn.QueryRow(ctx, `
		UPDATE send_slots
		SET next_at = greatest(next_at, clock_timestamp()) + $2::interval
		FROM (SELECT set_config('synchronous_commit', 'off', true)) AS this_transaction
		WHERE channel = $1 AND paused_until <= clock_timestamp()
		RETURNING next_at - $2::interval, next_at - $2::interval - clock_timestamp()`, channel, slotInterval).Scan(&start, &wait)
	if errors.Is(err, pgx.ErrNoRows) {
		return app.Slot{}, false, nil
	}
	if err != nil {
		return app.Slot{}, false, err
	}
	// The database calculated the wait at some point between asked and now. The slot is a bit
	// shorter for that, so the request is on time either way.
	return app.Slot{Start: time.Now().Add(wait), End: asked.Add(wait + slotLength), OutboxStart: start}, true, nil
}

func (s *Store) PauseChannel(ctx context.Context, channel domain.Channel, wait time.Duration) error {
	_, err := s.pool.Exec(ctx, `
		UPDATE send_slots SET paused_until = greatest(paused_until, now() + $2) WHERE channel = $1`, channel, wait)
	return err
}

func (s *Store) StartAttempt(ctx context.Context, claim app.Claim, slot app.Slot) (domain.Attempts, bool, error) {
	var (
		attempts domain.Attempts
		first    *time.Time
		allowed  bool
	)
	// The worker waited by its own clock. If the clock of the database has jumped forward since,
	// newer slots overlap with this one, so it is given up like any slot that was missed.
	err := s.pool.QueryRow(ctx, `
		UPDATE messages m
		SET status = CASE
		        WHEN allowed THEN 'sending'
		        WHEN consent THEN 'pending'
		        WHEN m.maybe_accepted THEN 'uncertain'
		        ELSE 'skipped'
		    END,
		    reason           = CASE WHEN NOT consent THEN $3 END,
		    finished_at      = CASE WHEN NOT consent THEN now() END,
		    requesting       = allowed,
		    attempts         = m.attempts + allowed::int,
		    first_attempt_at = CASE WHEN allowed THEN coalesce(m.first_attempt_at, now()) ELSE m.first_attempt_at END,
		    available_at     = CASE WHEN allowed THEN now() + $4 ELSE now() END
		FROM (
			SELECT u.id AS user_id, s.channel, c.consent, c.consent AND s.paused_until <= now() AND now() < $5 AS allowed
			FROM users u
			CROSS JOIN LATERAL (VALUES ('sms', u.sms_consent), ('email', u.email_consent)) AS c (channel, consent)
			JOIN send_slots s ON s.channel = c.channel
		) AS now_is
		WHERE m.id = $1 AND m.claim = $2 AND m.status = 'sending'
		  AND now_is.user_id = m.user_id AND now_is.channel = m.channel
		RETURNING m.attempts, m.first_attempt_at, m.maybe_accepted, allowed`,
		claim.ID, claim.Number, app.ReasonNoConsent, claimPeriod, slot.OutboxStart.Add(slotLength)).
		Scan(&attempts.Count, &first, &attempts.MaybeAccepted, &allowed)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.Attempts{}, false, app.ErrClaimLost
	}
	if first != nil {
		attempts.First = *first
	}
	return attempts, allowed, err
}

func (s *Store) CancelAttempt(ctx context.Context, claim app.Claim, first time.Time) error {
	return s.updateClaimed(ctx, `
		UPDATE messages SET attempts = attempts - 1, first_attempt_at = $3, requesting = false
		WHERE id = $1 AND claim = $2 AND requesting`,
		claim.ID, claim.Number, pgtype.Timestamptz{Time: first, Valid: !first.IsZero()})
}

func (s *Store) Requeue(ctx context.Context, claim app.Claim, maybeAccepted bool, wait time.Duration) error {
	return s.updateClaimed(ctx, `
		UPDATE messages
		SET status = 'pending', requesting = false, maybe_accepted = maybe_accepted OR $3, available_at = now() + $4
		WHERE id = $1 AND claim = $2 AND status = 'sending'`, claim.ID, claim.Number, maybeAccepted, wait)
}

func (s *Store) FinishMessage(ctx context.Context, claim app.Claim, status app.MessageStatus, reason app.MessageReason) error {
	return s.updateClaimed(ctx, `
		UPDATE messages
		SET status = $3, reason = nullif($4, ''), finished_at = now(), requesting = false,
		    maybe_accepted = maybe_accepted OR $3 = 'uncertain'
		WHERE id = $1 AND claim = $2 AND status = 'sending'`, claim.ID, claim.Number, status, reason)
}

func (s *Store) updateClaimed(ctx context.Context, sql string, args ...any) error {
	tag, err := s.pool.Exec(ctx, sql, args...)
	if err == nil && tag.RowsAffected() == 0 {
		return app.ErrClaimLost
	}
	return err
}

func (s *Store) Stats(ctx context.Context, id string) (app.Stats, error) {
	campaign, err := s.Campaign(ctx, id)
	if err != nil {
		return nil, err
	}
	stats := app.Stats{}
	if campaign.Preview != nil {
		for _, channel := range campaign.Preview.Channels {
			stats[channel] = &app.ChannelStats{Messages: map[app.MessageStatus]int{}}
		}
	}
	rows, err := s.pool.Query(ctx, `
		SELECT channel, status, coalesce(reason, ''), count(*) FROM messages
		WHERE campaign_id = $1 GROUP BY channel, status, reason ORDER BY channel, status, reason`, campaign.ID)
	if err != nil {
		return nil, err
	}
	var (
		channel domain.Channel
		status  app.MessageStatus
		reason  app.MessageReason
		n       int
	)
	_, err = pgx.ForEachRow(rows, []any{&channel, &status, &reason, &n}, func() error {
		stats[channel].Messages[status] += n
		if reason != "" {
			stats[channel].Reasons = append(stats[channel].Reasons, app.ReasonCount{Status: status, Reason: reason, Count: n})
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	rows, err = s.pool.Query(ctx, `SELECT channel, paused_until - now() FROM send_slots WHERE paused_until > now()`)
	if err != nil {
		return nil, err
	}
	var pause time.Duration
	_, err = pgx.ForEachRow(rows, []any{&channel, &pause}, func() error {
		if stats[channel] != nil {
			stats[channel].Pause = pause
		}
		return nil
	})
	return stats, err
}

// Queue counts a message as waiting under the same condition as claimMessages, but also if its
// channel is paused.
func (s *Store) Queue(ctx context.Context) (app.Queue, error) {
	queue := app.Queue{}
	for _, channel := range domain.Channels() {
		queue[channel] = app.ChannelQueue{Messages: map[app.MessageStatus]int{}}
	}
	rows, err := s.pool.Query(ctx, `
		SELECT channel, status, count(*),
		       coalesce(now() - min(available_at) FILTER (
		           WHERE status IN ('pending', 'sending') AND available_at <= now()), '0')
		FROM messages GROUP BY channel, status`)
	if err != nil {
		return nil, err
	}
	var (
		channel domain.Channel
		status  app.MessageStatus
		n       int
		waiting time.Duration
	)
	_, err = pgx.ForEachRow(rows, []any{&channel, &status, &n, &waiting}, func() error {
		state := queue[channel]
		state.Messages[status] = n
		state.OldestWaiting = max(state.OldestWaiting, waiting)
		queue[channel] = state
		return nil
	})
	return queue, err
}
