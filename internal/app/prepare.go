package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"smart-campaign-composer/internal/domain"
)

const (
	// MaxRequestLength is counted in characters, not bytes.
	MaxRequestLength = 2000

	// DefaultPreparationLimit is how long a preparation may take.
	DefaultPreparationLimit = 3 * time.Minute

	recoveryInterval = 10 * time.Second
	// endTimeout is for saving how a preparation ended after its own time is up.
	endTimeout = 10 * time.Second
)

// ErrCannotPrepare means only the marketer can help: the campaign has started, or the same request
// would end the same way.
var ErrCannotPrepare = errors.New("campaign cannot be prepared again")

// Campaigns runs the campaign steps.
type Campaigns struct {
	// PreparationLimit may be changed before the first campaign.
	PreparationLimit time.Duration

	store      Store
	llm        LLM
	now        func() time.Time
	background sync.WaitGroup
	// running ends when the process shuts down.
	running context.Context
	stop    context.CancelFunc

	mu sync.Mutex
	// live has the campaigns that this process is preparing.
	live map[string]*Live
}

func NewCampaigns(store Store, llm LLM, now func() time.Time) *Campaigns {
	running, stop := context.WithCancel(context.Background())
	return &Campaigns{
		PreparationLimit: DefaultPreparationLimit,
		store:            store, llm: llm, now: now,
		running: running, stop: stop,
		live: map[string]*Live{},
	}
}

// Create saves a campaign and prepares its audience and content in the background.
func (c *Campaigns) Create(ctx context.Context, request string) (Campaign, error) {
	request = cleanText(request)
	if request == "" {
		return Campaign{}, ErrRequestEmpty
	}
	if utf8.RuneCountInString(request) > MaxRequestLength {
		return Campaign{}, ErrRequestTooLong
	}
	campaign, err := c.store.CreateCampaign(ctx, request, c.llm.Name(), c.PreparationLimit)
	if err != nil {
		return Campaign{}, err
	}
	c.start(campaign)
	return campaign, nil
}

// CanPrepare reports whether the content can be written again, and after a failure also the rule.
func (c Campaign) CanPrepare() bool {
	return c.Status == Draft || c.Status == Failed && c.Reason != ReasonLLMRefused
}

// Prepare writes the content again if the given version is still the one on record. A valid rule
// stays as it is, so the audience cannot change unnoticed.
func (c *Campaigns) Prepare(ctx context.Context, id string, version int) (Campaign, error) {
	campaign, err := c.store.StartPreparation(ctx, id, version, c.llm.Name(), c.PreparationLimit)
	if err != nil {
		return Campaign{}, err
	}
	c.start(campaign)
	return campaign, nil
}

// start runs the preparation in the background. It outlives the HTTP request that asked for it.
func (c *Campaigns) start(campaign Campaign) {
	live := newLive()
	c.mu.Lock()
	c.live[campaign.ID] = live
	c.mu.Unlock()
	c.background.Go(func() {
		c.prepare(campaign, live)
		c.mu.Lock()
		if c.live[campaign.ID] == live {
			delete(c.live, campaign.ID)
		}
		c.mu.Unlock()
		// Whoever follows the content reads the campaign now, so the result has to be saved already.
		live.finish()
	})
}

// Live returns the content that is being written, or nil if this process is not preparing the
// campaign.
func (c *Campaigns) Live(id string) *Live {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.live[id]
}

// RecoverPreparations ends preparations whose process has disappeared, until ctx ends.
func (c *Campaigns) RecoverPreparations(ctx context.Context) {
	for {
		count, err := c.store.FailExpiredPreparations(ctx)
		if err != nil && ctx.Err() == nil {
			slog.Error("end expired preparations", "error", err)
		}
		if count > 0 {
			slog.Warn("ended expired preparations", "count", count)
		}
		if !waitUntil(ctx, time.Now().Add(recoveryInterval)) {
			return
		}
	}
}

// cleanText prepares text of the marketer for saving. PostgreSQL text cannot hold NUL characters.
func cleanText(text string) string {
	return strings.TrimSpace(strings.ReplaceAll(text, "\x00", ""))
}

// Stop cancels the running preparations. Wait returns when that is saved.
func (c *Campaigns) Stop() {
	c.stop()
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
	// rule is set if the rule itself says why the campaign has to stop.
	rule *domain.Rule
}

func (e *preparationError) Error() string { return e.err.Error() }

func (c *Campaigns) prepare(campaign Campaign, live *Live) {
	ctx, cancel := context.WithTimeout(c.running, c.PreparationLimit)
	defer cancel()
	err := c.generate(ctx, campaign, live)
	if err == nil {
		return
	}
	status, reason, rule := Failed, ReasonInternal, (*domain.Rule)(nil)
	var known *preparationError
	if errors.As(err, &known) {
		status, reason, rule = known.status, known.reason, known.rule
	}
	if status == Failed && ctx.Err() != nil {
		reason = ReasonInterrupted
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			reason = ReasonTimeout
		}
	}
	slog.Warn("preparation ended", "campaign", campaign.ID, "status", status, "reason", reason, "error", err)

	ctx, cancel = context.WithTimeout(context.WithoutCancel(ctx), endTimeout)
	defer cancel()
	if err := c.store.EndPreparation(ctx, campaign.preparation(), status, reason, rule); err != nil {
		slog.Error("save preparation result", "campaign", campaign.ID, "error", err)
	}
}

