package httpapi_test

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/prometheus/client_golang/prometheus"

	"smart-campaign-composer/internal/postgres"
	"smart-campaign-composer/internal/provider"
)

// K-045: the LLM may quote the request in any answer. The city is only known from the request.
func TestLogsOfPreparationsHoldNoRequest(t *testing.T) {
	const (
		city    = "Atlantis-4471"
		request = city + " halkına zebra desenli %25 indirim gönder."
	)
	rule := answer("end_turn", istanbulRule)
	badRule := func(old, new string) http.HandlerFunc {
		return answer("end_turn", strings.Replace(istanbulRule, old, new, 1))
	}
	cases := []struct {
		name          string
		rule, content http.HandlerFunc
		status        string
	}{
		{"unknown city twice", badRule("İstanbul", city), nil, "failed"},
		{"unknown criterion twice", badRule(`"cart_add"`, `"`+city+`"`), nil, "failed"},
		{"unknown field twice", badRule(`"op"`, `"`+city+`"`), nil, "failed"},
		{"no JSON twice", answer("end_turn", city), nil, "failed"},
		{"unsupported part", badRule(`"unsupported": []`, `"unsupported": [{"text": "`+city+`", "reason": "place"}]`), nil, "stopped"},
		{"API error", func(w http.ResponseWriter, _ *http.Request) {
			http.Error(w, `{"type": "error", "error": {"type": "invalid_request_error", "message": "It failed."}}`, 400)
		}, nil, "failed"},
		{"refusal", func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(map[string]any{
				"id": "msg_1", "type": "message", "role": "assistant", "model": "claude-test", "content": []any{},
				"stop_reason":  "refusal",
				"stop_details": map[string]string{"type": "refusal", "category": "cyber", "explanation": "No " + city},
				"usage":        map[string]int{"input_tokens": 1, "output_tokens": 1},
			})
		}, nil, "failed"},
		{"content cut off", rule, streamed("max_tokens", "<salutation>"+city), "failed"},
		{"invalid content twice", rule, streamed("end_turn", strings.ReplaceAll(taggedContent, "25% off", "99% off in "+city)), "draft"},
		{"unreadable content twice", rule, streamed("end_turn", "Sorry, no zebra for "+city), "draft"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			api := newAPI(t, realLLM(t, c.rule, c.content))
			logs := captureLogs(t)
			got := api.prepare(t, request)
			if got.Status != c.status {
				t.Errorf("got status %q, want %q", got.Status, c.status)
			}
			// A draft logs only its calls to the LLM.
			about := got.ID
			if c.status == "draft" {
				about = "claude-test"
			}
			expectLogs(t, logs, 1, about, request, city, "halkına", "zebra", "99%")
		})
	}
}

// K-045: every way a message can end or be tried again.
func TestLogsOfSendingHoldNoPersonalData(t *testing.T) {
	const content = "<salutation>Dear zebra</salutation>\n<sms>{{first_name}}, zebra 25% off</sms>\n" +
		"<email_subject>zebra 25% off</email_subject>\n<email_body>{{first_name}}, zebra 25% off</email_body>"
	api := newAPI(t, realLLM(t, answer("end_turn", `{"audience": "all", "criteria": [], "channels": null, "unsupported": []}`),
		streamed("end_turn", content)))
	api.insertUsers(t, 6)
	const request = "Herkese kaplan desenli 25% indirim gönder."
	logs := captureLogs(t)
	draft := api.prepare(t, request)
	if status := api.approve(t, draft.ID, draft.Version, nil); status != http.StatusOK {
		t.Fatalf("approve: got %d, want 200", status)
	}
	api.exec(t, `UPDATE users SET sms_consent = false WHERE phone = '+905550000006'`)

	// The first request for some messages goes wrong. The provider quotes what it got.
	var mu sync.Mutex
	seen := map[string]bool{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var m struct{ To string }
		_ = json.Unmarshal(body, &m)
		mu.Lock()
		repeated := seen[m.To]
		seen[m.To] = true
		mu.Unlock()
		switch {
		case m.To == "+905550000001" || m.To == "nilperi1@example.com":
			http.Error(w, string(body), http.StatusUnprocessableEntity)
		case repeated:
		case m.To == "+905550000002":
			http.Error(w, string(body), http.StatusInternalServerError)
		case m.To == "+905550000003":
			panic(http.ErrAbortHandler) // the connection breaks
		case m.To == "+905550000004":
			http.Error(w, string(body), http.StatusTooManyRequests)
		}
	}))
	defer server.Close()
	stopWorker := startWorker(postgres.NewStore(api.pool), provider.NewClient(server.URL, prometheus.NewRegistry()))
	api.waitUntilFinished(t, draft.ID)
	stopWorker()

	want := stats{Finished: true, Channels: []channelStats{
		{Channel: "sms", Sent: 4, Failed: 1, Skipped: 1, Reasons: []reasonCount{{"failed", "rejected", 1}, {"skipped", "no_consent", 1}}},
		{Channel: "email", Sent: 5, Failed: 1, Reasons: []reasonCount{{"failed", "rejected", 1}}},
	}}
	got := api.stats(t, draft.ID)
	for i := range got.Channels {
		got.Channels[i].PausedSeconds = 0 // the pause after the 429 may just be over or not
	}
	if !got.equal(want) {
		t.Errorf("got  %+v\nwant %+v", got, want)
	}
	// Two rejected messages, a 500, a broken connection and a 429, after two calls to the LLM.
	expectLogs(t, logs, 7, "claude-test", request, "kaplan", "zebra", "Nilperi", "nilperi", "@example.com", "90555")
}

// expectLogs checks that there are at least so many JSON lines, that one of them is about the given
// word, and that no secret is in them.
func expectLogs(t *testing.T, logs *bytes.Buffer, lines int, about string, secrets ...string) {
	t.Helper()
	text := logs.String()
	got := strings.Split(strings.TrimSpace(text), "\n")
	for _, line := range got {
		var fields map[string]any
		if err := json.Unmarshal([]byte(line), &fields); err != nil || fields["msg"] == nil {
			t.Errorf("no JSON with a message: %q", line)
		}
	}
	if len(got) < lines || !strings.Contains(text, about) {
		t.Errorf("got %d lines, want at least %d and one with %q:\n%s", len(got), lines, about, text)
	}
	for _, secret := range secrets {
		if strings.Contains(text, secret) {
			t.Errorf("%q is in the logs:\n%s", secret, text)
		}
	}
}
