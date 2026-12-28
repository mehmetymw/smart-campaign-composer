package httpapi_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/anthropics/anthropic-sdk-go/v2/option"
	"github.com/prometheus/client_golang/prometheus"

	"smart-campaign-composer/internal/app"
	"smart-campaign-composer/internal/domain"
	"smart-campaign-composer/internal/llm"
)

const (
	istanbulRule = `{
		"audience": "filtered",
		"criteria": [
			{"type": "city", "op": "in", "values": ["İstanbul"]},
			{"type": "cart_add", "op": "did", "last": {"value": 2, "unit": "week"}}
		],
		"channels": null,
		"unsupported": []
	}`
	taggedContent = "<salutation>Dear customer</salutation>\n<sms>{{first_name}}, 25% off!</sms>\n" +
		"<email_subject>25% off</email_subject>\n<email_body>Hello {{first_name}},\n\n25% off <3</email_body>"
)

// LLM-1, LLM-2, LLM-4.
func TestRealLLMPreparesDraft(t *testing.T) {
	const request = "25% off for people in Istanbul who added to their cart in the last 2 weeks."
	api := newAPI(t, realLLM(t, answer("end_turn", istanbulRule), streamed("end_turn", taggedContent)))
	api.insertIstanbulUsersWithCart(t)

	var config struct {
		LLM      string
		Mock     bool
		Examples []string
	}
	api.get(t, "/api/config", &config)
	if config.LLM != "claude-test" || config.Mock || len(config.Examples) != 0 {
		t.Errorf("got config %+v, want claude-test, which is no mock and has no examples", config)
	}

	got := api.prepare(t, request)
	if got.Status != "draft" || got.Preview == nil {
		t.Fatalf("got %+v, want a draft", got)
	}
	if want := (audience{Total: 3, SMS: 2, Email: 2}); got.Preview.Audience != want {
		t.Errorf("got audience %+v, want %+v", got.Preview.Audience, want)
	}
	stored, err := api.campaigns.Get(t.Context(), got.ID)
	if err != nil {
		t.Fatal(err)
	}
	if stored.LLM != "claude-test" {
		t.Errorf("got model %q, want claude-test", stored.LLM)
	}
	rule, err := domain.ParseRule([]byte(istanbulRule))
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(stored.Preview.Rule.Criteria, rule.Criteria) {
		t.Errorf("got criteria %+v, want %+v", stored.Preview.Rule.Criteria, rule.Criteria)
	}
	want := &domain.Content{Salutation: "Dear customer", Messages: []domain.Message{
		{Channel: domain.SMS, Body: "{{first_name}}, 25% off!"},
		{Channel: domain.Email, Subject: "25% off", Body: "Hello {{first_name}},\n\n25% off <3"},
	}}
	if !reflect.DeepEqual(stored.Content, want) {
		t.Errorf("got content %+v, want %+v", stored.Content, want)
	}
}

