package postgres

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"smart-campaign-composer/internal/app"
	"smart-campaign-composer/internal/domain"
)

// Store implements app.Store.
type Store struct {
	pool *pgxpool.Pool
}

func NewStore(pool *pgxpool.Pool) *Store {
	return &Store{pool: pool}
}

func (s *Store) CreateCampaign(ctx context.Context, request, llm string) (app.Campaign, error) {
	c := app.Campaign{Request: request, LLM: llm}
	err := s.pool.QueryRow(ctx, `
		INSERT INTO campaigns (request, llm) VALUES ($1, $2)
		RETURNING id::text, created_at, status, version`,
		request, llm).Scan(&c.ID, &c.CreatedAt, &c.Status, &c.Version)
	return c, err
}

func (s *Store) Campaign(ctx context.Context, id string) (app.Campaign, error) {
	var key pgtype.UUID
	if err := key.Scan(id); err != nil {
		return app.Campaign{}, app.ErrNotFound
	}
	var (
		c                 app.Campaign
		reason            *app.Reason
		rule              *domain.Rule
		channels          []domain.Channel
		total, sms, email *int
		salutation        *string
	)
	err := s.pool.QueryRow(ctx, `
		SELECT id::text, created_at, request, llm, status, reason, version,
		       rule, channels, audience_total, audience_sms, audience_email, salutation
		FROM campaigns WHERE id = $1`, key).
		Scan(&c.ID, &c.CreatedAt, &c.Request, &c.LLM, &c.Status, &reason, &c.Version,
			&rule, &channels, &total, &sms, &email, &salutation)
	if errors.Is(err, pgx.ErrNoRows) {
		return app.Campaign{}, app.ErrNotFound
	}
	if err != nil {
		return app.Campaign{}, err
	}
	if reason != nil {
		c.Reason = *reason
	}
	if rule != nil {
		c.Preview = &app.Preview{
			Rule: *rule, Channels: channels, Audience: app.Audience{Total: *total, SMS: *sms, Email: *email},
		}
	}
	if salutation != nil {
		// SMS comes first, as in domain.Channels.
		rows, err := s.pool.Query(ctx, `
			SELECT channel, subject, body FROM campaign_contents
			WHERE campaign_id = $1 ORDER BY channel DESC`, key)
		if err != nil {
			return app.Campaign{}, err
		}
		messages, err := pgx.CollectRows(rows, pgx.RowToStructByPos[domain.Message])
		if err != nil {
			return app.Campaign{}, err
		}
		c.Content = &domain.Content{Salutation: *salutation, Messages: messages}
	}
	return c, nil
}

func (s *Store) Campaigns(ctx context.Context) ([]app.CampaignSummary, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT id::text, created_at, request, status FROM campaigns ORDER BY created_at DESC, id LIMIT 50`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[app.CampaignSummary])
}

func (s *Store) SavePreview(ctx context.Context, id string, rule domain.Rule, now time.Time) error {
	channels := rule.SelectedChannels()
	audience, err := s.countAudience(ctx, rule, channels, now)
	if err != nil {
		return fmt.Errorf("count audience: %w", err)
	}
	tag, err := s.pool.Exec(ctx, `
		UPDATE campaigns
		SET rule = $2, channels = $3, audience_total = $4, audience_sms = $5, audience_email = $6
		WHERE id = $1 AND status = 'preparing'`,
		id, rule, channels, audience.Total, audience.SMS, audience.Email)
	return expectOneRow(tag.RowsAffected(), err)
}

func (s *Store) countAudience(ctx context.Context, rule domain.Rule, channels []domain.Channel, now time.Time) (app.Audience, error) {
	q := &query{}
	segment, err := segmentCondition(q, rule, now)
	if err != nil {
		return app.Audience{}, err
	}
	sms, email := reachable(q, channels)
	var a app.Audience
	err = s.pool.QueryRow(ctx, `
		SELECT count(*) FILTER (WHERE `+sms+` OR `+email+`),
		       count(*) FILTER (WHERE `+sms+`),
		       count(*) FILTER (WHERE `+email+`)
		FROM users u WHERE `+segment, q.args...).Scan(&a.Total, &a.SMS, &a.Email)
	return a, err
}

func (s *Store) SaveContent(ctx context.Context, id string, content domain.Content) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `
			UPDATE campaigns SET status = 'draft', salutation = $2
			WHERE id = $1 AND status = 'preparing' AND rule IS NOT NULL`, id, content.Salutation)
		if err := expectOneRow(tag.RowsAffected(), err); err != nil {
			return err
		}
		for _, m := range content.Messages {
			if _, err := tx.Exec(ctx, `
				INSERT INTO campaign_contents (campaign_id, channel, subject, body) VALUES ($1, $2, $3, $4)`,
				id, m.Channel, m.Subject, m.Body); err != nil {
				return err
			}
		}
		return nil
	})
}

func (s *Store) EndPreparation(ctx context.Context, id string, status app.Status, reason app.Reason) error {
	tag, err := s.pool.Exec(ctx, `
		UPDATE campaigns SET status = $2, reason = $3 WHERE id = $1 AND status = 'preparing'`,
		id, status, reason)
	return expectOneRow(tag.RowsAffected(), err)
}

// expectOneRow reports an update that hit nothing because the campaign is no longer preparing.
func expectOneRow(affected int64, err error) error {
	if err == nil && affected != 1 {
		return errors.New("campaign is not being prepared")
	}
	return err
}
