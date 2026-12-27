package llm_test

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"smart-campaign-composer/internal/app"
	"smart-campaign-composer/internal/domain"
	"smart-campaign-composer/internal/llm"
)

// K-047, architecture section 13: one example is invalid at first, and every example ends valid.
func TestMockContentIsValidAfterTheCorrection(t *testing.T) {
	invalid := 0
	for _, request := range (llm.Mock{}).Examples() {
		raw, err := llm.Mock{}.GenerateRule(t.Context(), request, nil)
		if err != nil {
			t.Fatal(err)
		}
		rule, err := domain.ParseRule(raw)
		if err != nil {
			t.Fatal(err)
		}
		if len(rule.Unsupported) > 0 || rule.Audience == domain.AudienceUnspecified {
			continue // there is no content
		}
		channels := rule.SelectedChannels()
		write := func(correction *app.Correction) []domain.Problem {
			var shown domain.Content
			content, _, err := llm.Mock{}.GenerateContent(t.Context(), request, channels, correction,
				func(c domain.Content) { shown = c })
			if err != nil || !reflect.DeepEqual(shown, content) {
				t.Errorf("%s: got %+v and error %v, but shown at the end was %+v", request, content, err, shown)
			}
			return content.Problems(request, channels)
		}
		if first := write(nil); len(first) > 0 {
			invalid++
			if second := write(&app.Correction{Problems: first}); len(second) > 0 {
				t.Errorf("%s: the correction still has the problems %+v", request, second)
			}
		}
	}
	if invalid != 1 {
		t.Errorf("got %d examples that need a correction, want 1", invalid)
	}
}

// LLM-7.
func TestMockCanBeCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	mock := llm.Mock{Pause: time.Hour}
	_, _, err := mock.GenerateContent(ctx, mock.Examples()[0], both, nil, func(domain.Content) { cancel() })
	if !errors.Is(err, context.Canceled) {
		t.Errorf("got error %v, want context.Canceled", err)
	}
}