func (c Campaign) preparation() Preparation {
	return Preparation{CampaignID: c.ID, Number: c.Preparation}
}

// generate skips the rule if the campaign has a valid one.
func (c *Campaigns) generate(ctx context.Context, campaign Campaign, live *Live) error {
	var rule domain.Rule
	if campaign.Preview != nil {
		rule = campaign.Preview.Rule
	} else {
		var err error
		if rule, err = c.writeRule(ctx, campaign.Request); err != nil {
			return err
		}
		if err := checkFulfillable(rule); err != nil {
			return err
		}
		if err := c.store.SavePreview(ctx, campaign.preparation(), rule, c.now()); err != nil {
			return err
		}
	}
	// This includes channels that the marketer has turned off, so they can be turned on again.
	content, err := c.writeContent(ctx, campaign.Request, rule.SelectedChannels(), live)
	if err != nil {
		return err
	}
	return c.store.SaveContent(ctx, campaign.preparation(), content)
}

// writeRule gives the LLM one chance to correct an invalid rule. The marketer cannot edit it.
func (c *Campaigns) writeRule(ctx context.Context, request string) (domain.Rule, error) {
	var correction *Correction
	for {
		raw, err := c.llm.GenerateRule(ctx, request, correction)
		if errors.Is(err, ErrUnknownExample) {
			return domain.Rule{}, &preparationError{status: Stopped, reason: ReasonMockLimit, err: err}
		}
		if err != nil {
			return domain.Rule{}, llmError(err)
		}
		rule, err := domain.ParseRule(raw)
		if err == nil {
			return rule, nil
		}
		if correction != nil {
			// The error can quote the request, which must not get into the log.
			return domain.Rule{}, &preparationError{
				status: Failed, reason: ReasonInvalidRule, err: errors.New("the corrected rule is not valid either"),
			}
		}
		correction = &Correction{Answer: string(raw), Err: err}
	}
}

// writeContent gives the LLM one chance to correct an invalid content. If that fails too, the
// content becomes a draft that cannot be approved, and the marketer corrects it.
func (c *Campaigns) writeContent(ctx context.Context, request string, channels []domain.Channel, live *Live) (domain.Content, error) {
	// If no answer can be read, there are only empty texts to fill in.
	var last domain.Content
	for _, channel := range channels {
		last.Messages = append(last.Messages, domain.Message{Channel: channel})
	}
	var correction *Correction
	for {
		content, answer, err := c.llm.GenerateContent(ctx, request, channels, correction, live.set)
		next := &Correction{Answer: answer}
		switch {
		case errors.Is(err, ErrContentFormat):
			next.Err = err
		case err != nil:
			return domain.Content{}, llmError(err)
		default:
			if err := checkChannels(content, channels); err != nil {
				return domain.Content{}, &preparationError{status: Failed, reason: ReasonInvalidContent, err: err}
			}
			last = content
			if next.Problems = content.Problems(request, channels); len(next.Problems) == 0 {
				return content, nil
			}
		}
		if correction != nil {
			return last, nil
		}
		correction = next
		// The page must not show the invalid texts next to the new ones.
		live.set(domain.Content{})
	}
}

// llmError says why a call to the LLM brought no usable answer.
func llmError(err error) error {
	reason := ReasonLLMError
	switch {
	case errors.Is(err, ErrLLMRefused):
		reason = ReasonLLMRefused
	case errors.Is(err, ErrUnknownExample):
		reason = ReasonMockLimit
	}
	return &preparationError{status: Failed, reason: reason, err: err}
}

// checkFulfillable stops the campaign if a part of the request would be ignored or guessed.
func checkFulfillable(rule domain.Rule) error {
	switch {
	case len(rule.Unsupported) > 0:
		return &preparationError{
			status: Stopped, reason: ReasonUnsupported, rule: &rule,
			err: fmt.Errorf("%d parts of the request are not supported", len(rule.Unsupported)),
		}
	case rule.Audience == domain.AudienceUnspecified:
		return &preparationError{
			status: Stopped, reason: ReasonNoAudience, rule: &rule,
			err: errors.New("the request names no audience"),
		}
	}
	return nil
}

// checkChannels requires exactly one message per selected channel. Whether the texts are valid is
// checked in the draft, where the marketer can correct them.
func checkChannels(content domain.Content, channels []domain.Channel) error {
	if len(content.Messages) != len(channels) {
		return fmt.Errorf("got %d messages for %d channels", len(content.Messages), len(channels))
	}
	for _, channel := range channels {
		if _, ok := content.Message(channel); !ok {
			return fmt.Errorf("no message for channel %s", channel)
		}
	}
	return nil
}
