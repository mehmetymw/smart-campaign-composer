package postgres

import (
	"context"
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
)

// Consume takes waiting messages from the queue and hands them to handle, until ctx ends.
// Messages that were already taken are finished first.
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
			running.Go(func() { handle(context.WithoutCancel(ctx), m) })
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

// claimMessages marks messages as being sent. Other workers skip the rows it has locked.
func (s *Store) claimMessages(ctx context.Context, limit int) ([]app.QueuedMessage, error) {
	// A shutdown must not interrupt the claim: the rows could be marked without being handed out.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), claimTimeout)
	defer cancel()
	rows, err := s.pool.Query(ctx, `
		WITH next AS (
			SELECT id FROM messages
			WHERE status = 'pending' AND available_at <= now()
			ORDER BY available_at
			LIMIT $1
			FOR UPDATE SKIP LOCKED
		)
		UPDATE messages m SET status = 'sending'
		FROM next, campaigns c, campaign_contents t
		WHERE m.id = next.id AND c.id = m.campaign_id
		  AND t.campaign_id = m.campaign_id AND t.channel = m.channel
		RETURNING m.id::text, m.address, coalesce(m.first_name, ''), c.salutation, m.channel, t.subject, t.body`, limit)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (app.QueuedMessage, error) {
		var m app.QueuedMessage
		err := row.Scan(&m.ID, &m.Address, &m.FirstName, &m.Salutation,
			&m.Template.Channel, &m.Template.Subject, &m.Template.Body)
		return m, err
	})
}

func (s *Store) StartAttempt(ctx context.Context, messageID string) (bool, error) {
	var allowed bool
	err := s.pool.QueryRow(ctx, `
		UPDATE messages m
		SET status      = CASE WHEN consent.given THEN 'sending' ELSE 'skipped' END,
		    reason      = CASE WHEN consent.given THEN NULL ELSE $2 END,
		    finished_at = CASE WHEN consent.given THEN NULL ELSE now() END
		FROM (
			SELECT u.id AS user_id, c.channel, c.given
			FROM users u CROSS JOIN LATERAL (VALUES
				('sms', u.sms_consent), ('email', u.email_consent)
			) AS c (channel, given)
		) AS consent
		WHERE m.id = $1 AND m.status = 'sending'
		  AND consent.user_id = m.user_id AND consent.channel = m.channel
		RETURNING consent.given`, messageID, app.ReasonNoConsent).Scan(&allowed)
	return allowed, err
}

func (s *Store) FinishMessage(ctx context.Context, messageID string, status app.MessageStatus, reason app.MessageReason) error {
	tag, err := s.pool.Exec(ctx, `
		UPDATE messages SET status = $2, reason = nullif($3, ''), finished_at = now()
		WHERE id = $1 AND status = 'sending'`, messageID, status, reason)
	return expectOneRow(tag.RowsAffected(), err)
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
