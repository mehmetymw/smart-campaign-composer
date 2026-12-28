// Package eval measures how well the LLM turns requests into rules and content (K-048).
package eval

import (
	"context"
	"encoding/json/v2"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"smart-campaign-composer/internal/app"
	"smart-campaign-composer/internal/domain"
)

// Runner prepares campaigns with the same steps as the API, on a database with the seed data.
type Runner struct {
	Store app.Store
	LLM   app.LLM
	// SelectedUsers returns the users that match a rule.
	SelectedUsers func(context.Context, domain.Rule, time.Time) ([]int64, error)
	// Languages returns the ISO 639-1 codes of the languages in the texts.
	Languages func(ctx context.Context, texts []string) ([]string, error)
}

// Result is one run of a case. It has passed if there are no failures and no error.
type Result struct {
	Case Case
	// Rule is nil if the LLM wrote no valid one.
	Rule *domain.Rule
	// Content is nil if the campaign has no draft.
	Content *domain.Content
	// Corrected means that an answer of the LLM was invalid and it had to write it again.
	Corrected bool
	// SameAudience means that the rule is not the expected one, but selects the same users.
	SameAudience bool
	// Failures say what is wrong with the answers.
	Failures []string
	// Err means that the run says nothing about the LLM, for example because the API was down.
	Err error
}

func (r Result) Passed() bool { return len(r.Failures) == 0 && r.Err == nil }

// Run runs each case several times, with at most parallel runs at once. The results are in the
// order of the cases. When ctx ends, the remaining runs end with an error.
func (r Runner) Run(ctx context.Context, cases []Case, times, parallel int) []Result {
	results := make([]Result, len(cases)*times)
	free := make(chan struct{}, parallel)
	var running sync.WaitGroup
	for i := range results {
		free <- struct{}{}
		running.Go(func() {
			results[i] = r.run(ctx, cases[i/times])
			<-free
		})
	}
	running.Wait()
	return results
}

// recorder keeps what the campaign does not: the last rule, also if it stops the campaign, and
// whether there was a correction.
type recorder struct {
	app.LLM
	rule      []byte
	corrected bool
}

func (r *recorder) GenerateRule(ctx context.Context, request string, correction *app.Correction) ([]byte, error) {
	raw, err := r.LLM.GenerateRule(ctx, request, correction)
	r.rule, r.corrected = raw, r.corrected || correction != nil
	return raw, err
}

func (r *recorder) GenerateContent(ctx context.Context, request string, channels []domain.Channel,
	correction *app.Correction, show func(domain.Content)) (domain.Content, string, error) {
	r.corrected = r.corrected || correction != nil
	return r.LLM.GenerateContent(ctx, request, channels, correction, show)
}

func (r Runner) run(ctx context.Context, c Case) Result {
	result := Result{Case: c}
	if result.Err = ctx.Err(); result.Err != nil {
		return result
	}
	model := &recorder{LLM: r.LLM}
	campaigns := app.NewCampaigns(r.Store, model, time.Now)
	defer context.AfterFunc(ctx, campaigns.Stop)()
	campaign, err := campaigns.Create(ctx, c.Request)
	if err != nil {
		result.Err = err
		return result
	}
	campaigns.Wait()
	if campaign, err = campaigns.Get(ctx, campaign.ID); err != nil {
		result.Err = err
		return result
	}
	result.Corrected, result.Content = model.corrected, campaign.Content

	switch campaign.Reason {
	case app.ReasonLLMRefused:
		result.Failures = append(result.Failures, "LLM isteği reddetti")
		return result
	case app.ReasonInvalidRule:
		result.Failures = append(result.Failures, "kural düzeltmeden sonra da geçersiz")
		return result
	}
	if campaign.Status != app.Draft && campaign.Status != app.Stopped {
		result.Err = fmt.Errorf("campaign %s: %s", campaign.Status, campaign.Reason)
		return result
	}
	rule, err := domain.ParseRule(model.rule)
	if err != nil {
		result.Err = err
		return result
	}
	result.Rule = &rule
	if result.Err = r.checkRule(ctx, &result); result.Err != nil {
		return result
	}
	if campaign.Content != nil {
		result.Err = r.checkContent(ctx, &result)
	}
	return result
}

func (r Runner) checkRule(ctx context.Context, result *Result) error {
	got, want := *result.Rule, result.Case.Rule
	if !slices.Equal(got.SelectedChannels(), want.SelectedChannels()) {
		result.Failures = append(result.Failures, "kanal farklı")
	}
	if sameRule(got, want) {
		return nil
	}
	if !stops(got) && !stops(want) {
		now := time.Now()
		users, err := r.SelectedUsers(ctx, got, now)
		if err != nil {
			return err
		}
		expected, err := r.SelectedUsers(ctx, want, now)
		if err != nil {
			return err
		}
		if len(users) > 0 && slices.Equal(users, expected) {
			result.SameAudience = true
			return nil
		}
	}
	result.Failures = append(result.Failures, "kural farklı")
	return nil
}

func stops(r domain.Rule) bool {
	return len(r.Unsupported) > 0 || r.Audience == domain.AudienceUnspecified
}

// sameRule ignores the order of the lists, the channels, and how much of the request the LLM quotes
// as unsupported.
func sameRule(a, b domain.Rule) bool {
	return a.Audience == b.Audience && slices.Equal(criteria(a), criteria(b)) && slices.Equal(reasons(a), reasons(b))
}

func criteria(r domain.Rule) []string {
	var list []string
	for _, c := range r.Criteria {
		c.Values = slices.Sorted(slices.Values(c.Values))
		text, err := json.Marshal(c)
		if err != nil {
			panic(err) // a criterion has only plain fields
		}
		list = append(list, string(text))
	}
	slices.Sort(list)
	return list
}

func reasons(r domain.Rule) []domain.UnsupportedReason {
	var list []domain.UnsupportedReason
	for _, u := range r.Unsupported {
		list = append(list, u.Reason)
	}
	slices.Sort(list)
	return list
}

func (r Runner) checkContent(ctx context.Context, result *Result) error {
	content, request := *result.Content, result.Case.Request
	for _, p := range content.Problems(request, result.Rule.SelectedChannels()) {
		result.Failures = append(result.Failures, strings.TrimSpace(fmt.Sprintf("içerik geçersiz: %s %s", p.Kind, p.Channel)))
	}
	texts := []string{content.Salutation}
	// Problems leaves this to the marketer, but the LLM has no reason to write one.
	if len(domain.Percentages(content.Salutation)) > 0 {
		result.Failures = append(result.Failures, "hitapta oran var")
	}
	for _, m := range content.Messages {
		// Problems does not compare the percentages if the request has none.
		if len(domain.Percentages(request)) == 0 && len(domain.Percentages(m.Subject+"\n"+m.Body)) > 0 {
			result.Failures = append(result.Failures, fmt.Sprintf("istekte olmayan oran: %s", m.Channel))
		}
		if m.Subject != "" {
			texts = append(texts, m.Subject)
		}
		texts = append(texts, m.Body)
	}
	if result.Case.Language == "" {
		return nil // the campaign should have stopped, which the rule has shown already
	}
	languages, err := r.Languages(ctx, texts)
	if err != nil {
		return fmt.Errorf("check the language: %w", err)
	}
	if !slices.Equal(languages, []string{result.Case.Language}) {
		result.Failures = append(result.Failures, "dil farklı: "+strings.Join(languages, ", "))
	}
	return nil
}
