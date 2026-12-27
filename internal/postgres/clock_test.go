package postgres_test

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"smart-campaign-composer/internal/app"
	"smart-campaign-composer/internal/postgres"
	"smart-campaign-composer/internal/postgres/postgrestest"
)

// GON-6: the limit also holds when the clock of the database jumps while workers wait for their slots.
// In Docker a jump of 544 ms was measured.
func TestClockJumpKeepsTheRateLimit(t *testing.T) {
	const (
		workers = 2
		// More than the workers hold at once, so many messages get their slot after the jump.
		messages = workers*200 + 120
	)
	cases := []struct {
		name string
		jump time.Duration
	}{
		{"no jump", 0},
		{"small jump forward", 40 * time.Millisecond},
		{"jump forward", 544 * time.Millisecond},
		{"jump back", -544 * time.Millisecond},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel() // they mostly wait
			pool := postgrestest.New(t)
			insertUsers(t, pool, messages)
			mustExec(t, pool, `UPDATE users SET email_consent = false`)
			approveCampaign(t, postgres.NewStore(pool))
			mustExec(t, pool, fakeClock)

			provider := &recordingProvider{requests: map[string]int{}}
			ctx, stop := context.WithCancel(t.Context())
			var running sync.WaitGroup
			defer running.Wait()
			defer stop()
			var workerPool *pgxpool.Pool
			for range workers {
				workerPool = openWithFakeClock(t, pool)
				store := postgres.NewStore(workerPool)
				sender := app.NewSender(store, provider)
				running.Go(func() {
					store.Consume(ctx, func(ctx context.Context, m app.QueuedMessage) {
						if err := sender.Send(ctx, m); err != nil {
							t.Error(err)
						}
					})
				})
			}

			waitFor(t, "the first requests", func() bool { return len(provider.times()) >= 20 })
			mustExec(t, pool, `UPDATE fake_clock.jump SET size = $1`, c.jump)
			var jumped time.Duration
			if err := workerPool.QueryRow(t.Context(), `SELECT clock_timestamp() - pg_catalog.clock_timestamp()`).Scan(&jumped); err != nil {
				t.Fatal(err)
			}
			// The two clocks are read one after the other, so the difference is not exact.
			if (jumped - c.jump).Abs() > 30*time.Millisecond {
				t.Fatalf("the clock of the workers jumped by %v, want %v", jumped, c.jump)
			}
			waitFor(t, "all messages", func() bool {
				return count(t, pool, `SELECT count(*) FROM messages WHERE status <> 'sent'`) == 0
			})
			stop()
			running.Wait()

			times := provider.times()
			if len(times) != messages || len(provider.requests) != messages {
				t.Errorf("got %d requests for %d messages, want one for each of %d", len(times), len(provider.requests), messages)
			}
			most := mostWithinSecond(times)
			t.Logf("at most %d requests within a second", most)
			if most > 100 {
				t.Errorf("got %d requests within a second, want at most 100", most)
			}
		})
	}
}

// fakeClock replaces the clock functions of PostgreSQL for connections that look into its schema first.
// It cannot replace CURRENT_TIMESTAMP, which is not a function.
const fakeClock = `
	CREATE SCHEMA fake_clock;
	CREATE TABLE fake_clock.jump AS SELECT interval '0' AS size;
	CREATE FUNCTION fake_clock.clock_timestamp() RETURNS timestamptz VOLATILE
		RETURN pg_catalog.clock_timestamp() + (SELECT size FROM fake_clock.jump);
	CREATE FUNCTION fake_clock.statement_timestamp() RETURNS timestamptz STABLE
		RETURN pg_catalog.statement_timestamp() + (SELECT size FROM fake_clock.jump);
	CREATE FUNCTION fake_clock.transaction_timestamp() RETURNS timestamptz STABLE
		RETURN pg_catalog.transaction_timestamp() + (SELECT size FROM fake_clock.jump);
	CREATE FUNCTION fake_clock.now() RETURNS timestamptz STABLE
		RETURN pg_catalog.now() + (SELECT size FROM fake_clock.jump);`

func openWithFakeClock(t *testing.T, pool *pgxpool.Pool) *pgxpool.Pool {
	t.Helper()
	config := pool.Config()
	config.ConnConfig.RuntimeParams["search_path"] = "fake_clock, pg_catalog, public"
	fake, err := pgxpool.NewWithConfig(t.Context(), config)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(fake.Close)
	return fake
}

// recordingProvider accepts everything. The times it records do not depend on the wall clock.
type recordingProvider struct {
	mu       sync.Mutex
	arrived  []time.Time
	requests map[string]int
}

func (p *recordingProvider) Send(_ context.Context, d app.Delivery) (app.Answer, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.arrived = append(p.arrived, time.Now())
	p.requests[d.Key]++
	return app.Answer{Outcome: app.OutcomeAccepted}, nil
}

func (p *recordingProvider) times() []time.Time {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.arrived
}

// mostWithinSecond looks at every window of one second, wherever it starts.
func mostWithinSecond(times []time.Time) (most int) {
	start := 0
	for end := range times {
		for times[end].Sub(times[start]) >= time.Second {
			start++
		}
		most = max(most, end-start+1)
	}
	return most
}

func waitFor(t *testing.T, what string, done func() bool) {
	t.Helper()
	for deadline := time.Now().Add(30 * time.Second); !done(); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("waited 30 seconds for %s", what)
		}
	}
}
