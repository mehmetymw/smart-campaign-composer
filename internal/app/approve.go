package app

import (
	"context"
	"errors"
	"slices"

	"smart-campaign-composer/internal/domain"
)

var (
	// ErrStaleVersion means the approved version is not the one on record any more.
	ErrStaleVersion = errors.New("campaign version is stale")
	ErrNotDraft     = errors.New("campaign is not a draft")
	// ErrAudienceChanged means the counts differ from the preview. The new ones are saved.
	ErrAudienceChanged = errors.New("audience counts changed")
)

// Blocker is a reason why a draft cannot be approved.
type Blocker string

const (
	BlockerNoChannel      Blocker = "no_channel"
	BlockerMissingContent Blocker = "missing_content"
	BlockerNoRecipients   Blocker = "no_recipients"
)

// BlockedError rejects an approval.
type BlockedError struct {
	Blockers []Blocker
}

func (e *BlockedError) Error() string { return "approval is blocked" }

// Blockers lists what keeps the draft from being approved. It is empty for other campaigns.
func (c Campaign) Blockers() []Blocker {
	if c.Status != Draft {
		return nil
	}
	blockers := c.contentBlockers()
	if c.Preview != nil && c.Preview.Audience.Total == 0 && !slices.Contains(blockers, BlockerNoChannel) {
		blockers = append(blockers, BlockerNoRecipients)
	}
	return blockers
}

func (c Campaign) contentBlockers() []Blocker {
	if c.Preview == nil || len(c.Preview.Channels) == 0 {
		return []Blocker{BlockerNoChannel}
	}
	for _, channel := range c.Preview.Channels {
		written := c.Content != nil && slices.ContainsFunc(c.Content.Messages, func(m domain.Message) bool {
			return m.Channel == channel
		})
		if !written {
			return []Blocker{BlockerMissingContent}
		}
	}
	return nil
}

// Approve starts the campaign if the given version is still what the marketer would see.
// Approving the same version again returns the running campaign.
func (c *Campaigns) Approve(ctx context.Context, id string, version int) (Campaign, error) {
	return c.store.Approve(ctx, id, version, c.now(), func(campaign Campaign) error {
		// Whether anyone is left is only known after the store has counted again.
		if blockers := campaign.contentBlockers(); len(blockers) > 0 {
			return &BlockedError{blockers}
		}
		return nil
	})
}

// WithdrawConsent also stops messages that are already queued: every attempt checks the consent.
func (c *Campaigns) WithdrawConsent(ctx context.Context, userID int64, channel domain.Channel) error {
	return c.store.WithdrawConsent(ctx, userID, channel)
}

func (c *Campaigns) Stats(ctx context.Context, id string) (Stats, error) {
	return c.store.Stats(ctx, id)
}
