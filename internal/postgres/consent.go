package postgres

import (
	"context"

	"smart-campaign-composer/internal/app"
	"smart-campaign-composer/internal/domain"
)

func (s *Store) WithdrawConsent(ctx context.Context, userID int64, channel domain.Channel) error {
	tag, err := s.pool.Exec(ctx, `
		UPDATE users
		SET sms_consent   = sms_consent AND $2 <> 'sms',
		    email_consent = email_consent AND $2 <> 'email'
		WHERE id = $1`, userID, channel)
	if err == nil && tag.RowsAffected() == 0 {
		return app.ErrUserNotFound
	}
	return err
}
