package llm_test

import (
	"maps"
	"net/http"
	"testing"
	"time"

	"github.com/anthropics/anthropic-sdk-go/v2/option"
	"github.com/prometheus/client_golang/prometheus"

	"smart-campaign-composer/internal/domain"
	"smart-campaign-composer/internal/llm"
)

// TKP-4: each call is made twice, so the numbers have to be added up. The content call is streamed.
func TestMetrics(t *testing.T) {
	const input, output = 2 * 1234, 2 * 567
	cases := []struct {
		name   string
		answer func(complete string) http.HandlerFunc
		// tokens is false if there is no answer that reports them.
		tokens, failed bool
	}{
		{"complete", func(s string) http.HandlerFunc { return message("end_turn", text(s)) }, true, false},
		// The answer is there. Whether it follows the rules is not the question.
		{"invalid", func(string) http.HandlerFunc { return message("end_turn", text("Sorry.")) }, true, false},
		{"API error", func(string) http.HandlerFunc { return status(400) }, false, true},
		{"refusal", func(string) http.HandlerFunc { return message("refusal") }, true, true},
		{"cut off", func(s string) http.HandlerFunc { return message("max_tokens", text(s)) }, true, true},
		{"empty", func(string) http.HandlerFunc { return message("end_turn") }, true, true},
		{"blank", func(string) http.HandlerFunc { return message("end_turn", text(" \n")) }, true, true},
	}
	for _, c := range cases {
		for _, call := range llmCalls {
			t.Run(c.name+"/"+call.name, func(t *testing.T) {
				registry := prometheus.NewRegistry()
				api := newFakeAPI(t, c.answer(call.answer))
				client := llm.NewAnthropic("test-key", "", registry, option.WithBaseURL(api.url))
				want := map[string]float64{}
				for _, each := range llmCalls {
					want["campaign_llm_call_seconds "+each.name] = 0
					want["campaign_llm_errors_total "+each.name] = 0
					want["campaign_llm_tokens_total "+each.name+" input"] = 0
					want["campaign_llm_tokens_total "+each.name+" output"] = 0
				}
				if got := metricCounts(t, registry); !maps.Equal(got, want) {
					t.Errorf("before the first call: got %v, want %v", got, want)
				}

				for range 2 {
					_, _ = call.run(t.Context(), client, "request", nil)
				}
				want["campaign_llm_call_seconds "+call.name] = 2
				if c.failed {
					want["campaign_llm_errors_total "+call.name] = 2
				}
				if c.tokens {
					want["campaign_llm_tokens_total "+call.name+" input"] = input
					want["campaign_llm_tokens_total "+call.name+" output"] = output
				}
				if got := metricCounts(t, registry); !maps.Equal(got, want) {
					t.Errorf("got %v, want %v", got, want)
				}
			})
		}
	}
}

// The time of a streamed call goes on until its last event.
func TestCallDuration(t *testing.T) {
	const delay = 50 * time.Millisecond
	events := messageEvents("end_turn", text(salutationTag+smsTag))
	api := newFakeAPI(t, func(w http.ResponseWriter, _ *http.Request) {
		sendEvents(w, events[:len(events)/2]...)
		time.Sleep(delay)
		sendEvents(w, events[len(events)/2:]...)
	})
	registry := prometheus.NewRegistry()
	client := llm.NewAnthropic("test-key", "", registry, option.WithBaseURL(api.url))
	started := time.Now()
	if _, _, err := client.GenerateContent(t.Context(), "request", []domain.Channel{domain.SMS}, nil, ignore); err != nil {
		t.Fatal(err)
	}
	took := time.Since(started).Seconds()
	families, err := registry.Gather()
	if err != nil {
		t.Fatal(err)
	}
	var sum float64
	for _, family := range families {
		for _, metric := range family.GetMetric() {
			sum += metric.GetHistogram().GetSampleSum()
		}
	}
	if sum < delay.Seconds() || sum > took {
		t.Errorf("got %v seconds, want between %v and %v", sum, delay.Seconds(), took)
	}
}

// metricCounts returns every counter and the number of values in every histogram, by name and labels.
func metricCounts(t *testing.T, registry *prometheus.Registry) map[string]float64 {
	t.Helper()
	families, err := registry.Gather()
	if err != nil {
		t.Fatal(err)
	}
	counts := map[string]float64{}
	for _, family := range families {
		for _, metric := range family.GetMetric() {
			name := family.GetName()
			for _, label := range metric.GetLabel() {
				name += " " + label.GetValue()
			}
			counts[name] = metric.GetCounter().GetValue() + float64(metric.GetHistogram().GetSampleCount())
		}
	}
	return counts
}
