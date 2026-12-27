package main

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"smart-campaign-composer/internal/mockprovider"
	"smart-campaign-composer/internal/postgres/postgrestest"
)

// runAsWorker turns the test binary into the worker.
const runAsWorker = "RUN_AS_WORKER"

func TestMain(m *testing.M) {
	if os.Getenv(runAsWorker) != "" {
		main()
		return
	}
	os.Exit(m.Run())
}

// GON-2, GON-9: a worker is killed in the middle of its requests, as a real process.
func TestKilledWorkerLosesAndRepeatsNothing(t *testing.T) {
	const messages = 30 // more than a worker takes at once, so some are still waiting
	pool := postgrestest.New(t)
	queueMessages(t, pool, messages)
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
	if n := count(t, pool, `SELECT count(*) FROM messages WHERE status = 'sending'`); n == 0 {
		t.Fatal("no message was left behind, the worker was not killed in time")
	}

	// The claims of the dead worker run out.
	if _, err := pool.Exec(t.Context(), `UPDATE messages SET available_at = now() WHERE status = 'sending'`); err != nil {
		t.Fatal(err)
	}
	healthy.Store(true)
	worker = startWorker(t, pool, provider.URL)
	const unfinished = `SELECT count(*) FROM messages WHERE status IN ('pending', 'sending')`
	for deadline := time.Now().Add(20 * time.Second); count(t, pool, unfinished) > 0 && time.Now().Before(deadline); {
		time.Sleep(20 * time.Millisecond)
	}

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

func startWorker(t *testing.T, pool *pgxpool.Pool, providerURL string) *exec.Cmd {
	t.Helper()
	db := pool.Config().ConnConfig
	databaseURL := url.URL{
		Scheme: "postgres", User: url.UserPassword(db.User, db.Password),
		Host: fmt.Sprintf("%s:%d", db.Host, db.Port), Path: db.Database,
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

// queueMessages writes an approved campaign with one SMS per user.
func queueMessages(t *testing.T, pool *pgxpool.Pool, n int) {
	t.Helper()
	_, err := pool.Exec(t.Context(), `
		WITH campaign AS (
			INSERT INTO campaigns (request, llm, status, salutation) VALUES ('request', 'test', 'approved', 'Merhaba') RETURNING id
		), content AS (
			INSERT INTO campaign_contents (campaign_id, channel, subject, body) SELECT id, 'sms', '', 'Merhaba' FROM campaign
		), added AS (
			INSERT INTO users (phone, email, signed_up_at, sms_consent, email_consent)
			SELECT '+90555' || lpad(n::text, 7, '0'), n || '@example.com', now(), true, false FROM generate_series(1, $1::int) n
			RETURNING id, phone
		)
		INSERT INTO messages (campaign_id, user_id, channel, address)
		SELECT campaign.id, added.id, 'sms', added.phone FROM campaign, added`, n)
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
