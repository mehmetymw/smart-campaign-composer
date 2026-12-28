// Package app runs the campaign steps. It reaches the database and the LLM through the
// interfaces defined here.
package app

import (
	"context"
	"errors"
	"time"

	"smart-campaign-composer/internal/domain"
)

type Status string

const (
	Preparing Status = "preparing"
	Stopped   Status = "stopped"
	Failed    Status = "failed"
	Draft     Status = "draft"
	Approved  Status = "approved"
)

// Reason says why a campaign stopped or failed.
type Reason string

const (
	ReasonMockLimit Reason = "mock_limit"
	// ReasonUnsupported comes with Campaign.Unsupported.
	ReasonUnsupported    Reason = "unsupported"
	ReasonNoAudience     Reason = "no_audience"
	ReasonLLMError       Reason = "llm_error"
	ReasonLLMRefused     Reason = "llm_refused"
	ReasonInvalidRule    Reason = "invalid_rule"
	ReasonInvalidContent Reason = "invalid_content"
	ReasonInternal       Reason = "internal"
	// ReasonTimeout means the preparation took too long or its process disappeared.
	ReasonTimeout Reason = "timeout"
	// ReasonInterrupted means the API was shut down during the preparation.
	ReasonInterrupted Reason = "interrupted"
)

type Campaign struct {
	ID        string
	CreatedAt time.Time
	Request   string
	// LLM is the name of the model that prepared the campaign.
	LLM     string
	Status  Status
	Reason  Reason
	Version int
	// Preparation counts how often the campaign was prepared.
	Preparation int
	// Unsupported lists the parts of the request that stopped the campaign.
	Unsupported []domain.Unsupported
	// Preview is nil until the rule is ready.
	Preview *Preview
	// Content is nil until it is written.
	Content *domain.Content
}

// Preparation is one run that prepares a campaign. Once another one has started or this one has
// ended, the store refuses its results with ErrPreparationOver.
type Preparation struct {
	CampaignID string
	Number     int
}

// Preview is the audience as shown before approval.
type Preview struct {
	Rule     domain.Rule
	Channels []domain.Channel
	Audience Audience
}

// Audience counts the users who can be reached on the selected channels.
type Audience struct {
	Total int
	SMS   int
	Email int
}

// CampaignSummary is one line of the campaign list.
type CampaignSummary struct {
	ID        string
	CreatedAt time.Time
	Request   string
	Status    Status
	// AudienceTotal is nil until the rule is ready.
	AudienceTotal *int
}

var (
	ErrNotFound     = errors.New("campaign not found")
	ErrUserNotFound = errors.New("user not found")
	// ErrPreparationOver means the result of a preparation came too late.
	ErrPreparationOver = errors.New("the preparation is over")
	// ErrRequestEmpty and ErrRequestTooLong reject a campaign request before it is saved.
	ErrRequestEmpty   = errors.New("campaign request is empty")
	ErrRequestTooLong = errors.New("campaign request is too long")
	// ErrUnknownExample means the mock LLM only knows its own example requests.
	ErrUnknownExample = errors.New("not one of the mock examples")
	// ErrLLMRefused means the LLM declined the request, so sending it again does not help.
	ErrLLMRefused = errors.New("the LLM refused the request")
	// ErrContentFormat means the LLM answered, but its messages cannot be read.
	ErrContentFormat = errors.New("the content is not in the expected format")
)

// Store is the database. Each method is one step of the campaign.
type Store interface {
	// CreateCampaign starts the first preparation, which may take as long as limit.
	CreateCampaign(ctx context.Context, request, llm string, limit time.Duration) (Campaign, error)
	// StartPreparation prepares a campaign again if Campaign.CanPrepare allows it. It deletes the
	// content and keeps the preview.
	StartPreparation(ctx context.Context, id string, version int, llm string, limit time.Duration) (Campaign, error)
	// FailExpiredPreparations ends the preparations that are over their limit with ReasonTimeout
	// and returns how many there were.
	FailExpiredPreparations(ctx context.Context) (int, error)
	// Campaign returns ErrNotFound for an unknown id.
	Campaign(ctx context.Context, id string) (Campaign, error)
	// Campaigns returns the newest campaigns first.
	Campaigns(ctx context.Context) ([]CampaignSummary, error)
	// SavePreview counts the audience of the rule at the given time and stores both.
	SavePreview(ctx context.Context, p Preparation, rule domain.Rule, now time.Time) error
	// SaveContent stores the content and turns the campaign into a draft.
	SaveContent(ctx context.Context, p Preparation, content domain.Content) error
	// Approve writes the messages and starts the campaign, all or nothing. It calls check while
	// the campaign is locked. With ErrAudienceChanged it also returns the updated campaign.
	Approve(ctx context.Context, id string, version int, now time.Time, check func(Campaign) error) (Campaign, error)
	// EditDraft saves what edit returns: the version, the salutation, the messages and the
	// selected channels. It calls edit while the campaign is locked and returns the saved campaign.
	// Other channels also mean new audience counts.
	EditDraft(ctx context.Context, id string, version int, now time.Time, edit func(Campaign) (Campaign, error)) (Campaign, error)
	Stats(ctx context.Context, id string) (Stats, error)
	Queue(ctx context.Context) (Queue, error)
	// EndPreparation marks the campaign as stopped or failed. The rule is nil unless it is what
	// stopped the campaign.
	EndPreparation(ctx context.Context, p Preparation, status Status, reason Reason, rule *domain.Rule) error
	// WithdrawConsent returns ErrUserNotFound for an unknown user.
	WithdrawConsent(ctx context.Context, userID int64, channel domain.Channel) error
}

// LLM writes the rule and the content. Its output is untrusted.
type LLM interface {
	// Name is stored with the campaign.
	Name() string
	// Examples returns the only requests a mock understands, or nil for a real LLM.
	Examples() []string
	// GenerateRule returns the rule as JSON. Both calls may return ErrLLMRefused, and both get a
	// correction if the previous answer was not valid.
	GenerateRule(ctx context.Context, request string, correction *Correction) ([]byte, error)
	// GenerateContent also returns the answer as the LLM wrote it. With ErrContentFormat the
	// answer cannot be read. During the call it hands everything written so far to show.
	GenerateContent(ctx context.Context, request string, channels []domain.Channel, correction *Correction,
		show func(domain.Content)) (content domain.Content, answer string, err error)
}

// Correction tells the LLM what was wrong with its previous answer.
type Correction struct {
	Answer string
	// Err is set if the answer could not be read as a whole.
	Err error
	// Problems are those of a content that could be read.
	Problems []domain.Problem
}
