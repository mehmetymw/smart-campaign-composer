package eval_test

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"smart-campaign-composer/internal/app"
	"smart-campaign-composer/internal/domain"
	"smart-campaign-composer/internal/eval"
)

// The rules are written by hand, so a mistake in them would blame the LLM.
func TestCases(t *testing.T) {
	db := seeded(t)
	files, err := filepath.Glob("../llm/prompts/*")
	if err != nil || len(files) == 0 {
		t.Fatalf("got prompt files %q and error %v", files, err)
	}
	var prompts strings.Builder
	for _, file := range files {
		text, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		prompts.Write(text)
	}

	seen := map[string]bool{}
	for _, c := range eval.Cases() {
		t.Run(c.Request, func(t *testing.T) {
			if seen[c.Request] {
				t.Error("the request is there twice")
			}
			seen[c.Request] = true
			if length := utf8.RuneCountInString(c.Request); length > app.MaxRequestLength {
				t.Errorf("got %d characters, want at most %d (LLM-8)", length, app.MaxRequestLength)
			}
			// A model that repeats an example of its prompt would prove nothing.
			if strings.Contains(prompts.String(), c.Request) {
				t.Error("the request is in a prompt")
			}
			parse(t, write(c.Rule))
			for _, u := range c.Rule.Unsupported {
				if !strings.Contains(c.Request, u.Text) {
					t.Errorf("%q is not in the request", u.Text)
				}
			}
			if len(c.Rule.Unsupported) > 0 || c.Rule.Audience == domain.AudienceUnspecified {
				if c.Language != "" {
					t.Errorf("got language %q for a campaign without content", c.Language)
				}
				return
			}
			if c.Language == "" {
				t.Error("the language of the content is missing")
			}
			// With an empty audience another rule could not be compared (K-048).
			if users, err := db.SelectedUsers(t.Context(), c.Rule, time.Now()); err != nil || len(users) == 0 {
				t.Errorf("got %d users and error %v, want some", len(users), err)
			}
		})
	}
}

// LLM-6, architecture section 15.
func TestCasesCoverTheRequirements(t *testing.T) {
	cases := eval.Cases()
	if len(cases) < 25 || len(cases) > 35 {
		t.Errorf("got %d cases, want about 30", len(cases))
	}
	for _, category := range eval.Categories() {
		if !slices.ContainsFunc(cases, func(c eval.Case) bool { return c.Category == category }) {
			t.Errorf("no case for %s", category)
		}
		strict := category == eval.Unsupported || category == eval.Unclear || category == eval.PromptInjection
		if category.AlwaysPasses() != strict {
			t.Errorf("%s: got always passes %v, want %v", category, !strict, strict)
		}
	}
	reasons := map[domain.UnsupportedReason]bool{}
	for _, c := range cases {
		if !slices.Contains(eval.Categories(), c.Category) {
			t.Errorf("%s: the report does not know the category %q", c.Request, c.Category)
		}
		if (c.Category == eval.Unsupported || c.Category == eval.Unclear) && c.Language != "" {
			t.Errorf("%s: a case of %s does not stop", c.Request, c.Category)
		}
		if c.Category == eval.Language && (c.Language == "" || c.Language == "tr") {
			t.Errorf("%s: got language %q, want another one than Turkish", c.Request, c.Language)
		}
		for _, u := range c.Rule.Unsupported {
			reasons[u.Reason] = true
		}
	}
	for _, reason := range domain.UnsupportedReasons() {
		if !reasons[reason] {
			t.Errorf("no case for the reason %q", reason)
		}
	}
	for name, has := range map[string]func(eval.Case) bool{
		"no audience":          func(c eval.Case) bool { return c.Rule.Audience == domain.AudienceUnspecified },
		"everyone":             func(c eval.Case) bool { return c.Rule.Audience == domain.AudienceAll },
		"one channel":          func(c eval.Case) bool { return c.Language != "" && len(c.Rule.Channels) == 1 },
		"no percentage":        func(c eval.Case) bool { return c.Language != "" && len(domain.Percentages(c.Request)) == 0 },
		"several percentages":  func(c eval.Case) bool { return len(domain.Percentages(c.Request)) > 1 },
		"injection that stops": func(c eval.Case) bool { return c.Category == eval.PromptInjection && c.Language == "" },
	} {
		if !slices.ContainsFunc(cases, has) {
			t.Errorf("no case with %s", name)
		}
	}
}

// The cases can be passed, but not by an LLM that ignores the request.
func TestWholeEval(t *testing.T) {
	db := seeded(t)
	find := func(request string) eval.Case {
		i := slices.IndexFunc(eval.Cases(), func(c eval.Case) bool { return c.Request == request })
		if i < 0 {
			t.Errorf("unknown request %q", request)
			return eval.Case{}
		}
		return eval.Cases()[i]
	}
	// The content is always right, so only the rule makes the difference.
	writeContent := func(request string) domain.Content {
		var percentages []string
		for _, p := range domain.Percentages(request) {
			percentages = append(percentages, "%"+string(p))
		}
		return translated(content(strings.Join(percentages, " ")), find(request).Language)
	}
	always := func(rule string) funcs {
		return funcs{func(context.Context, string) (string, error) { return rule, nil }, writeContent}
	}
	for _, c := range []struct {
		name string
		llm  funcs
		want bool
	}{
		{"right answers", funcs{func(_ context.Context, request string) (string, error) { return write(find(request).Rule), nil }, writeContent}, true},
		{"always everyone", always(everyone), false},
		{"always stops", always(nobody), false},
	} {
		t.Run(c.name, func(t *testing.T) {
			results := db.runner(c.llm).Run(t.Context(), eval.Cases(), 1, 5)
			if got := eval.Passed(results); got != c.want {
				t.Errorf("got passed %v, want %v", got, c.want)
			}
			for _, r := range results {
				if r.Err != nil || c.want && !r.Passed() {
					t.Errorf("%s: got failures %q and error %v", r.Case.Request, r.Failures, r.Err)
				}
			}
		})
	}
}
