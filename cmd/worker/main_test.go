package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"smart-campaign-composer/internal/mockprovider"
	"smart-campaign-composer/internal/openfiles"
	"smart-campaign-composer/internal/postgres/postgrestest"
)

// runAsWorker turns the test binary into the worker.
const runAsWorker = "RUN_AS_WORKER"

func TestMain(m *testing.M) {
	if os.Getenv(runAsWorker) != "" {
		main()
		return
	}
	// The provider of these tests runs in this process. It must not hold up connections itself.
	openfiles.Reserve(openFiles)
	os.Exit(m.Run())
}

// GON-2, GON-9: a worker is killed in the middle of its requests, as a real process.
func TestKilledWorkerLosesAndRepeatsNothing(t *testing.T) {
	const messages = 30 // most of them still wait for their slot when the first ones arrive
	pool := postgrestest.New(t)
	queueMessages(t, pool, messages, 0)
	store, err := mockprovider.NewStore(t.Context(), pool)
	if err != nil {
		t.Fatal(err)
	}
	mock := mockprovider.NewHandler(store, mockprovider.Faults{})

	// The first worker never gets an answer. Every second message is accepted all the same.
	var healthy atomic.Bool
	var arrived atomic.Int64
	accepted := make(chan struct{}, messages)
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if healthy.Load() {
			mock.ServeHTTP(w, r)
			return
		}
		if arrived.Add(1)%2 == 0 {
			mock.ServeHTTP(httptest.NewRecorder(), r)
			accepted <- struct{}{}
		} else {
			_, _ = io.Copy(io.Discard, r.Body)
		}
		<-r.Context().Done()
	}))
	t.Cleanup(provider.Close)

	worker := startWorker(t, pool, provider.URL)
	select {
	case <-accepted:
	case <-time.After(20 * time.Second):
		t.Fatal("the first worker sent nothing")
	}
	if err := worker.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_ = worker.Wait()
	// PostgreSQL may still be busy with its last commands, and one of them could renew a claim.
	waitForNone(t, pool, `SELECT count(*) FROM pg_stat_activity
		WHERE datname = current_database() AND application_name = 'worker'`)
	if n := count(t, pool, `SELECT count(*) FROM messages WHERE status = 'sending'`); n == 0 {
		t.Fatal("no message was left behind, the worker was not killed in time")
	}

	// The claims of the dead worker run out.
	if _, err := pool.Exec(t.Context(), `UPDATE messages SET available_at = now() WHERE status = 'sending'`); err != nil {
		t.Fatal(err)
	}
	healthy.Store(true)
	worker = startWorker(t, pool, provider.URL)
	waitUntilFinished(t, pool)

	if n := count(t, pool, `SELECT count(*) FROM messages WHERE status = 'sent'`); n != messages {
		t.Errorf("got %d sent messages, want %d", n, messages)
	}
	// Repeats are looked up by address: a second message with a new key would be found too.
	total := count(t, pool, `SELECT count(*) FROM provider_messages WHERE accepted`)
	recipients := count(t, pool, `SELECT count(DISTINCT (channel, recipient)) FROM provider_messages WHERE accepted`)
	if total != messages || recipients != messages {
		t.Errorf("the provider accepted %d messages for %d recipients, want %d for %d", total, recipients, messages, messages)
	}

	// docker compose stop.
	if err := worker.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	if err := worker.Wait(); err != nil {
		t.Errorf("stopped worker: got %v, want a clean exit", err)
	}
}

// GON-6, K-011, K-040 and architecture section 8: all workers together keep to the limit, also with
// retries, and a worker refills every free place without waiting for the other messages it took.
// The speed is only logged, it depends on the machine.
func TestWorkersShareTheRateLimit(t *testing.T) {
	const (
		messages   = 300 // per channel, the first request for each one fails
		measured   = 500 // requests per channel in about 5.5 seconds, 200 of them are retries
		answerTime = time.Second
		// Nothing is answered before so many requests of the channel are open. 3 workers that wait
		// for each group of 20 messages never have more than 60.
		together = 100
		// The workers give up on a request after 10 seconds.
		patience = 8 * time.Second
	)
	pool := postgrestest.New(t)
	queueMessages(t, pool, messages, messages)
	arrivals := &arrivals{}
	answering := map[string]chan struct{}{"sms": make(chan struct{}), "email": make(chan struct{})}
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n, first := arrivals.add(r)
		channel := r.Header.Get("Channel")
		if n == together {
			close(answering[channel])
		}
		select {
		case <-answering[channel]:
		case <-r.Context().Done():
			return
		}
		select {
		case <-time.After(answerTime):
		case <-r.Context().Done():
			return
		}
		if first {
			w.WriteHeader(http.StatusInternalServerError)
		}
	}))
	t.Cleanup(provider.Close)
	for range 3 {
		startWorker(t, pool, provider.URL)
	}
	giveUp := time.After(patience)
	for channel, started := range answering {
		select {
		case <-started:
		case <-giveUp:
			t.Fatalf("%s: got %d requests at the same time, want %d", channel, len(arrivals.of(channel)), together)
		}
	}
	for deadline := time.Now().Add(20 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		if len(arrivals.of("sms")) >= measured && len(arrivals.of("email")) >= measured {
			break
		}
	}

	for _, channel := range []string{"sms", "email"} {
		times := arrivals.of(channel)
		if len(times) < measured {
			t.Fatalf("%s: got %d requests in 20 seconds, want %d", channel, len(times), measured)
		}
		expectWithinLimit(t, channel, times)
		// The first second is left out, the workers start one after another.
		steady := times[90:measured]
		t.Logf("%s: %.1f requests per second", channel, float64(len(steady)-1)/steady[len(steady)-1].Sub(steady[0]).Seconds())
	}
}

