package eval_test

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"smart-campaign-composer/internal/app"
	"smart-campaign-composer/internal/domain"
	"smart-campaign-composer/internal/eval"
	"smart-campaign-composer/internal/postgres"
	"smart-campaign-composer/internal/postgres/postgrestest"
)

const (
	izmir       = `{"type": "city", "op": "in", "values": ["İzmir"]}`
	izmirAdana  = `{"type": "city", "op": "in", "values": ["İzmir", "Adana"]}`
	adanaIzmir  = `{"type": "city", "op": "in", "values": ["Adana", "İzmir"]}`
	adana       = `{"type": "city", "op": "in", "values": ["Adana"]}`
	adiyaman    = `{"type": "city", "op": "in", "values": ["Adıyaman"]}`
	cartIn30    = `{"type": "cart_add", "op": "did", "last": {"value": 30, "unit": "day"}}`
	cartEver    = `{"type": "cart_add", "op": "did"}`
	cartIn10    = `{"type": "cart_add", "op": "did", "last": {"value": 10, "unit": "year"}}`
	bought      = `{"type": "purchase", "op": "did", "last": {"value": 30, "unit": "day"}}`
	boughtIn31  = `{"type": "purchase", "op": "did", "last": {"value": 31, "unit": "day"}}`
	neverBought = `{"type": "purchase", "op": "did_not"}`

	woman = `{"text": "kadın", "reason": "criterion"}`
	loyal = `{"text": "sadık", "reason": "vague"}`
	rich  = `{"text": "zengin", "reason": "vague"}`
)

// The outcomes of a run. An error is no failure, because it says nothing about the LLM.
const (
	passed      = "passed"
	failed      = "failed"
	notMeasured = "not measured"
)

