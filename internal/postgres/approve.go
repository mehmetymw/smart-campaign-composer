package postgres

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"smart-campaign-composer/internal/app"
)

// Approve locks the campaign, checks it, and writes one message per user and channel.
// It is one transaction, so what is checked is what gets approved.
func (s *Store) Approve(ctx context.Context, id string, version int, now time.Time, check func(app.Campaign) error) (app.Campaign, error) {
	var campaign app.Campaign
	// The new counts have to be committed, so this result must not roll the transaction back.
	audienceChanged := false
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var err error
		if campaign, err = readCampaign(ctx, tx, id, true); err != nil {
			return err
		}
		if campaign.Version != version {
			return app.ErrStaleVersion
		}
		if campaign.Status == app.Approved {
			return nil
		}
		if campaign.Status != app.Draft {
			return app.ErrNotDraft
		}
		if err := check(campaign); err != nil {
			return err
		}

		savepoint, err := tx.Begin(ctx)
		if err != nil {
			return err
		}
		audience, err := insertMessages(ctx, savepoint, campaign, now)
		if err != nil {
			return fmt.Errorf("insert messages: %w", err)
		}
		if audience == campaign.Preview.Audience && audience.Total > 0 {
			if err := savepoint.Commit(ctx); err != nil {
				return err
			}
			campaign.Status = app.Approved
			_, err := tx.Exec(ctx, "UPDATE campaigns SET status = 'approved' WHERE id = $1", campaign.ID)
			return err
		}

		if err := savepoint.Rollback(ctx); err != nil {
			return err
		}
		if audience == campaign.Preview.Audience {
			return &app.BlockedError{Blockers: []app.Blocker{{Reason: app.BlockerNoRecipients}}}
		}
		audienceChanged = true
		campaign.Preview.Audience = audience
		campaign.Version++
		_, err = tx.Exec(ctx, `
			UPDATE campaigns
			SET version = $2, audience_total = $3, audience_sms = $4, audience_email = $5
			WHERE id = $1`,
			campaign.ID, campaign.Version, audience.Total, audience.SMS, audience.Email)
		return err
	})
	if err != nil {
		return app.Campaign{}, err
	}
	if audienceChanged {
		return campaign, app.ErrAudienceChanged
	}
	return campaign, nil
}

// insertMessages fixes the audience and counts it from the rows it has written.
func insertMessages(ctx context.Context, tx pgx.Tx, campaign app.Campaign, now time.Time) (app.Audience, error) {
	q := &query{}
	segment, err := segmentCondition(q, campaign.Preview.Rule, now)
	if err != nil {
		return app.Audience{}, err
	}
	sms, email := reachable(q, campaign.Preview.Channels)
	var a app.Audience
	err = tx.QueryRow(ctx, `
		WITH written AS (
			INSERT INTO messages (campaign_id, user_id, channel, first_name, address)
			SELECT `+q.arg(campaign.ID)+`::uuid, u.id, c.channel, u.first_name, c.address
			FROM users u
			CROSS JOIN LATERAL (VALUES
				('sms', u.phone, `+sms+`),
				('email', u.email, `+email+`)
			) AS c (channel, address, wanted)
			WHERE c.wanted AND `+segment+`
			RETURNING user_id, channel
		)
		SELECT count(DISTINCT user_id),
		       count(*) FILTER (WHERE channel = 'sms'),
		       count(*) FILTER (WHERE channel = 'email')
		FROM written`, q.args...).Scan(&a.Total, &a.SMS, &a.Email)
	return a, err
}