// GON-8, K-041: one 429 stops the channel for all workers, also for messages that have their slot
// already. It is no attempt, and the other channel goes on.
//
// The database measures the pause, and in Docker its clock can jump by seconds. A run in which that
// happens says nothing about the pause, so it is repeated. A run that fails is not.
func TestThrottledChannelPausesForAllWorkers(t *testing.T) {
	for range 3 {
		steady := false
		t.Run("run", func(t *testing.T) { steady = throttleSMS(t) })
		if steady || t.Failed() {
			return
		}
	}
	t.Fatal("the clock jumped in every run")
}

// throttleSMS reports false if the clock jumped, and then has not checked the times.
func throttleSMS(t *testing.T) (steady bool) {
	const (
		pause = 2 * time.Second
		// Requests may still arrive until the worker has read the answer and stored the pause.
		notice = 200 * time.Millisecond
	)
	started := time.Now()
	pool := postgrestest.New(t)
	queueMessages(t, pool, 150, 250)
	arrivals := &arrivals{}
	var throttledAt atomic.Pointer[time.Time]
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if n, _ := arrivals.add(r); n == 30 && r.Header.Get("Channel") == "sms" {
			now := time.Now()
			throttledAt.Store(&now)
			w.Header().Set("Retry-After", "2")
			w.WriteHeader(http.StatusTooManyRequests)
		}
	}))
	t.Cleanup(provider.Close)
	for range 2 {
		startWorker(t, pool, provider.URL)
	}
	waitUntilFinished(t, pool)

	if n := count(t, pool, `SELECT count(*) FROM messages WHERE status = 'sent' AND attempts = 1`); n != 400 {
		t.Errorf("got %d messages sent with 1 attempt, want 400", n)
	}
	if throttledAt.Load() == nil {
		t.Fatal("no request got 429")
	}
	if jump := clockJump(started); jump.Abs() > 10*time.Millisecond {
		t.Logf("the clock jumped by %v", jump)
		return false
	}
	during := func(channel string) (n int) {
		for _, at := range arrivals.of(channel) {
			if after := at.Sub(*throttledAt.Load()); after > notice && after < pause {
				n++
			}
		}
		return n
	}
	if n := during("sms"); n != 0 {
		t.Errorf("%d SMS arrived during the pause, want none", n)
	}
	if n := during("email"); n < 100 { // 162 at 90 per second
		t.Errorf("%d e-mails arrived during the pause of SMS, want at least 100", n)
	}
	for _, channel := range []string{"sms", "email"} {
		expectWithinLimit(t, channel, arrivals.of(channel))
	}
	return true
}

// clockJump returns how much more time has passed since start on the wall clock, which the
// database uses too, than on the steady clock of this process.
func clockJump(start time.Time) time.Duration {
	now := time.Now()
	return now.Round(0).Sub(start.Round(0)) - now.Sub(start) // Round(0) leaves the steady clock out
}

// TKP-4, TKP-5, K-045: the worker process reports what it did itself, on its own port. A single
// worker, because a second one could not listen on the same port in this container.
func TestWorkerServesMetricsAndHealth(t *testing.T) {
	pool := postgrestest.New(t)
	queueMessages(t, pool, 3, 1)
	arrivals := &arrivals{}
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// The first SMS fails once, and the only e-mail comes too early once.
		if n, _ := arrivals.add(r); n > 1 {
			return
		}
		if r.Header.Get("Channel") == "sms" {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		w.Header().Set("Retry-After", "1")
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	t.Cleanup(provider.Close)
	startWorker(t, pool, provider.URL)
	waitUntilFinished(t, pool)

	if status, body := fetch(t, "/health/ready"); status != http.StatusOK {
		t.Errorf("ready: got %d with %q, want 200", status, body)
	}
	status, body := fetch(t, "/metrics")
	if status != http.StatusOK {
		t.Errorf("metrics: got %d, want 200", status)
	}
	for _, want := range []string{
		`campaign_provider_response_seconds_count{channel="sms"} 4`,
		`campaign_provider_response_seconds_count{channel="email"} 2`,
		`campaign_send_retries_total{channel="sms"} 1`,
		`campaign_send_retries_total{channel="email"} 0`,
		`campaign_provider_throttled_total{channel="sms"} 0`,
		`campaign_provider_throttled_total{channel="email"} 1`,
	} {
		if !strings.Contains(body, want+"\n") {
			t.Errorf("%s is missing in the metrics:\n%s", want, body)
		}
	}
	// The sum over all workers would count each message several times.
	if strings.Contains(body, "campaign_queue") || strings.Contains(body, "campaign_messages") {
		t.Errorf("the worker reports the state of the queue, which only the API should:\n%s", body)
	}
}

// fetch asks the running worker.
func fetch(t *testing.T, path string) (status int, body string) {
	t.Helper()
	response, err := http.Get("http://127.0.0.1:9100" + path)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	content, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatal(err)
	}
	return response.StatusCode, string(content)
}