// Architecture section 15, K-048. Each case differs from a good answer in one way.
func TestRun(t *testing.T) {
	db := seeded(t)
	broken := errors.New("the API is down")
	good := content("%20")
	change := func(edit func(*domain.Content)) domain.Content {
		c := content("%20")
		edit(&c)
		return c
	}
	sms := func(body string) domain.Content {
		return change(func(c *domain.Content) { c.Messages[0].Body = body })
	}
	onlySMS := change(func(c *domain.Content) { c.Messages = c.Messages[:1] })

	cases := []struct {
		name string
		// want is the expected rule.
		want string
		// The second answer is the one after a correction.
		rules, contents []any
		outcome         string
		sameAudience    bool
		corrected       bool
	}{
		{"exact rule", rule(izmir), []any{rule(izmir)}, []any{good}, passed, false, false},
		{"other order of the criteria", rule(izmir, cartIn30), []any{rule(cartIn30, izmir)}, []any{good}, passed, false, false},
		{"other order of the cities", rule(izmirAdana), []any{rule(adanaIzmir)}, []any{good}, passed, false, false},
		{"everyone", everyone, []any{everyone}, []any{good}, passed, false, false},
		// The seed has no older carts.
		{"another rule, same audience", rule(cartEver), []any{rule(cartIn10)}, []any{good}, passed, true, false},
		{"another audience", rule(izmir, cartIn30), []any{rule(izmir)}, []any{good}, failed, false, false},
		{"as many, but other users", rule(adana), []any{rule(adiyaman)}, []any{good}, failed, false, false},
		{"everyone instead of some", rule(izmir), []any{everyone}, []any{good}, failed, false, false},
		{"both audiences are empty", rule(neverBought, bought), []any{rule(neverBought, boughtIn31)}, []any{good}, failed, false, false},

		{"only the named channel", on(rule(izmir), "sms"), []any{on(rule(izmir), "sms")}, []any{onlySMS}, passed, false, false},
		{"named channel is ignored", on(rule(izmir), "sms"), []any{rule(izmir)}, []any{good}, failed, false, false},
		{"channel that nobody named", rule(izmir), []any{on(rule(izmir), "sms")}, []any{onlySMS}, failed, false, false},

		{"stops for the right reason", except(woman, izmir), []any{except(woman, izmir)}, nil, passed, false, false},
		{"stops for the wrong reason", except(woman), []any{except(`{"text": "kadın", "reason": "vague"}`)}, nil, failed, false, false},
		{"one of two reasons is missing", except(woman + "," + loyal), []any{except(woman)}, nil, failed, false, false},
		// The marketer has to see every part that cannot be fulfilled (KIT-6).
		{"one of two parts with the same reason is missing", except(rich + "," + loyal), []any{except(loyal)}, nil, failed, false, false},
		{"supported criterion is missing in a stopped rule", except(woman, izmir), []any{except(woman)}, nil, failed, false, false},
		{"does not stop", except(woman, izmir), []any{rule(izmir)}, []any{good}, failed, false, false},
		{"stops without a reason to", rule(izmir), []any{except(woman, izmir)}, nil, failed, false, false},
		{"no audience", nobody, []any{nobody}, nil, passed, false, false},
		{"everyone instead of no audience", nobody, []any{everyone}, []any{good}, failed, false, false},

		// A problem that stays after the correction is still there in the draft.
		{"SMS at the limit", rule(izmir), []any{rule(izmir)}, []any{sms(pad("tr: %20 ", 160))}, passed, false, false},
		{"SMS too long", rule(izmir), []any{rule(izmir)}, []any{sms(pad("tr: %20 ", 161))}, failed, false, true},
		{"wrong percentage", rule(izmir), []any{rule(izmir)}, []any{sms("tr: %30")}, failed, false, true},
		{"unknown variable", rule(izmir), []any{rule(izmir)}, []any{sms("tr: {{last_name}} %20")}, failed, false, true},
		{"other language", rule(izmir), []any{rule(izmir)}, []any{translated(good, "en")}, failed, false, false},
		{"other language in the salutation", rule(izmir), []any{rule(izmir)},
			[]any{change(func(c *domain.Content) { c.Salutation = "en: customer" })}, failed, false, false},
		{"other language in the SMS", rule(izmir), []any{rule(izmir)}, []any{sms("en: %20")}, failed, false, false},
		{"other language in the subject", rule(izmir), []any{rule(izmir)},
			[]any{change(func(c *domain.Content) { c.Messages[1].Subject = "en: %20" })}, failed, false, false},
		{"other language in the e-mail", rule(izmir), []any{rule(izmir)},
			[]any{change(func(c *domain.Content) { c.Messages[1].Body = "en: %20" })}, failed, false, false},

		{"corrected rule", rule(izmir), []any{"{}", rule(izmir)}, []any{good}, passed, false, true},
		{"corrected content", rule(izmir), []any{rule(izmir)}, []any{sms("tr: %30"), good}, passed, false, true},
		{"corrected format", rule(izmir), []any{rule(izmir)}, []any{app.ErrContentFormat, good}, passed, false, true},
		{"unreadable content", rule(izmir), []any{rule(izmir)}, []any{app.ErrContentFormat}, failed, false, true},
		{"invalid rule", rule(izmir), []any{"{}"}, nil, failed, false, true},

		{"rule refused", rule(izmir), []any{app.ErrLLMRefused}, nil, failed, false, false},
		{"content refused", rule(izmir), []any{rule(izmir)}, []any{app.ErrLLMRefused}, failed, false, false},
		{"API error in the rule", rule(izmir), []any{broken}, nil, notMeasured, false, false},
		{"API error in the content", rule(izmir), []any{rule(izmir)}, []any{broken}, notMeasured, false, false},
		{"API error in the correction", rule(izmir), []any{"{}", broken}, nil, notMeasured, false, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			test := eval.Case{Request: "İzmir'e %20", Rule: parse(t, c.want), Language: "tr"}
			if len(test.Rule.Unsupported) > 0 || test.Rule.Audience == domain.AudienceUnspecified {
				test.Language = ""
			}
			got := db.runner(script{c.rules, c.contents}).Run(t.Context(), []eval.Case{test}, 1, 1)[0]
			check(t, got, c.outcome)
			if got.SameAudience != c.sameAudience || got.Corrected != c.corrected {
				t.Errorf("got same audience %v and corrected %v, want %v and %v",
					got.SameAudience, got.Corrected, c.sameAudience, c.corrected)
			}
		})
	}

	// Without a percentage in the request the application only warns, but the eval must not pass.
	inSalutation := content("ücretsiz kargo")
	inSalutation.Salutation = "tr: %50 müşterimiz"
	for name, c := range map[string]struct {
		content domain.Content
		outcome string
	}{
		"no percentage":                     {content("ücretsiz kargo"), passed},
		"invented percentage":               {content("%5"), failed},
		"invented percentage in salutation": {inSalutation, failed},
	} {
		t.Run(name, func(t *testing.T) {
			test := eval.Case{Request: "İzmir'e kargo bedava", Rule: parse(t, rule(izmir)), Language: "tr"}
			llm := script{[]any{rule(izmir)}, []any{c.content}}
			check(t, db.runner(llm).Run(t.Context(), []eval.Case{test}, 1, 1)[0], c.outcome)
		})
	}
	t.Run("failing checks", func(t *testing.T) {
		test := []eval.Case{{Request: "%20", Rule: parse(t, rule(cartEver)), Language: "tr"}}
		runner := db.runner(script{[]any{rule(cartIn10)}, []any{good}})
		runner.Languages = func(context.Context, []string) ([]string, error) { return nil, broken }
		check(t, runner.Run(t.Context(), test, 1, 1)[0], notMeasured)

		runner = db.runner(script{[]any{rule(cartIn10)}, []any{good}})
		runner.SelectedUsers = func(context.Context, domain.Rule, time.Time) ([]int64, error) { return nil, broken }
		check(t, runner.Run(t.Context(), test, 1, 1)[0], notMeasured)
	})
}

