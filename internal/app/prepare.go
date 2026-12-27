package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"smart-campaign-composer/internal/domain"
)

// MaxRequestLength is counted in characters, not bytes.
const MaxRequestLength = 2000

// Campaigns runs the campaign steps.
type Campaigns struct {
	store      Store
	llm        LLM
	now        func() time.Time
	background sync.WaitGroup
}

func NewCampaigns(store Store, llm LLM, now func() time.Time) *Campaigns {
	return &Campaigns{store: store, llm: llm, now: now}
}

// Create saves a campaign and prepares its audience and content in the background.
func (c *Campaigns) Create(ctx context.Context, request string) (Campaign, error) {
	// PostgreSQL text cannot hold NUL characters.
	request = strings.TrimSpace(strings.ReplaceAll(request, "\x00", ""))
	if request == "" {
		return Campaign{}, ErrRequestEmpty
	}
	if utf8.RuneCountInString(request) > MaxRequestLength {
		return Campaign{}, ErrRequestTooLong
	}
	campaign, err := c.store.CreateCampaign(ctx, request, c.llm.Name())
	if err != nil {
		return Campaign{}, err
	}
	// The preparation outlives the HTTP request that started it.
	background := context.WithoutCancel(ctx)
	c.background.Go(func() { c.prepare(background, campaign.ID, request) })
	return campaign, nil
}

// Wait blocks until the running preparations are finished.
func (c *Campaigns) Wait() {
	c.background.Wait()
}

func (c *Campaigns) Get(ctx context.Context, id string) (Campaign, error) {
	return c.store.Campaign(ctx, id)
}

func (c *Campaigns) List(ctx context.Context) ([]CampaignSummary, error) {
	return c.store.Campaigns(ctx)
}

// LLM returns the name of the LLM in use and the example requests if it is a mock.
func (c *Campaigns) LLM() (name string, examples []string) {
	return c.llm.Name(), c.llm.Examples()
}

// preparationError carries the reason shown to the marketer.
type preparationError struct {
	status Status
	reason Reason
	err    error
}

func (e *preparationError) Error() string { return e.err.Error() }

func (c *Campaigns) prepare(ctx context.Context, id, request string) {
	err := c.generate(ctx, id, request)
	if err == nil {
		return
	}
	status, reason := Failed, ReasonInternal
	var known *preparationError
	if errors.As(err, &known) {
		status, reason = known.status, known.reason
	}
	slog.Warn("preparation ended", "campaign", id, "status", status, "reason", reason, "error", err)
	if err := c.store.EndPreparation(ctx, id, status, reason); err != nil {
		slog.Error("save preparation result", "campaign", id, "error", err)
	}
}

func (c *Campaigns) generate(ctx context.Context, id, request string) error {
	raw, err := c.llm.GenerateRule(ctx, request)
	if errors.Is(err, ErrUnknownExample) {
		return &preparationError{Stopped, ReasonMockLimit, err}
	}
	if err != nil {
		return &preparationError{Failed, ReasonLLMError, err}
	}
	rule, err := domain.ParseRule(raw)
	if err != nil {
		return &preparationError{Failed, ReasonInvalidRule, err}
	}
	if err := c.store.SavePreview(ctx, id, rule, c.now()); err != nil {
		return err
	}

	channels := rule.SelectedChannels()
	content, err := c.llm.GenerateContent(ctx, request, channels)
	if err != nil {
		return &preparationError{Failed, ReasonLLMError, err}
	}
	if err := checkChannels(content, channels); err != nil {
		return &preparationError{Failed, ReasonInvalidContent, err}
	}
	return c.store.SaveContent(ctx, id, content)
}

// checkChannels requires exactly one message per selected channel.
func checkChannels(content domain.Content, channels []domain.Channel) error {
	if len(content.Messages) != len(channels) {
		return fmt.Errorf("got %d messages for %d channels", len(content.Messages), len(channels))
	}
	for _, channel := range channels {
		written := slices.ContainsFunc(content.Messages, func(m domain.Message) bool {
			return m.Channel == channel && strings.TrimSpace(m.Body) != ""
		})
		if !written {
			return fmt.Errorf("no message for channel %s", channel)
		}
	}
	return nil
}
