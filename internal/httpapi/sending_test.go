package httpapi_test

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/prometheus/client_golang/prometheus"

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

	received := &recorder{provider: api.newProvider(t, mockprovider.Faults{}), texts: map[string][]string{}}
	server := httptest.NewServer(received)
	defer server.Close()
	stopWorker := startWorker(postgres.NewStore(api.pool), provider.NewClient(server.URL, prometheus.NewRegistry()))
	api.waitUntilFinished(t, draft.ID)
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

// GON-2: the provider accepts every message, but the connection breaks before the first answer.
func TestLostAnswerDoesNotRepeatTheMessage(t *testing.T) {
	api := newAPI(t, llm.Mock{})
	api.insertIstanbulUsersWithCart(t)
	draft := api.prepare(t, exampleRequest)
	if status := api.approve(t, draft.ID, draft.Version, nil); status != http.StatusOK {
		t.Fatalf("approve: got %d, want 200", status)
	}

	healthy, dropping := api.newProvider(t, mockprovider.Faults{}), api.newProvider(t, mockprovider.Faults{DropRate: 1})
	var seen sync.Map
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, repeated := seen.LoadOrStore(r.Header.Get("Idempotency-Key"), true); repeated {
			healthy.ServeHTTP(w, r)
		} else {
			dropping.ServeHTTP(w, r)
		}
	}))
	defer server.Close()
	stopWorker := startWorker(postgres.NewStore(api.pool), provider.NewClient(server.URL, prometheus.NewRegistry()))
	api.waitUntilFinished(t, draft.ID)
	stopWorker()

	want := stats{Finished: true, Channels: []channelStats{{Channel: "sms", Sent: 2}, {Channel: "email", Sent: 2}}}
	if got := api.stats(t, draft.ID); !got.equal(want) {
		t.Errorf("got %+v, want %+v", got, want)
	}
	// Repeats are looked up by address: a second message with a new key would be found too.
	if got := api.accepted(t); !slices.Equal(got, permitted) {
		t.Errorf("the provider accepted messages to %q, want %q", got, permitted)
	}
}

// KAN-4, KAN-6, K-050: only the given consent of the given user is withdrawn, also for queued messages.
func TestWithdrawnConsentStopsQueuedMessage(t *testing.T) {
	api := newAPI(t, llm.Mock{})
	api.insertIstanbulUsersWithCart(t)
	draft := api.prepare(t, exampleRequest)
	if status := api.approve(t, draft.ID, draft.Version, nil); status != http.StatusOK {
		t.Fatalf("approve: got %d, want 200", status)
	}

	var user int64 // has both consents
	if err := api.pool.QueryRow(t.Context(), `SELECT id FROM users WHERE email = '1@example.com'`).Scan(&user); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"999999/consents/sms", "nobody/consents/sms", fmt.Sprintf("%d/consents/fax", user)} {
		if status := api.withdraw(t, path); status != http.StatusNotFound {
			t.Errorf("%s: got %d, want 404", path, status)
		}
	}
	for _, when := range []string{"first time", "again"} {
		if status := api.withdraw(t, fmt.Sprintf("%d/consents/sms", user)); status != http.StatusNoContent {
			t.Errorf("%s: got %d, want 204", when, status)
		}
	}

	server := httptest.NewServer(api.newProvider(t, mockprovider.Faults{}))
	defer server.Close()
	stopWorker := startWorker(postgres.NewStore(api.pool), provider.NewClient(server.URL, prometheus.NewRegistry()))
	api.waitUntilFinished(t, draft.ID)
	stopWorker()

	want := stats{Finished: true, Channels: []channelStats{
		{Channel: "sms", Sent: 1, Skipped: 1, Reasons: []reasonCount{{"skipped", "no_consent", 1}}},
		{Channel: "email", Sent: 2},
	}}
	if got := api.stats(t, draft.ID); !got.equal(want) {
		t.Errorf("got %+v, want %+v", got, want)
	}
	wantAccepted := []string{"email 1@example.com", "email 3@example.com", "sms +905550000002"}
	if got := api.accepted(t); !slices.Equal(got, wantAccepted) {
		t.Errorf("the provider accepted messages to %q, want %q", got, wantAccepted)
	}
}

// newProvider returns a mock provider. All of them share what they remember.
func (a api) newProvider(t *testing.T, faults mockprovider.Faults) http.Handler {
	t.Helper()
	store, err := mockprovider.NewStore(t.Context(), a.pool)
	if err != nil {
		t.Fatal(err)
	}
	return mockprovider.NewHandler(store, faults)
}

// accepted returns "channel address" for each message the provider accepted, sorted.
func (a api) accepted(t *testing.T) []string {
	t.Helper()
	rows, err := a.pool.Query(t.Context(), `SELECT channel || ' ' || recipient FROM provider_messages WHERE accepted`)
	if err != nil {
		t.Fatal(err)
	}
	messages, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(messages)
	return messages
}

func (a api) withdraw(t *testing.T, path string) int {
	t.Helper()
	request, err := http.NewRequest(http.MethodDelete, a.url+"/api/users/"+path, nil)
	if err != nil {
		t.Fatal(err)
	}
	response, err := http.DefaultClient.Do(request)
	return decode(t, response, err, nil)
}

// waitUntilFinished gives up after a while, the check of the final numbers then fails.
func (a api) waitUntilFinished(t *testing.T, id string) {
	t.Helper()
	for deadline := time.Now().Add(20 * time.Second); !a.stats(t, id).Finished && time.Now().Before(deadline); {
		time.Sleep(20 * time.Millisecond)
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

// channelOf reads the channel of a request to the provider.
func channelOf(r *http.Request) string {
	var m struct{ Channel string }
	_ = json.NewDecoder(r.Body).Decode(&m)
	return m.Channel
}

// stats is the JSON the page reads (web/src/api.ts).
type stats struct {
	Finished bool
	Channels []channelStats
}

type channelStats struct {
	Channel                                            string
	Pending, Sending, Sent, Failed, Skipped, Uncertain int
	Reasons                                            []reasonCount
	PausedSeconds                                      int `json:"paused_seconds"`
}

type reasonCount struct {
	Status, Reason string
	Count          int
}

func (s stats) equal(other stats) bool { return reflect.DeepEqual(s, other) }

// stats sorts the reasons, because their order is free, and leaves out an empty list.
func (a api) stats(t *testing.T, id string) stats {
	t.Helper()
	var got stats
	if status := a.get(t, "/api/campaigns/"+id+"/stats", &got); status != http.StatusOK {
		t.Fatalf("stats: got %d, want 200", status)
	}
	for i := range got.Channels {
		reasons := &got.Channels[i].Reasons
		if *reasons == nil {
			t.Error("reasons is null or missing, the page expects an array")
		}
		if len(*reasons) == 0 {
			*reasons = nil
		}
		slices.SortFunc(*reasons, func(a, b reasonCount) int {
			return cmp.Or(cmp.Compare(a.Status, b.Status), cmp.Compare(a.Reason, b.Reason))
		})
	}
	return got
}
