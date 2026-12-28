package httpapi_test

import (
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"

	"smart-campaign-composer/internal/llm"
)

// apiMetrics are all values in architecture section 12 that come from the API.
var apiMetrics = []string{
	`campaign_queue_messages{channel="sms",status="pending"}`,
	`campaign_queue_messages{channel="sms",status="sending"}`,
	`campaign_queue_messages{channel="email",status="pending"}`,
	`campaign_queue_messages{channel="email",status="sending"}`,
	`campaign_messages_total{channel="sms",status="sent"}`,
	`campaign_messages_total{channel="sms",status="failed"}`,
	`campaign_messages_total{channel="sms",status="skipped"}`,
	`campaign_messages_total{channel="sms",status="uncertain"}`,
	`campaign_messages_total{channel="email",status="sent"}`,
	`campaign_messages_total{channel="email",status="failed"}`,
	`campaign_messages_total{channel="email",status="skipped"}`,
	`campaign_messages_total{channel="email",status="uncertain"}`,
	`campaign_queue_oldest_waiting_seconds{channel="sms"}`,
	`campaign_queue_oldest_waiting_seconds{channel="email"}`,
	`campaign_llm_call_seconds_count{call="rule"}`,
	`campaign_llm_call_seconds_count{call="content"}`,
	`campaign_llm_errors_total{call="rule"}`,
	`campaign_llm_errors_total{call="content"}`,
	`campaign_llm_tokens_total{call="rule",type="input"}`,
	`campaign_llm_tokens_total{call="rule",type="output"}`,
	`campaign_llm_tokens_total{call="content",type="input"}`,
	`campaign_llm_tokens_total{call="content",type="output"}`,
}

// TKP-4: a metric that only appears with its first event cannot be told from a missing one.
func TestMetricsStartAtZero(t *testing.T) {
	registry := prometheus.NewRegistry()
	api := newAPIWithMetrics(t, registry, llm.New("", "", registry), time.Now)
	_, got := api.metrics(t)
	for _, name := range apiMetrics {
		if value, exists := got[name]; !exists || value != 0 {
			t.Errorf("%s: got %v, exists: %v, want 0", name, value, exists)
		}
	}
}

// TKP-4, K-045: the numbers of all campaigns together.
func TestQueueMetrics(t *testing.T) {
	api := newAPI(t, llm.Mock{})
	api.insertUsers(t, 21)
	first, second := api.approveEveryone(t), api.approveEveryone(t)
	api.endMessages(t, first, "sms", "sending", "", 1)
	api.endMessages(t, first, "sms", "sent", "", 2)
	api.endMessages(t, first, "sms", "failed", "rejected", 3)
	api.endMessages(t, first, "sms", "failed", "expired", 1)
	api.endMessages(t, first, "sms", "skipped", "no_consent", 5)
	api.endMessages(t, first, "sms", "uncertain", "expired", 6) // 3 stay pending
	api.endMessages(t, second, "sms", "sent", "", 20)           // 1 stays pending
	api.endMessages(t, first, "email", "sending", "", 21)
	api.endMessages(t, second, "email", "uncertain", "no_consent", 8)
	api.endMessages(t, second, "email", "sent", "", 13)

	text, got := api.metrics(t)
	for name, want := range map[string]float64{
		`campaign_queue_messages{channel="sms",status="pending"}`:     4,
		`campaign_queue_messages{channel="sms",status="sending"}`:     1,
		`campaign_messages_total{channel="sms",status="sent"}`:        22,
		`campaign_messages_total{channel="sms",status="failed"}`:      4,
		`campaign_messages_total{channel="sms",status="skipped"}`:     5,
		`campaign_messages_total{channel="sms",status="uncertain"}`:   6,
		`campaign_queue_messages{channel="email",status="pending"}`:   0,
		`campaign_queue_messages{channel="email",status="sending"}`:   21,
		`campaign_messages_total{channel="email",status="sent"}`:      13,
		`campaign_messages_total{channel="email",status="failed"}`:    0,
		`campaign_messages_total{channel="email",status="skipped"}`:   0,
		`campaign_messages_total{channel="email",status="uncertain"}`: 8,
	} {
		if value, exists := got[name]; !exists || value != want {
			t.Errorf("%s: got %v, exists: %v, want %v", name, value, exists, want)
		}
	}
	for _, secret := range []string{first, second, everyoneRequest, "Nilperi", "nilperi", "90555", "@example.com"} {
		if strings.Contains(text, secret) {
			t.Errorf("%q is in the metrics:\n%s", secret, text)
		}
	}
}

