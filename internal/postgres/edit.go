package postgres

import (
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

	"smart-campaign-composer/internal/app"
)

// EditDraft locks the campaign, so an edit and an approval of the same version cannot both succeed.
func (s *Store) EditDraft(ctx context.Context, id string, version int, now time.Time, edit func(app.Campaign) (app.Campaign, error)) (app.Campaign, error) {
	var edited app.Campaign
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		campaign, err := readCampaign(ctx, tx, id, true)
		if err != nil {
			return err
		}
		if campaign.Version != version {
			return app.ErrStaleVersion
		}
		if campaign.Status != app.Draft {
			return app.ErrNotDraft
		}
		if edited, err = edit(campaign); err != nil {
			return err
		}
		if edited.Version == campaign.Version {
			return nil
		}
		if !slices.Equal(edited.Preview.Channels, campaign.Preview.Channels) {
			edited.Preview.Audience, err = countAudience(ctx, tx, edited.Preview.Rule, edited.Preview.Channels, now)
			if err != nil {
				return fmt.Errorf("count audience: %w", err)
			}
		}
		audience := edited.Preview.Audience
		if _, err := tx.Exec(ctx, `
			UPDATE campaigns
			SET version = $2, salutation = $3, channels = $4,
			    audience_total = $5, audience_sms = $6, audience_email = $7
			WHERE id = $1`,
			campaign.ID, edited.Version, edited.Content.Salutation, edited.Preview.Channels,
			audience.Total, audience.SMS, audience.Email); err != nil {
			return err
		}
		for _, m := range edited.Content.Messages {
			if _, err := tx.Exec(ctx, `
				UPDATE campaign_contents SET subject = $3, body = $4, edited = $5
				WHERE campaign_id = $1 AND channel = $2`,
				campaign.ID, m.Channel, m.Subject, m.Body, m.Edited); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return app.Campaign{}, err
	}
	return edited, nil
}