// LLM-2, K-016: the mock knows this request, but it does not take over.
func TestRealLLMFailureIsShown(t *testing.T) {
	rule, unavailable := answer("end_turn", istanbulRule), func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Retry-After-Ms", "1")
		http.Error(w, `{"type": "error", "error": {"type": "api_error", "message": "It failed."}}`, 500)
	}
	cases := []struct {
		name          string
		rule, content http.HandlerFunc
		reason        app.Reason
		// message is a part of the text for the marketer.
		message string
	}{
		{"rule: server error", unavailable, nil, app.ReasonLLMError, "yeniden deneyin"},
		{"rule: refused", answer("refusal", ""), nil, app.ReasonLLMRefused, "reddetti"},
		{"rule: cut off", answer("max_tokens", istanbulRule), nil, app.ReasonLLMError, "yeniden deneyin"},
		{"rule: invalid", answer("end_turn", strings.Replace(istanbulRule, "İstanbul", "Berlin", 1)), nil,
			app.ReasonInvalidRule, "kitle kuralı"},
		{"content: server error", rule, unavailable, app.ReasonLLMError, "yeniden deneyin"},
		{"content: refused", rule, streamed("refusal", ""), app.ReasonLLMRefused, "reddetti"},
		{"content: cut off", rule, streamed("max_tokens", taggedContent), app.ReasonLLMError, "yeniden deneyin"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			api := newAPI(t, realLLM(t, c.rule, c.content))
			logs := captureLogs(t)
			got := api.prepare(t, exampleRequest)
			if got.Status != "failed" || !strings.Contains(got.Message, c.message) {
				t.Errorf("got status %q and message %q, want failed with %q", got.Status, got.Message, c.message)
			}
			if got.Content != nil {
				t.Errorf("content is shown: %+v", got.Content)
			}
			stored, err := api.campaigns.Get(t.Context(), got.ID)
			if err != nil {
				t.Fatal(err)
			}
			if stored.Reason != c.reason {
				t.Errorf("got reason %q, want %q", stored.Reason, c.reason)
			}
			// Architecture section 12.
			for _, secret := range []string{exampleRequest, "test-key"} {
				if strings.Contains(logs.String(), secret) {
					t.Errorf("%q is in the logs: %s", secret, logs)
				}
			}
		})
	}
}

// realLLM is the real client with a fake server. Only the rule call has an output format, and only
// the content call is streamed.
func realLLM(t *testing.T, rule, content http.HandlerFunc) app.LLM {
	t.Helper()
	return realLLMWithMetrics(t, prometheus.NewRegistry(), rule, content)
}

func realLLMWithMetrics(t *testing.T, registry *prometheus.Registry, rule, content http.HandlerFunc) app.LLM {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			OutputConfig struct{ Format any } `json:"output_config"`
			Stream       bool
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		switch {
		case body.OutputConfig.Format != nil:
			rule(w, r)
		case content != nil && body.Stream:
			content(w, r)
		default:
			t.Error("the content was asked for without a rule or not as a stream")
			w.WriteHeader(http.StatusBadRequest)
		}
	}))
	t.Cleanup(server.Close)
	return llm.NewAnthropic("test-key", "claude-test", registry, option.WithBaseURL(server.URL))
}

// answer is a message of the Anthropic API.
func answer(stopReason, text string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{
			"id": "msg_1", "type": "message", "role": "assistant", "model": "claude-test",
			"content":     []map[string]string{{"type": "text", "text": text}},
			"stop_reason": stopReason,
			"usage":       map[string]int{"input_tokens": 1, "output_tokens": 1},
		})
	}
}

// streamed is the same answer as server-sent events. A line of the text is one piece.
func streamed(stopReason, text string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		send := func(kind string, fields map[string]any) {
			fields["type"] = kind
			data, _ := json.Marshal(fields)
			fmt.Fprintf(w, "event: %s\ndata: %s\n\n", kind, data)
		}
		send("message_start", map[string]any{"message": map[string]any{
			"id": "msg_1", "type": "message", "role": "assistant", "model": "claude-test",
			"content": []any{}, "usage": map[string]int{"input_tokens": 1, "output_tokens": 1},
		}})
		send("content_block_start", map[string]any{"index": 0, "content_block": map[string]string{"type": "text", "text": ""}})
		for line := range strings.Lines(text) {
			send("content_block_delta", map[string]any{"index": 0, "delta": map[string]string{"type": "text_delta", "text": line}})
		}
		send("content_block_stop", map[string]any{"index": 0})
		send("message_delta", map[string]any{
			"delta": map[string]string{"stop_reason": stopReason}, "usage": map[string]int{"output_tokens": 1},
		})
		send("message_stop", map[string]any{})
	}
}

func captureLogs(t *testing.T) *bytes.Buffer {
	t.Helper()
	logger, writer, flags := slog.Default(), log.Writer(), log.Flags()
	t.Cleanup(func() {
		slog.SetDefault(logger)
		log.SetOutput(writer)
		log.SetFlags(flags)
	})
	var logs bytes.Buffer
	slog.SetDefault(slog.New(slog.NewJSONHandler(&logs, nil)))
	return &logs
}
