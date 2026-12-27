package postgres_test

import (
	"math"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"smart-campaign-composer/internal/domain"
	"smart-campaign-composer/internal/postgres"
	"smart-campaign-composer/internal/postgres/postgrestest"
)

// installedAt lies in the past, so a seed that used the real clock would create future dates.
var installedAt = time.Date(2026, 1, 15, 9, 30, 0, 0, time.UTC)

// The subtests only read, so they share one seeded database.
func TestSeedContent(t *testing.T) {
	pool := postgrestest.New(t)
	mustSeed(t, pool, installedAt)

	t.Run("5000 users (K-046)", func(t *testing.T) {
		if got := count(t, pool, `SELECT count(*) FROM users`); got != 5000 {
			t.Errorf("got %d users, want 5000", got)
		}
	})

	t.Run("city and consent shares", func(t *testing.T) {
		shares := []struct {
			name, where string
			percent     float64
		}{
			{"İstanbul", `city = 'İstanbul'`, 25},
			{"both channels", `sms_consent AND email_consent`, 70},
			{"only SMS", `sms_consent AND NOT email_consent`, 10},
			{"only e-mail", `NOT sms_consent AND email_consent`, 10},
			{"no channel", `NOT sms_consent AND NOT email_consent`, 10},
		}
		for _, s := range shares {
			got := float64(count(t, pool, `SELECT count(*) FROM users WHERE `+s.where)) / 5000 * 100
			if math.Abs(got-s.percent) > 2 {
				t.Errorf("%s: got %.1f%%, want about %.0f%%", s.name, got, s.percent)
			}
		}
	})

	t.Run("edge cases exist", func(t *testing.T) {
		cases := []struct {
			name, where string
			atLeast     int
		}{
			{"empty name", `coalesce(first_name, '') = ''`, 1},
			{"whitespace-only name", `first_name ~ '^\s+$'`, 1},
			{"name longer than an e-mail subject (ICR-1)", `length(first_name) > 80`, 1},
			{"HTML in name", `first_name ~ '<[^>]+>'`, 1},
			{"template variable in name", `first_name LIKE '%{{first_name}}%'`, 1},
			{"a few unknown cities (SIS-5)", `city IS NULL`, 2},
			{"a few SMS recipients whose number the provider rejects", `phone LIKE '+90000%' AND sms_consent`, 2},
		}
		for _, c := range cases {
			if got := count(t, pool, `SELECT count(*) FROM users WHERE `+c.where); got < c.atLeast {
				t.Errorf("%s: got %d users, want at least %d", c.name, got, c.atLeast)
			}
		}
	})

	// In İstanbul, otherwise the city alone would keep them out of the example audience.
	t.Run("İstanbul user who ordered 20 days ago and used the cart 5 days ago (KIT-4)", func(t *testing.T) {
		got := count(t, pool, `
			SELECT count(*) FROM users u
			WHERE city = 'İstanbul'
			  AND (SELECT $1 - max(occurred_at) FROM orders WHERE user_id = u.id)
			      BETWEEN interval '19.5 days' AND interval '20.5 days'
			  AND (SELECT $1 - max(occurred_at) FROM cart_events WHERE user_id = u.id)
			      BETWEEN interval '4.5 days' AND interval '5.5 days'`, installedAt)
		if got == 0 {
			t.Error("no such user")
		}
	})

	t.Run("audience of the example request is not empty (K-046)", func(t *testing.T) {
		got := count(t, pool, `
			SELECT count(*) FROM users u
			WHERE city = 'İstanbul'
			  AND EXISTS (SELECT FROM cart_events WHERE user_id = u.id AND occurred_at >= $1)
			  AND NOT EXISTS (SELECT FROM orders WHERE user_id = u.id AND occurred_at >= $1)`,
			installedAt.Add(-30*24*time.Hour))
		if got == 0 {
			t.Error("audience is empty")
		}
	})

	t.Run("no date in the future", func(t *testing.T) {
		got := count(t, pool, `
			SELECT count(*) FROM (
				SELECT signed_up_at AS at FROM users
				UNION ALL SELECT occurred_at FROM cart_events
				UNION ALL SELECT occurred_at FROM orders
			) WHERE at > $1`, installedAt)
		if got != 0 {
			t.Errorf("%d dates are after the install time", got)
		}
	})

	t.Run("known cities are among the 81 provinces (KIT-2)", func(t *testing.T) {
		if got := count(t, pool, `SELECT count(*) FROM users WHERE city <> ALL($1)`, domain.Cities()); got != 0 {
			t.Errorf("%d users have another city", got)
		}
	})

	t.Run("e-mails are under example.com", func(t *testing.T) {
		if got := count(t, pool, `SELECT count(*) FROM users WHERE email !~ '[@.]example\.com$'`); got != 0 {
			t.Errorf("%d users have another domain", got)
		}
	})
}