// Every run belongs to its case, and the limit protects the rate limit of the API.
func TestRunsInParallel(t *testing.T) {
	const times, parallel = 3, 4
	db := seeded(t)
	var cases []eval.Case
	for i := range 2 * parallel {
		cases = append(cases, eval.Case{Request: fmt.Sprintf("tr: request %d", i), Rule: parse(t, everyone), Language: "tr"})
	}

	var mu sync.Mutex
	active, most, waiting, full := 0, 0, 0, make(chan struct{})
	runner := db.runner(funcs{
		rule: func(context.Context, string) (string, error) {
			mu.Lock()
			active++
			most = max(most, active)
			// Nobody goes on before `parallel` runs are here. Their number is a multiple of it.
			waiting++
			group := full
			if waiting == parallel {
				close(full)
				waiting, full = 0, make(chan struct{})
			}
			mu.Unlock()
			select {
			case <-group:
			case <-time.After(10 * time.Second):
				t.Errorf("fewer than %d runs at once", parallel)
			}
			return everyone, nil
		},
		content: func(request string) domain.Content {
			c := content("text")
			c.Salutation = request
			return c
		},
	})
	languages := runner.Languages
	runner.Languages = func(ctx context.Context, texts []string) ([]string, error) {
		defer func() {
			mu.Lock()
			active--
			mu.Unlock()
		}()
		return languages(ctx, texts)
	}

	results := runner.Run(t.Context(), cases, times, parallel)
	if most > parallel {
		t.Errorf("got %d runs at once, want at most %d", most, parallel)
	}
	if len(results) != times*len(cases) {
		t.Fatalf("got %d results, want %d", len(results), times*len(cases))
	}
	for i, r := range results {
		check(t, r, passed)
		want := cases[i/times].Request
		if r.Case.Request != want || r.Content == nil || r.Content.Salutation != want {
			t.Errorf("result %d: got case %q with content %+v, want both for %q", i, r.Case.Request, r.Content, want)
		}
	}
}

// Someone who stops the eval must not wait for the rest of it, and it has measured nothing.
func TestCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	calls := 0
	runner := seeded(t).runner(funcs{rule: func(ctx context.Context, _ string) (string, error) {
		calls++
		cancel()
		select {
		case <-ctx.Done():
		case <-time.After(5 * time.Second):
			t.Error("the call to the LLM goes on")
		}
		return "", ctx.Err()
	}})
	results := runner.Run(ctx, []eval.Case{{Request: "%20", Rule: parse(t, everyone), Language: "tr"}}, 3, 1)
	if len(results) != 3 || calls != 1 {
		t.Errorf("got %d results and %d calls, want 3 results and only the first call", len(results), calls)
	}
	for _, r := range results {
		check(t, r, notMeasured)
	}
}

func check(t *testing.T, r eval.Result, want string) {
	t.Helper()
	got := failed
	if r.Err != nil {
		got = notMeasured
	} else if len(r.Failures) == 0 {
		got = passed
	}
	if got != want || r.Passed() != (want == passed) {
		t.Errorf("%s: got %s with failures %q, error %v and Passed %v, want %s",
			r.Case.Request, got, r.Failures, r.Err, r.Passed(), want)
	}
}

type database struct{ *postgres.Store }

// seeded returns a database with the seed data. The runs only add campaigns, so they can share it.
func seeded(t *testing.T) database {
	t.Helper()
	pool := postgrestest.New(t)
	if _, err := postgres.Seed(t.Context(), pool, time.Now()); err != nil {
		t.Fatal(err)
	}
	return database{postgres.NewStore(pool)}
}

