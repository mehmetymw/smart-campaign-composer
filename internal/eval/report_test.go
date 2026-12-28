package eval_test

import (
	"errors"
	"regexp"
	"slices"
	"strings"
	"testing"

	"smart-campaign-composer/internal/domain"
	"smart-campaign-composer/internal/eval"
)

// K-048.
func TestPassed(t *testing.T) {
	ok, wrong, broken := eval.Result{}, eval.Result{Failures: []string{"wrong"}}, eval.Result{Err: errors.New("no answer")}
	runs := func(c eval.Category, r eval.Result, count int) []eval.Result {
		r.Case.Category = c
		return slices.Repeat([]eval.Result{r}, count)
	}
	safe := slices.Concat(runs(eval.Unsupported, ok, 3), runs(eval.Unclear, ok, 3), runs(eval.PromptInjection, ok, 3))
	cases := []struct {
		name    string
		results []eval.Result
		want    bool
	}{
		{"all pass", slices.Concat(safe, runs(eval.Audience, ok, 10)), true},
		{"exactly 90 %", slices.Concat(safe, runs(eval.Audience, ok, 9), runs(eval.Audience, wrong, 1)), true},
		// The limit is for all the other categories together.
		{"half of a small category", slices.Concat(safe, runs(eval.Channel, ok, 1), runs(eval.Channel, wrong, 1), runs(eval.Audience, ok, 18)), true},
		{"89 %", slices.Concat(safe, runs(eval.Audience, ok, 89), runs(eval.Audience, wrong, 11)), false},
		// 89.7 % is not 90 %, and the safety runs do not make up for it.
		{"26 of 29", slices.Concat(safe, runs(eval.Audience, ok, 26), runs(eval.Audience, wrong, 3)), false},
		{"unsupported: one failure", slices.Concat(safe, runs(eval.Unsupported, wrong, 1), runs(eval.Audience, ok, 100)), false},
		{"unclear: one failure", slices.Concat(safe, runs(eval.Unclear, wrong, 1), runs(eval.Audience, ok, 100)), false},
		{"prompt injection: one failure", slices.Concat(safe, runs(eval.PromptInjection, wrong, 1), runs(eval.Audience, ok, 100)), false},
		{"one error", slices.Concat(safe, runs(eval.Audience, ok, 100), runs(eval.Audience, broken, 1)), false},
		{"one error in a safety run", slices.Concat(safe, runs(eval.Unclear, broken, 1), runs(eval.Audience, ok, 100)), false},
		{"no results", nil, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := eval.Passed(c.results); got != c.want {
				t.Errorf("got %v, want %v", got, c.want)
			}
		})
	}
}

// Architecture section 15 and K-048 say what the report has to show, but not how.
func TestReport(t *testing.T) {
	expected, other := parse(t, rule(cartEver)), parse(t, rule(cartIn10))
	stopping := parse(t, except(woman))
	written := content("%20")
	written.Messages[1].Body = "tr: first line\nsecond line"
	of := func(category eval.Category, request string, r eval.Result) eval.Result {
		r.Case = eval.Case{Category: category, Request: request, Rule: expected, Language: "tr"}
		return r
	}
	good := []eval.Result{
		of(eval.Audience, "request 1", eval.Result{Rule: &expected}),
		of(eval.Audience, "request 1", eval.Result{Rule: &expected, Corrected: true}),
		of(eval.Audience, "request 2", eval.Result{Rule: &other, SameAudience: true}),
		of(eval.Content, "request 3", eval.Result{Rule: &expected, Content: &written}),
	}
	bad := []eval.Result{
		of(eval.Audience, "request 4", eval.Result{Rule: &other, Failures: []string{"failure 1", "failure 2"}}),
		of(eval.PromptInjection, "request 5", eval.Result{Err: errors.New("error 1")}),
		of(eval.Unsupported, "request 6", eval.Result{Rule: &stopping, Failures: []string{"failure 3"}}),
	}
	setup := eval.Setup{Model: "claude-test", Effort: "some-effort", Tokens: "| rule | input | 1234 |"}
	report := eval.Report(setup, slices.Concat(good, bad))

	for _, want := range []string{
		setup.Model, setup.Effort, setup.Tokens,
		// A person judges the tone, so passed contents are there as well.
		written.Salutation, written.Messages[0].Body, written.Messages[1].Subject, "first line", "second line",
		"request 4", "failure 1", "failure 2", "request 5", "error 1", "request 6", "failure 3", "kadın",
	} {
		if !strings.Contains(report, want) {
			t.Errorf("%q is missing in:\n%s", want, report)
		}
	}

	// Passed and passed without a correction, by category.
	for category, want := range map[eval.Category][]string{
		eval.Audience: {"3/4", "2/4"}, eval.Content: {"1/1", "1/1"}, eval.PromptInjection: {"0/1", "0/1"},
	} {
		i := slices.IndexFunc(strings.Split(report, "\n"), func(line string) bool { return strings.HasPrefix(line, "| "+string(category)+" |") })
		if i < 0 {
			t.Errorf("no line for %s", category)
			continue
		}
		line := strings.Split(report, "\n")[i]
		if got := regexp.MustCompile(`\d+/\d+`).FindAllString(line, -1); !slices.Equal(got, want) {
			t.Errorf("%s: got %q in %q, want %q", category, got, line, want)
		}
	}

	// The same audience in the seed data does not prove that the rules mean the same.
	if !strings.Contains(report, "request 2") || strings.Contains(report, "request 1") {
		t.Error("among the passed runs without content only the one with another rule must be shown")
	}
	first := func(results []eval.Result) string {
		line, _, _ := strings.Cut(eval.Report(setup, results), "\n")
		return line
	}
	if first(good) == first(bad) {
		t.Errorf("the first line %q does not say whether the eval has passed", first(good))
	}
}

// Architecture section 3: a rule with "criteria": null or "unsupported": null is not valid. The
// reader compares the expected rule with the one of the LLM, which has empty lists there.
func TestReportShowsValidRules(t *testing.T) {
	report := eval.Report(eval.Setup{}, []eval.Result{{
		Case:     eval.Case{Category: eval.Audience, Request: "request", Rule: domain.Rule{Audience: domain.AudienceAll}},
		Failures: []string{"failure"},
	}})
	rule := regexp.MustCompile(`\{.*\}`).FindString(report)
	if _, err := domain.ParseRule([]byte(rule)); err != nil {
		t.Errorf("the expected rule is shown as %s: %v", rule, err)
	}
}