// SIS-5: a restart neither duplicates the data nor undoes later changes.
func TestSeedAgainChangesNothing(t *testing.T) {
	pool := postgrestest.New(t)
	mustSeed(t, pool, installedAt)
	exec(t, pool, `UPDATE users SET sms_consent = NOT sms_consent WHERE id = (SELECT min(id) FROM users)`)
	before := snapshot(t, pool, installedAt)

	seeded, err := postgres.Seed(t.Context(), pool, installedAt.Add(24*time.Hour))
	if err != nil || seeded {
		t.Fatalf("second Seed = %v, %v; want false, nil", seeded, err)
	}
	if !slices.Equal(before, snapshot(t, pool, installedAt)) {
		t.Error("second Seed changed the data")
	}
}

// K-046: every install has the same users, only the dates move with the install time.
func TestSeedIsTheSameOnEveryInstall(t *testing.T) {
	first, second := postgrestest.New(t), postgrestest.New(t)
	later := installedAt.Add(100 * 24 * time.Hour)
	mustSeed(t, first, installedAt)
	mustSeed(t, second, later)

	if !slices.Equal(snapshot(t, first, installedAt), snapshot(t, second, later)) {
		t.Error("the two installs differ")
	}
}

func TestConcurrentSeedsRunOnce(t *testing.T) {
	pool := postgrestest.New(t)
	var seeded [2]bool
	var errs [2]error
	var wg sync.WaitGroup
	for i := range seeded {
		wg.Go(func() { seeded[i], errs[i] = postgres.Seed(t.Context(), pool, installedAt) })
	}
	wg.Wait()

	if errs[0] != nil || errs[1] != nil {
		t.Fatalf("errors: %v, %v", errs[0], errs[1])
	}
	if seeded[0] == seeded[1] {
		t.Errorf("seeded = %v, want exactly one true", seeded)
	}
	if got := count(t, pool, `SELECT count(*) FROM users`); got != 5000 {
		t.Errorf("got %d users, want 5000", got)
	}
}

func TestFailedSeedLeavesNothingBehind(t *testing.T) {
	pool := postgrestest.New(t)
	// Orders need existing users, so this fails after users were written.
	exec(t, pool, `ALTER TABLE orders ADD CONSTRAINT reject_all CHECK (false)`)

	if _, err := postgres.Seed(t.Context(), pool, installedAt); err == nil {
		t.Fatal("Seed succeeded, want an error")
	}
	if got := count(t, pool, `SELECT (SELECT count(*) FROM users) + (SELECT count(*) FROM cart_events)`); got != 0 {
		t.Errorf("%d rows left behind", got)
	}

	exec(t, pool, `ALTER TABLE orders DROP CONSTRAINT reject_all`)
	mustSeed(t, pool, installedAt)
}

func mustSeed(t *testing.T, pool *pgxpool.Pool, now time.Time) {
	t.Helper()
	seeded, err := postgres.Seed(t.Context(), pool, now)
	if err != nil || !seeded {
		t.Fatalf("Seed = %v, %v; want true, nil", seeded, err)
	}
}

// snapshot returns all seeded data as sorted lines, with dates written as their distance to now.
func snapshot(t *testing.T, pool *pgxpool.Pool, now time.Time) []string {
	t.Helper()
	rows, _ := pool.Query(t.Context(), `
		SELECT format('user %s %s %L %L %s %s %s', email, phone, first_name, city,
		              sms_consent, email_consent, $1::timestamptz - signed_up_at) AS line
		FROM users
		UNION ALL
		SELECT format('cart %s %s', email, $1::timestamptz - occurred_at)
		FROM cart_events JOIN users ON users.id = user_id
		UNION ALL
		SELECT format('order %s %s %s', email, amount_kurus, $1::timestamptz - occurred_at)
		FROM orders JOIN users ON users.id = user_id
		ORDER BY line`, now)
	lines, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	return lines
}

func count(t *testing.T, pool *pgxpool.Pool, sql string, args ...any) int {
	t.Helper()
	var n int
	if err := pool.QueryRow(t.Context(), sql, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func exec(t *testing.T, pool *pgxpool.Pool, sql string) {
	t.Helper()
	if _, err := pool.Exec(t.Context(), sql); err != nil {
		t.Fatal(err)
	}
}
