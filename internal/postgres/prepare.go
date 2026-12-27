package postgres

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"smart-campaign-composer/internal/app"
	"smart-campaign-composer/internal/domain"
)

func (s *Store) CreateCampaign(ctx context.Context, request, llm string, limit time.Duration) (app.Campaign, error) {
	c := app.Campaign{Request: request, LLM: llm}
	err := s.pool.QueryRow(ctx, `
		INSERT INTO campaigns (request, llm, prepare_until) VALUES ($1, $2, now() + $3::interval)
		RETURNING id::text, created_at, status, version, preparation`,
		request, llm, limit).Scan(&c.ID, &c.CreatedAt, &c.Status, &c.Version, &c.Preparation)
	return c, err
}

func (s *Store) StartPreparation(ctx context.Context, id string, version int, llm string, limit time.Duration) (app.Campaign, error) {
	var campaign app.Campaign
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var err error
		if campaign, err = readCampaign(ctx, tx, id, true); err != nil {
			return err
		}
		if campaign.Version != version {
			return app.ErrStaleVersion
		}
		if !campaign.CanPrepare() {
			return app.ErrCannotPrepare
		}
		if _, err := tx.Exec(ctx, "DELETE FROM campaign_contents WHERE campaign_id = $1", campaign.ID); err != nil {
			return err
		}
		campaign.LLM, campaign.Reason, campaign.Content = llm, "", nil
		return tx.QueryRow(ctx, `
			UPDATE campaigns
			SET status = 'preparing', reason = NULL, llm = $2, salutation = NULL, version = version + 1,
			    preparation = preparation + 1, prepare_until = now() + $3::interval
			WHERE id = $1
			RETURNING status, version, preparation`,
			campaign.ID, llm, limit).Scan(&campaign.Status, &campaign.Version, &campaign.Preparation)
	})
	if err != nil {
		return app.Campaign{}, err
	}
	return campaign, nil
}

func (s *Store) SavePreview(ctx context.Context, p app.Preparation, rule domain.Rule, now time.Time) error {
	channels := rule.SelectedChannels()
	audience, err := countAudience(ctx, s.pool, rule, channels, now)
	if err != nil {
		return fmt.Errorf("count audience: %w", err)
	}
	return ifPreparing(s.pool.Exec(ctx, `
		UPDATE campaigns
		SET rule = $3, channels = $4, audience_total = $5, audience_sms = $6, audience_email = $7
		WHERE id = $1 AND preparation = $2 AND status = 'preparing'`,
		p.CampaignID, p.Number, rule, channels, audience.Total, audience.SMS, audience.Email))
}

func (s *Store) SaveContent(ctx context.Context, p app.Preparation, content domain.Content) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if err := ifPreparing(tx.Exec(ctx, `
			UPDATE campaigns SET status = 'draft', salutation = $3
			WHERE id = $1 AND preparation = $2 AND status = 'preparing' AND rule IS NOT NULL`,
			p.CampaignID, p.Number, content.Salutation)); err != nil {
			return err
		}
		for _, m := range content.Messages {
			if _, err := tx.Exec(ctx, `
				INSERT INTO campaign_contents (campaign_id, channel, subject, body) VALUES ($1, $2, $3, $4)`,
				p.CampaignID, m.Channel, m.Subject, m.Body); err != nil {
				return err
			}
		}
		return nil
	})
}

func (s *Store) EndPreparation(ctx context.Context, p app.Preparation, status app.Status, reason app.Reason, rule *domain.Rule) error {
	return ifPreparing(s.pool.Exec(ctx, `
		UPDATE campaigns SET status = $3, reason = $4, rule = coalesce($5, rule)
		WHERE id = $1 AND preparation = $2 AND status = 'preparing'`,
		p.CampaignID, p.Number, status, reason, rule))
}

func (s *Store) FailExpiredPreparations(ctx context.Context) (int, error) {
	tag, err := s.pool.Exec(ctx, `
		UPDATE campaigns SET status = 'failed', reason = $1
		WHERE status = 'preparing' AND prepare_until < now()`, app.ReasonTimeout)
	return int(tag.RowsAffected()), err
}

// ifPreparing turns an update that found no row into ErrPreparationOver.
func ifPreparing(tag pgconn.CommandTag, err error) error {
	if err == nil && tag.RowsAffected() == 0 {
		return app.ErrPreparationOver
	}
	return err
}