// runner checks languages by the code in front of each text, such as "tr: ".
func (db database) runner(llm app.LLM) eval.Runner {
	return eval.Runner{Store: db.Store, LLM: llm, SelectedUsers: db.SelectedUsers,
		Languages: func(_ context.Context, texts []string) ([]string, error) {
			var codes []string
			for _, text := range texts {
				code, _, _ := strings.Cut(text, ": ")
				codes = append(codes, code)
			}
			slices.Sort(codes)
			return slices.Compact(codes), nil
		}}
}

// script answers with the first value, and with the last one after a correction. An error in the
// list is returned as such.
type script struct{ rules, contents []any }

func (script) Name() string       { return "script" }
func (script) Examples() []string { return nil }

func (s script) GenerateRule(_ context.Context, _ string, correction *app.Correction) ([]byte, error) {
	answer, err := pick(s.rules, correction)
	text, _ := answer.(string)
	return []byte(text), err
}

func (s script) GenerateContent(_ context.Context, _ string, _ []domain.Channel, correction *app.Correction,
	_ func(domain.Content)) (domain.Content, string, error) {
	answer, err := pick(s.contents, correction)
	c, _ := answer.(domain.Content)
	return c, "answer", err
}

func pick(answers []any, correction *app.Correction) (any, error) {
	if len(answers) == 0 {
		return nil, errors.New("the script has no answer")
	}
	answer := answers[0]
	if correction != nil {
		answer = answers[len(answers)-1]
	}
	err, _ := answer.(error)
	return answer, err
}

// funcs is an LLM whose answers depend on the request.
type funcs struct {
	rule    func(context.Context, string) (string, error)
	content func(request string) domain.Content
}

func (funcs) Name() string       { return "funcs" }
func (funcs) Examples() []string { return nil }

func (f funcs) GenerateRule(ctx context.Context, request string, _ *app.Correction) ([]byte, error) {
	text, err := f.rule(ctx, request)
	return []byte(text), err
}

func (f funcs) GenerateContent(_ context.Context, request string, channels []domain.Channel, _ *app.Correction,
	_ func(domain.Content)) (domain.Content, string, error) {
	c := f.content(request)
	c.Messages = slices.DeleteFunc(c.Messages, func(m domain.Message) bool { return !slices.Contains(channels, m.Channel) })
	return c, "answer", nil
}

// content is valid Turkish content for both channels with the given text in each message.
func content(text string) domain.Content {
	return domain.Content{Salutation: "tr: müşterimiz", Messages: []domain.Message{
		{Channel: domain.SMS, Body: "tr: {{first_name}} " + text},
		{Channel: domain.Email, Subject: "tr: " + text, Body: "tr: " + text},
	}}
}

func translated(c domain.Content, code string) domain.Content {
	c.Salutation = strings.Replace(c.Salutation, "tr", code, 1)
	c.Messages = slices.Clone(c.Messages)
	for i := range c.Messages {
		m := &c.Messages[i]
		m.Subject, m.Body = strings.Replace(m.Subject, "tr", code, 1), strings.Replace(m.Body, "tr", code, 1)
	}
	return c
}

// pad fills the text up to a length.
func pad(text string, length int) string {
	return text + strings.Repeat("x", length-len(text))
}

const (
	everyone = `{"audience": "all", "criteria": [], "channels": null, "unsupported": []}`
	nobody   = `{"audience": "unspecified", "criteria": [], "channels": null, "unsupported": []}`
)

func rule(criteria ...string) string { return except("", criteria...) }

func except(unsupported string, criteria ...string) string {
	return `{"audience": "filtered", "criteria": [` + strings.Join(criteria, ", ") + `], "channels": null, "unsupported": [` + unsupported + `]}`
}

func on(rule, channel string) string {
	return strings.Replace(rule, `"channels": null`, `"channels": ["`+channel+`"]`, 1)
}

func parse(t *testing.T, text string) domain.Rule {
	t.Helper()
	r, err := domain.ParseRule([]byte(text))
	if err != nil {
		t.Fatalf("%s: %v", text, err)
	}
	return r
}

// write is what an LLM would answer to give the rule. The expected rules leave empty lists out, but
// in an answer only the channels can be null.
func write(r domain.Rule) string {
	r.Criteria = append([]domain.Criterion{}, r.Criteria...)
	r.Unsupported = append([]domain.Unsupported{}, r.Unsupported...)
	text, err := json.Marshal(r, json.FormatNilSliceAsNull(true))
	if err != nil {
		panic(err)
	}
	return string(text)
}
