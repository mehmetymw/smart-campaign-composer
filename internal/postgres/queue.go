package postgres

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"

	"smart-campaign-composer/internal/app"
	"smart-campaign-composer/internal/domain"
)

const (
	claimSize    = 20
	idleWait     = 500 * time.Millisecond
	brokenWait   = time.Second
	claimTimeout = 5 * time.Second
	// claimPeriod is how long a worker may keep a message. It covers a whole request to the
	// provider, because the period starts again with every attempt.
	claimPeriod = time.Minute
)

// Consume takes waiting messages from the queue and hands them to handle, until ctx ends.
// It returns when handle is done with every message taken before, also with those it gets after ctx ended.
func (s *Store) Consume(ctx context.Context, handle func(context.Context, app.QueuedMessage)) {
	for ctx.Err() == nil {
		messages, err := s.claimMessages(ctx, claimSize)
		if err != nil {
			if ctx.Err() == nil {
				slog.Error("claim messages", "error", err)
			}
			sleep(ctx, brokenWait)
			continue
		}
		if len(messages) == 0 {
			sleep(ctx, idleWait)
			continue
		}
		var running sync.WaitGroup
		for _, m := range messages {
			running.Go(func() { handle(ctx, m) })
		}
		running.Wait()
	}
}

func sleep(ctx context.Context, d time.Duration) {
	select {
	case <-ctx.Done():
	case <-time.After(d):
	}
}

// claimMessages takes messages that are due, including those whose worker has not finished in time.
// Other workers skip the rows it has locked.
func (s *Store) claimMessages(ctx context.Context, limit int) ([]app.QueuedMessage, error) {
	// A shutdown must not interrupt the claim: the rows could be marked without being handed out.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), claimTimeout)
	defer cancel()
	// A request that was on its way when the previous worker disappeared may have been accepted.
	rows, err := s.pool.Query(ctx, `
		WITH next AS (
			SELECT id FROM messages
			WHERE status IN ('pending', 'sending') AND available_at <= now()
			ORDER BY available_at
			LIMIT $1
			FOR UPDATE SKIP LOCKED
		)
		UPDATE messages m
		SET status = 'sending', claim = m.claim + 1, available_at = now() + $2,
		    maybe_accepted = m.maybe_accepted OR m.requesting, requesting = false
		FROM next, campaigns c, campaign_contents t
		WHERE m.id = next.id AND c.id = m.campaign_id
		  AND t.campaign_id = m.campaign_id AND t.channel = m.channel
		RETURNING m.id::text, m.claim, m.attempts, m.first_attempt_at, m.maybe_accepted,
		          m.address, coalesce(m.first_name, ''), c.salutation, m.channel, t.subject, t.body`,
		limit, claimPeriod)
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

func (s *Store) StartAttempt(ctx context.Context, claim app.Claim) (domain.Attempts, bool, error) {
	var (
		attempts domain.Attempts
		first    *time.Time
		allowed  bool
	)
	err := s.pool.QueryRow(ctx, `
		UPDATE messages m
		SET status = CASE
		        WHEN consent.given THEN 'sending'
		        WHEN m.maybe_accepted THEN 'uncertain'
		        ELSE 'skipped'
		    END,
		    reason           = CASE WHEN NOT consent.given THEN $3 END,
		    finished_at      = CASE WHEN NOT consent.given THEN now() END,
		    requesting       = consent.given,
		    attempts         = m.attempts + consent.given::int,
		    first_attempt_at = CASE WHEN consent.given THEN coalesce(m.first_attempt_at, now()) ELSE m.first_attempt_at END,
		    available_at     = now() + $4
		FROM (
			SELECT u.id AS user_id, c.channel, c.given
			FROM users u CROSS JOIN LATERAL (VALUES
				('sms', u.sms_consent), ('email', u.email_consent)
			) AS c (channel, given)
		) AS consent
		WHERE m.id = $1 AND m.claim = $2 AND m.status = 'sending'
		  AND consent.user_id = m.user_id AND consent.channel = m.channel
		RETURNING m.attempts, m.first_attempt_at, m.maybe_accepted, consent.given`,
		claim.ID, claim.Number, app.ReasonNoConsent, claimPeriod).
		Scan(&attempts.Count, &first, &attempts.MaybeAccepted, &allowed)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.Attempts{}, false, app.ErrClaimLost
	}
	if first != nil {
		attempts.First = *first
	}
	return attempts, allowed, err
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
			stats[channel] = map[app.MessageStatus]int{}
		}
	}
	rows, err := s.pool.Query(ctx, `
		SELECT channel, status, count(*) FROM messages WHERE campaign_id = $1 GROUP BY channel, status`, campaign.ID)
	if err != nil {
		return nil, err
	}
	var (
		channel domain.Channel
		status  app.MessageStatus
		n       int
	)
	_, err = pgx.ForEachRow(rows, []any{&channel, &status, &n}, func() error {
		stats[channel][status] = n
		return nil
	})
	return stats, err
}
