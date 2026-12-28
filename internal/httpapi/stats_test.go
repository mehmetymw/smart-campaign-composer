package httpapi_test

import (
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"

	"smart-campaign-composer/internal/llm"
	"smart-campaign-composer/internal/postgres"
	"smart-campaign-composer/internal/provider"
)

const everyoneRequest = "Tüm kullanıcılara %10 indirim duyurusu gönder."

// TKP-1, TKP-2, TKP-3, TKP-6: what the dashboard shows of a campaign, next to another one.
func TestStats(t *testing.T) {
	api := newAPI(t, llm.Mock{})
	api.insertUsers(t, 21)
	campaign, other := api.approveEveryone(t), api.approveEveryone(t)

	// Every number is different, so a swapped one is noticed. What is left stays pending.
	api.endMessages(t, campaign, "sms", "sending", "", 2)
	api.endMessages(t, campaign, "sms", "sent", "", 4)
	api.endMessages(t, campaign, "sms", "failed", "rejected", 1)
	api.endMessages(t, campaign, "sms", "failed", "attempts_used_up", 2)
	api.endMessages(t, campaign, "sms", "failed", "expired", 3)
	api.endMessages(t, campaign, "sms", "uncertain", "attempts_used_up", 3)
	api.endMessages(t, campaign, "sms", "uncertain", "expired", 1)
	api.endMessages(t, campaign, "sms", "uncertain", "no_consent", 2)
	api.endMessages(t, campaign, "email", "sent", "", 7)
	api.endMessages(t, campaign, "email", "failed", "rejected", 5)
	api.endMessages(t, campaign, "email", "skipped", "no_consent", 8)
	api.endMessages(t, other, "sms", "failed", "rejected", 21)
	api.endMessages(t, other, "email", "uncertain", "expired", 21)

	want := stats{Finished: false, Channels: []channelStats{
		{Channel: "sms", Pending: 3, Sending: 2, Sent: 4, Failed: 6, Uncertain: 6, Reasons: []reasonCount{
			{"failed", "attempts_used_up", 2}, {"failed", "expired", 3}, {"failed", "rejected", 1},
			{"uncertain", "attempts_used_up", 3}, {"uncertain", "expired", 1}, {"uncertain", "no_consent", 2},
		}},
		{Channel: "email", Pending: 1, Sent: 7, Failed: 5, Skipped: 8, Reasons: []reasonCount{
			{"failed", "rejected", 5}, {"skipped", "no_consent", 8},
		}},
	}}
	if got := api.stats(t, campaign); !got.equal(want) {
		t.Errorf("got  %+v\nwant %+v", got, want)
	}
	want = stats{Finished: true, Channels: []channelStats{
		{Channel: "sms", Failed: 21, Reasons: []reasonCount{{"failed", "rejected", 21}}},
		{Channel: "email", Uncertain: 21, Reasons: []reasonCount{{"uncertain", "expired", 21}}},
	}}
	if got := api.stats(t, other); !got.equal(want) {
		t.Errorf("other campaign:\ngot  %+v\nwant %+v", got, want)
	}

	// The wording is free, but each reason needs its own.
	var texts struct {
		Channels []struct {
			Reasons []struct{ Reason, Message string }
		}
	}
	api.get(t, "/api/campaigns/"+campaign+"/stats", &texts)
	messages := map[string]string{} // by reason
	for _, channel := range texts.Channels {
		for _, r := range channel.Reasons {
			if known, exists := messages[r.Reason]; exists && known != r.Message {
				t.Errorf("%s is explained with %q and %q", r.Reason, known, r.Message)
			}
			messages[r.Reason] = r.Message
		}
	}
	reasons := map[string]string{} // by message
	for reason, message := range messages {
		if message == "" || message == reason || reasons[message] != "" {
			t.Errorf("%s is explained with %q, want a text of its own", reason, message)
		}
		reasons[message] = reason
	}
}

// GON-8, K-044: the dashboard shows how long the channel with the 429 still waits.
func TestStatsShowThePause(t *testing.T) {
	api := newAPI(t, llm.Mock{})
	api.insertUsers(t, 1)
	campaign := api.approveEveryone(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if channelOf(r) == "sms" {
			w.Header().Set("Retry-After", "120")
			w.WriteHeader(http.StatusTooManyRequests)
		}
	}))
	defer server.Close()
	paused := func() (sms, email int) {
		got := api.stats(t, campaign)
		return got.Channels[0].PausedSeconds, got.Channels[1].PausedSeconds
	}
	if sms, email := paused(); sms != 0 || email != 0 {
		t.Errorf("before the 429: got a pause of %d and %d seconds, want none", sms, email)
	}

	stopWorker := startWorker(postgres.NewStore(api.pool), provider.NewClient(server.URL, prometheus.NewRegistry()))
	for deadline := time.Now().Add(20 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		if got := api.stats(t, campaign); got.Channels[0].PausedSeconds > 0 && got.Channels[1].Sent == 1 {
			break
		}
	}
	stopWorker()
	if sms, email := paused(); sms < 90 || sms > 120 || email != 0 {
		t.Errorf("got a pause of %d seconds for SMS and %d for e-mail, want at most 120 and none", sms, email)
	}

	api.exec(t, `UPDATE send_slots SET paused_until = now() WHERE channel = 'sms'`)
	if sms, _ := paused(); sms != 0 {
		t.Errorf("after the pause: got %d seconds, want 0", sms)
	}
}

// insertUsers adds users with both consents.
func (a api) insertUsers(t *testing.T, count int) {
	t.Helper()
	a.exec(t, `
		INSERT INTO users (first_name, phone, email, signed_up_at, sms_consent, email_consent)
		SELECT 'Nilperi', '+90555' || lpad(n::text, 7, '0'), 'nilperi' || n || '@example.com', now(), true, true
		FROM generate_series(1, $1::int) n`, count)
}

// approveEveryone starts a campaign for all users on both channels.
func (a api) approveEveryone(t *testing.T) (id string) {
	t.Helper()
	draft := a.prepare(t, everyoneRequest)
	if status := a.approve(t, draft.ID, draft.Version, nil); status != http.StatusOK {
		t.Fatalf("approve: got %d, want 200", status)
	}
	return draft.ID
}

// endMessages gives a status to so many pending messages.
func (a api) endMessages(t *testing.T, campaign, channel, status, reason string, count int) {
	t.Helper()
	final := !slices.Contains([]string{"pending", "sending"}, status)
	a.exec(t, `
		UPDATE messages SET status = $3, reason = nullif($4, ''), finished_at = CASE WHEN $5 THEN now() END
		WHERE id IN (
			SELECT id FROM messages WHERE campaign_id = $1 AND channel = $2 AND status = 'pending' LIMIT $6
		)`, campaign, channel, status, reason, final, count)
}