// arrivals records when requests reach the provider.
type arrivals struct {
	mu    sync.Mutex
	times map[string][]time.Time
	keys  map[string]bool
}

// add returns the number of the request on its channel and whether it is the first with its key.
// It leaves the channel in the header of the request.
func (a *arrivals) add(r *http.Request) (n int, first bool) {
	at := time.Now()
	var m struct{ Channel string }
	_ = json.NewDecoder(r.Body).Decode(&m)
	r.Header.Set("Channel", m.Channel)
	key := r.Header.Get("Idempotency-Key")

	a.mu.Lock()
	defer a.mu.Unlock()
	if a.times == nil {
		a.times, a.keys = map[string][]time.Time{}, map[string]bool{}
	}
	first = !a.keys[key]
	a.keys[key] = true
	a.times[m.Channel] = append(a.times[m.Channel], at)
	return len(a.times[m.Channel]), first
}

// of returns the arrivals on the channel in order.
func (a *arrivals) of(channel string) []time.Time {
	a.mu.Lock()
	defer a.mu.Unlock()
	return slices.SortedFunc(slices.Values(a.times[channel]), time.Time.Compare)
}

// expectWithinLimit checks every window of one second, wherever it starts.
func expectWithinLimit(t *testing.T, channel string, times []time.Time) {
	t.Helper()
	most, start := 0, 0
	for end := range times {
		for times[end].Sub(times[start]) >= time.Second {
			start++
		}
		most = max(most, end-start+1)
	}
	t.Logf("%s: at most %d requests within a second", channel, most)
	if most > 100 {
		t.Errorf("%s: got %d requests within a second, want at most 100", channel, most)
	}
}

func startWorker(t *testing.T, pool *pgxpool.Pool, providerURL string) *exec.Cmd {
	t.Helper()
	db := pool.Config().ConnConfig
	databaseURL := url.URL{
		Scheme: "postgres", User: url.UserPassword(db.User, db.Password),
		Host: fmt.Sprintf("%s:%d", db.Host, db.Port), Path: db.Database,
		RawQuery: "application_name=worker",
	}
	worker := exec.Command(os.Args[0])
	worker.Env = append(os.Environ(), runAsWorker+"=1", "DATABASE_URL="+databaseURL.String(), "PROVIDER_URL="+providerURL)
	worker.Stdout, worker.Stderr = t.Output(), t.Output()
	if err := worker.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = worker.Process.Kill()
		_ = worker.Wait()
	})
	return worker
}

func waitUntilFinished(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	waitForNone(t, pool, `SELECT count(*) FROM messages WHERE status IN ('pending', 'sending')`)
}

// waitForNone waits until the query counts nothing. It gives up after a while, the later checks then fail.
func waitForNone(t *testing.T, pool *pgxpool.Pool, sql string) {
	t.Helper()
	for deadline := time.Now().Add(20 * time.Second); count(t, pool, sql) > 0 && time.Now().Before(deadline); {
		time.Sleep(20 * time.Millisecond)
	}
}

// queueMessages writes an approved campaign with so many SMS and e-mails, at most one of each per user.
func queueMessages(t *testing.T, pool *pgxpool.Pool, sms, email int) {
	t.Helper()
	_, err := pool.Exec(t.Context(), `
		WITH campaign AS (
			INSERT INTO campaigns (request, llm, status, salutation) VALUES ('request', 'test', 'approved', 'Merhaba') RETURNING id
		), content AS (
			INSERT INTO campaign_contents (campaign_id, channel, subject, body) SELECT id, channel, 'Merhaba', 'Merhaba' FROM campaign, unnest(ARRAY['sms', 'email']) channel
		), added AS (
			INSERT INTO users (phone, email, signed_up_at, sms_consent, email_consent)
			SELECT '+90555' || lpad(n::text, 7, '0'), n || '@example.com', now(), true, true
			FROM generate_series(1, greatest($1::int, $2::int)) n
			RETURNING id, phone, email
		)
		INSERT INTO messages (campaign_id, user_id, channel, address)
		SELECT campaign.id, added.id, 'sms', phone FROM campaign, added WHERE right(phone, 7)::int <= $1
		UNION ALL
		SELECT campaign.id, added.id, 'email', email FROM campaign, added WHERE right(phone, 7)::int <= $2`, sms, email)
	if err != nil {
		t.Fatal(err)
	}
}

func count(t *testing.T, pool *pgxpool.Pool, sql string) (n int) {
	t.Helper()
	if err := pool.QueryRow(t.Context(), sql).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}
