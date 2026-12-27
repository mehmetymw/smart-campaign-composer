package httpapi_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"smart-campaign-composer/internal/app"
	"smart-campaign-composer/internal/llm"
	"smart-campaign-composer/internal/mockprovider"
	"smart-campaign-composer/internal/postgres"
	"smart-campaign-composer/internal/provider"
)

// SIS-2, GON-2: from the example request to the last message, over real HTTP and PostgreSQL.
func TestExampleRequestReachesEveryoneOnce(t *testing.T) {
	api := newAPI(t, llm.Mock{})
	api.insertIstanbulUsersWithCart(t)
	api.exec(t, `UPDATE users SET first_name = 'Ayşe' WHERE email = '1@example.com'`)
	draft := api.prepare(t, exampleRequest)
	if status := api.approve(t, draft.ID, draft.Version, nil); status != http.StatusOK {
		t.Fatalf("approve: got %d, want 200", status)
	}
	// Buying after the approval does not remove anyone (ONY-4).
	api.exec(t, `INSERT INTO orders (user_id, amount_kurus, occurred_at) SELECT id, 10000, now() FROM users`)

	waiting := stats{Finished: false, Channels: []channelStats{{Channel: "sms", Pending: 2}, {Channel: "email", Pending: 2}}}
	if got := api.stats(t, draft.ID); !got.equal(waiting) {
		t.Errorf("before the worker starts: got %+v, want %+v", got, waiting)
	}

	received := &recorder{provider: mockprovider.NewHandler(), texts: map[string][]string{}}
	server := httptest.NewServer(received)
	defer server.Close()
	stopWorker := startWorker(postgres.NewStore(api.pool), provider.NewClient(server.URL))
	for deadline := time.Now().Add(20 * time.Second); !api.stats(t, draft.ID).Finished && time.Now().Before(deadline); {
		time.Sleep(20 * time.Millisecond)
	}
	stopWorker()

	done := stats{Finished: true, Channels: []channelStats{{Channel: "sms", Sent: 2}, {Channel: "email", Sent: 2}}}
	if got := api.stats(t, draft.ID); !got.equal(done) {
		t.Errorf("at the end: got %+v, want %+v", got, done)
	}
	// Repeats are looked up by address: a second message with a new key would be found too.
	if got := slices.Sorted(maps.Keys(received.texts)); !slices.Equal(got, permitted) {
		t.Errorf("got messages to %q, want %q", got, permitted)
	}
	for to, texts := range received.texts {
		if len(texts) != 1 {
			t.Errorf("%s got %d messages, want 1", to, len(texts))
		}
		name := draft.Content.Salutation // everyone else has no name (ICR-5)
		if strings.Contains(to, "1@example.com") || strings.Contains(to, "0000001") {
			name = "Ayşe"
		}
		if !strings.HasPrefix(texts[0], name+",") {
			t.Errorf("%s got %q, want it to address %q", to, texts[0], name)
		}
	}
}

// startWorker connects the queue and the sender. The returned function waits until both have stopped.
func startWorker(store *postgres.Store, provider app.Provider) (stop func()) {
	sender := app.NewSender(store, provider)
	ctx, cancel := context.WithCancel(context.Background())
	var worker sync.WaitGroup
	worker.Go(func() {
		store.Consume(ctx, func(ctx context.Context, m app.QueuedMessage) { _ = sender.Send(ctx, m) })
	})
	return func() {
		cancel()
		worker.Wait()
	}
}

// recorder keeps the text of every request by "channel address" before the provider answers.
type recorder struct {
	provider http.Handler
	mu       sync.Mutex
	texts    map[string][]string
}

func (r *recorder) ServeHTTP(w http.ResponseWriter, request *http.Request) {
	body, _ := io.ReadAll(request.Body)
	var m struct{ Channel, To, Body string }
	_ = json.Unmarshal(body, &m)
	r.mu.Lock()
	r.texts[m.Channel+" "+m.To] = append(r.texts[m.Channel+" "+m.To], m.Body)
	r.mu.Unlock()
	request.Body = io.NopCloser(bytes.NewReader(body))
	r.provider.ServeHTTP(w, request)
}

// stats is the JSON the page reads (web/src/api.ts).
type stats struct {
	Finished bool
	Channels []channelStats
}

type channelStats struct {
	Channel                                            string
	Pending, Sending, Sent, Failed, Skipped, Uncertain int
}

func (s stats) equal(other stats) bool {
	return s.Finished == other.Finished && slices.Equal(s.Channels, other.Channels)
}

func (a api) stats(t *testing.T, id string) stats {
	t.Helper()
	var got stats
	if status := a.get(t, "/api/campaigns/"+id+"/stats", &got); status != http.StatusOK {
		t.Fatalf("stats: got %d, want 200", status)
	}
	return got
}
