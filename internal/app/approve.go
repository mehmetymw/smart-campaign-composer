package app

import (
	"context"
	"errors"
	"slices"

	"smart-campaign-composer/internal/domain"
)

var (
	// ErrStaleVersion means the approved or edited version is not the one on record any more.
	ErrStaleVersion = errors.New("campaign version is stale")
	ErrNotDraft     = errors.New("campaign is not a draft")
	// ErrAudienceChanged means the counts differ from the preview. The new ones are saved.
	ErrAudienceChanged    = errors.New("audience counts changed")
	ErrWarningNotAccepted = errors.New("a warning is not accepted")
)

// Blocker is a reason why a draft cannot be approved.
type Blocker struct {
	Reason BlockerReason
	// Problem is set for BlockerContent.
	Problem domain.Problem
}

type BlockerReason string

const (
	BlockerNoChannel      BlockerReason = "no_channel"
	BlockerMissingContent BlockerReason = "missing_content"
	BlockerContent        BlockerReason = "content"
	BlockerNoRecipients   BlockerReason = "no_recipients"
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
	if c.Preview != nil && len(c.Preview.Channels) > 0 && c.Preview.Audience.Total == 0 {
		blockers = append(blockers, Blocker{Reason: BlockerNoRecipients})
	}
	return blockers
}

// contentBlockers looks at the selected channels only.
func (c Campaign) contentBlockers() []Blocker {
	if c.Preview == nil || len(c.Preview.Channels) == 0 {
		return []Blocker{{Reason: BlockerNoChannel}}
	}
	if c.Content == nil {
		return []Blocker{{Reason: BlockerMissingContent}}
	}
	var blockers []Blocker
	for _, channel := range c.Preview.Channels {
		if _, ok := c.Content.Message(channel); !ok {
			blockers = append(blockers, Blocker{Reason: BlockerMissingContent})
			break
		}
	}
	for _, problem := range c.Content.Problems(c.Request, c.Preview.Channels) {
		blockers = append(blockers, Blocker{Reason: BlockerContent, Problem: problem})
	}
	return blockers
}

// Warnings lists what the marketer has to accept to approve the draft. It is empty for other
// campaigns.
func (c Campaign) Warnings() []domain.Warning {
	if c.Status != Draft || c.Preview == nil || c.Content == nil {
		return nil
	}
	return c.Content.Warnings(c.Request, c.Preview.Channels)
}

// Approve starts the campaign if the given version is still what the marketer would see and
// accepted has the ID of every warning. Approving the same version again returns the running
// campaign.
func (c *Campaigns) Approve(ctx context.Context, id string, version int, accepted []string) (Campaign, error) {
	return c.store.Approve(ctx, id, version, c.now(), func(campaign Campaign) error {
		// Whether anyone is left is only known after the store has counted again.
		if blockers := campaign.contentBlockers(); len(blockers) > 0 {
			return &BlockedError{blockers}
		}
		for _, warning := range campaign.Warnings() {
			if !slices.Contains(accepted, warning.ID()) {
				return ErrWarningNotAccepted
			}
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

func (c *Campaigns) Queue(ctx context.Context) (Queue, error) {
	return c.store.Queue(ctx)
}