// TKP-4, architecture section 12: the age counts from the moment the message may be sent.
func TestOldestWaitingMessage(t *testing.T) {
	const minute, day = 60, 24 * 60 * 60
	cases := []struct {
		name string
		// Both messages are SMS.
		first, second string
		want          float64 // seconds
	}{
		{"waiting", `available_at = now() - interval '5 minutes'`, `available_at = now() - interval '2 minutes'`, 5 * minute},
		{"claim of a lost worker", `status = 'sending', available_at = now() - interval '5 minutes'`,
			`available_at = now() - interval '2 minutes'`, 5 * minute},
		{"more than a day", `available_at = now() - interval '50 hours'`, `available_at = now()`, 2*day + 120*minute},
		{"others are not waiting", `available_at = now() - interval '2 minutes'`,
			`status = 'sent', finished_at = now(), available_at = now() - interval '1 hour'`, 2 * minute},
		{"retry in the future and a working claim", `available_at = now() + interval '5 minutes'`,
			`status = 'sending', available_at = now() + interval '1 minute'`, 0},
		{"finished", `status = 'sent', finished_at = now(), available_at = now() - interval '1 hour'`,
			`status = 'skipped', reason = 'no_consent', finished_at = now(), available_at = now() - interval '1 hour'`, 0},
	}
	api := newAPI(t, llm.Mock{})
	api.insertUsers(t, 2)
	api.approveEveryone(t)
	// The other channel must not be mixed in.
	api.exec(t, `UPDATE messages SET available_at = now() - interval '9 days' WHERE channel = 'email'`)
	const sms, email = `campaign_queue_oldest_waiting_seconds{channel="sms"}`, `campaign_queue_oldest_waiting_seconds{channel="email"}`
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			api.exec(t, `UPDATE messages SET status = 'pending', reason = NULL, finished_at = NULL WHERE channel = 'sms'`)
			api.exec(t, `UPDATE messages SET `+c.first+` WHERE channel = 'sms' AND address = '+905550000001'`)
			api.exec(t, `UPDATE messages SET `+c.second+` WHERE channel = 'sms' AND address = '+905550000002'`)
			_, got := api.metrics(t)
			slack := 30.0 // for a slow machine
			if c.want == 0 {
				slack = 0
			}
			if got[sms] < c.want || got[sms] > c.want+slack {
				t.Errorf("got %v seconds, want %v or a little more", got[sms], c.want)
			}
			if got[email] < 9*day || got[email] > 9*day+30 {
				t.Errorf("e-mail: got %v seconds, want 9 days", got[email])
			}
		})
	}

	t.Run("keeps growing while the channel is paused", func(t *testing.T) {
		api.exec(t, `UPDATE send_slots SET paused_until = now() + interval '1 hour'`)
		api.exec(t, `UPDATE messages SET status = 'pending', reason = NULL, finished_at = NULL, available_at = now()`)
		_, before := api.metrics(t)
		time.Sleep(50 * time.Millisecond)
		_, after := api.metrics(t)
		if grown := after[sms] - before[sms]; grown < 0.05 || after[sms] > 30 {
			t.Errorf("got %v and 50 ms later %v seconds", before[sms], after[sms])
		}
	})
}

// Architecture section 12: what is in memory does not need the database.
func TestMetricsWithoutDatabase(t *testing.T) {
	registry := prometheus.NewRegistry()
	model := realLLMWithMetrics(t, registry, answer("end_turn", istanbulRule), streamed("refusal", ""))
	api := newAPIWithMetrics(t, registry, model, time.Now)
	api.prepare(t, exampleRequest)
	api.pool.Close()

	_, got := api.metrics(t)
	for name, want := range map[string]float64{
		`campaign_llm_call_seconds_count{call="rule"}`:         1,
		`campaign_llm_call_seconds_count{call="content"}`:      1,
		`campaign_llm_errors_total{call="rule"}`:               0,
		`campaign_llm_errors_total{call="content"}`:            1,
		`campaign_llm_tokens_total{call="rule",type="input"}`:  1,
		`campaign_llm_tokens_total{call="rule",type="output"}`: 1,
	} {
		if value, exists := got[name]; !exists || value != want {
			t.Errorf("%s: got %v, exists: %v, want %v", name, value, exists, want)
		}
	}
	// A zero would look like an empty queue.
	for name := range got {
		if strings.HasPrefix(name, "campaign_queue") || strings.HasPrefix(name, "campaign_messages") {
			t.Errorf("%s is there without the database", name)
		}
	}
}

// metrics returns the answer of the API and its values by name with labels.
func (a api) metrics(t *testing.T) (text string, values map[string]float64) {
	t.Helper()
	response, err := http.Get(a.url + "/metrics")
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	body, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatal(err)
	}
	if kind := response.Header.Get("Content-Type"); response.StatusCode != http.StatusOK || !strings.HasPrefix(kind, "text/plain") {
		t.Fatalf("got %d with %s, want 200 with text", response.StatusCode, kind)
	}
	values = map[string]float64{}
	for _, line := range metricLine.FindAllStringSubmatch(string(body), -1) {
		if values[line[1]], err = strconv.ParseFloat(line[2], 64); err != nil {
			t.Errorf("%s has no number: %v", line[0], err)
		}
	}
	return string(body), values
}

var metricLine = regexp.MustCompile(`(?m)^([a-z_]+(?:\{.*\})?) (\S+)$`)
