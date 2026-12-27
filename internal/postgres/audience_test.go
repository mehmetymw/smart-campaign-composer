package postgres_test

import (
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"smart-campaign-composer/internal/app"
	"smart-campaign-composer/internal/domain"
	"smart-campaign-composer/internal/postgres"
	"smart-campaign-composer/internal/postgres/postgrestest"
)

// calculatedAt is not today, so a query that used the database clock would fail.
var calculatedAt = time.Date(2026, 3, 10, 12, 0, 0, 0, time.UTC)

const day = 24 * time.Hour

// Each case has one user and asks whether the rule selects them.
func TestWhoIsInTheAudience(t *testing.T) {
	const (
		inIstanbul       = `{"type": "city", "op": "in", "values": ["İstanbul"]}`
		inIstanbulAnkara = `{"type": "city", "op": "in", "values": ["İstanbul", "Ankara"]}`
		cartIn30         = `{"type": "cart_add", "op": "did", "last": {"value": 30, "unit": "day"}}`
		noCartIn30       = `{"type": "cart_add", "op": "did_not", "last": {"value": 30, "unit": "day"}}`
		cartEver         = `{"type": "cart_add", "op": "did"}`
		boughtIn30       = `{"type": "purchase", "op": "did", "last": {"value": 30, "unit": "day"}}`
		boughtIn90       = `{"type": "purchase", "op": "did", "last": {"value": 90, "unit": "day"}}`
		notBoughtIn30    = `{"type": "purchase", "op": "did_not", "last": {"value": 30, "unit": "day"}}`
		neverBought      = `{"type": "purchase", "op": "did_not"}`

		example = inIstanbul + "," + cartIn30 + "," + notBoughtIn30
	)
	type ago = []time.Duration
	cases := []struct {
		name         string
		city         any // nil is unknown
		carts        ago
		orders       ago
		criteria     string
		wantSelected bool
	}{
		{"example: cart 5 days ago, no order", "İstanbul", ago{5 * day}, nil, example, true},
		{"example: ordered 20 days ago, cart 5 days ago (KIT-4)", "İstanbul", ago{5 * day}, ago{20 * day}, example, false},
		{"example: last order 40 days ago", "İstanbul", ago{5 * day}, ago{40 * day}, example, true},
		{"example: other city", "Ankara", ago{5 * day}, nil, example, false},
		{"example: no cart", "İstanbul", nil, nil, example, false},

		{"city in the list", "Ankara", nil, nil, inIstanbulAnkara, true},
		{"city not in the list", "İzmir", nil, nil, inIstanbulAnkara, false},
		{"unknown city (KIT-11)", nil, nil, nil, inIstanbulAnkara, false},

		{"cart just inside 30 days (KIT-5)", "İzmir", ago{30*day - time.Second}, nil, cartIn30, true},
		{"cart exactly 30 days ago counts", "İzmir", ago{30 * day}, nil, cartIn30, true},
		{"cart just outside 30 days", "İzmir", ago{30*day + time.Second}, nil, cartIn30, false},
		{"no cart: just inside 30 days", "İzmir", ago{30*day - time.Second}, nil, noCartIn30, false},
		{"no cart: just outside 30 days", "İzmir", ago{30*day + time.Second}, nil, noCartIn30, true},
		{"order just inside 30 days", "İzmir", nil, ago{30*day - time.Second}, boughtIn30, true},
		{"order just outside 30 days", "İzmir", nil, ago{30*day + time.Second}, boughtIn30, false},
		{"no order: just inside 30 days", "İzmir", nil, ago{30*day - time.Second}, notBoughtIn30, false},
		{"no order: exactly 30 days ago counts", "İzmir", nil, ago{30 * day}, notBoughtIn30, false},
		{"no order: just outside 30 days", "İzmir", nil, ago{30*day + time.Second}, notBoughtIn30, true},

		{"no period covers all time: did", "İzmir", ago{3000 * day}, nil, cartEver, true},
		{"no period covers all time: did not", "İzmir", nil, ago{3000 * day}, neverBought, false},
		{"no activity at all is not unknown (KIT-11)", nil, nil, nil, noCartIn30 + "," + neverBought, true},
		{"no activity at all did not buy", "İzmir", nil, nil, boughtIn30, false},

		{"each criterion has its own period: both match", "İzmir", ago{5 * day}, ago{60 * day}, cartIn30 + "," + boughtIn90, true},
		{"each criterion has its own period: cart too old", "İzmir", ago{60 * day}, ago{60 * day}, cartIn30 + "," + boughtIn90, false},

		{"bought in 90 but not in 30 days: 60 days ago (KIT-3)", "İzmir", nil, ago{60 * day}, boughtIn90 + "," + notBoughtIn30, true},
		{"bought in 90 but not in 30 days: also 10 days ago", "İzmir", nil, ago{60 * day, 10 * day}, boughtIn90 + "," + notBoughtIn30, false},
		{"bought in 90 but not in 30 days: 100 days ago", "İzmir", nil, ago{100 * day}, boughtIn90 + "," + notBoughtIn30, false},
	}

	pool := postgrestest.New(t)
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			mustExec(t, pool, `TRUNCATE users, cart_events, orders, messages`)
			if err := insertUser(t, pool, pgx.NamedArgs{"city": c.city}); err != nil {
				t.Fatal(err)
			}
			for _, before := range c.carts {
				mustExec(t, pool, `INSERT INTO cart_events (user_id, occurred_at) SELECT id, $1 FROM users`,
					calculatedAt.Add(-before))
			}
			for _, before := range c.orders {
				mustExec(t, pool, `INSERT INTO orders (user_id, amount_kurus, occurred_at) SELECT id, 10000, $1 FROM users`,
					calculatedAt.Add(-before))
			}
			// Another user's activity must not count. Without any consent this user is never selected.
			mustExec(t, pool, `
				WITH other AS (
					INSERT INTO users (phone, email, city, signed_up_at, sms_consent, email_consent)
					VALUES ('+905550000009', 'other@example.com', 'İstanbul', $1, false, false) RETURNING id
				), cart AS (
					INSERT INTO cart_events (user_id, occurred_at) SELECT id, $1 FROM other
				)
				INSERT INTO orders (user_id, amount_kurus, occurred_at) SELECT id, 10000, $1 FROM other`,
				calculatedAt.Add(-day))

			got := audience(t, pool, `{"audience": "filtered", "criteria": [`+c.criteria+`], "channels": null, "unsupported": []}`)
			if selected := got.Total == 1; selected != c.wantSelected {
				t.Errorf("selected: got %v, want %v", selected, c.wantSelected)
			}
		})
	}
}

// KIT-9.
func TestAudienceCounts(t *testing.T) {
	pool := postgrestest.New(t)
	mustExec(t, pool, `
		INSERT INTO users (phone, email, city, signed_up_at, sms_consent, email_consent)
		SELECT '+90555000000' || n, n || '@example.com', city, now(), sms, email
		FROM (VALUES
			(0, 'İzmir', true, true),
			(1, 'İzmir', true, false), (2, 'İzmir', true, false),
			(3, 'İzmir', false, true), (4, 'İzmir', false, true), (5, 'İzmir', false, true),
			(6, 'İzmir', false, false),
			(7, 'Ankara', true, true)
		) AS u (n, city, sms, email)`)

	cases := []struct {
		name, channels string
		want           app.Audience
	}{
		{"both channels", `null`, app.Audience{Total: 6, SMS: 3, Email: 4}},
		{"only SMS", `["sms"]`, app.Audience{Total: 3, SMS: 3, Email: 0}},
		{"only e-mail", `["email"]`, app.Audience{Total: 4, SMS: 0, Email: 4}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := audience(t, pool, `{
				"audience": "filtered",
				"criteria": [{"type": "city", "op": "in", "values": ["İzmir"]}],
				"channels": `+c.channels+`,
				"unsupported": []
			}`)
			if got != c.want {
				t.Errorf("got %+v, want %+v", got, c.want)
			}
		})
	}
}

// LLM-3: the request is untrusted text.
func TestHostileRequestIsStoredUnchanged(t *testing.T) {
	const request = `'); DROP TABLE users; -- $1 "x" \ <script>alert(1)</script> {{first_name}} ığüşöç 🎉`
	store := postgres.NewStore(postgrestest.New(t))
	created, err := store.CreateCampaign(t.Context(), request, "test")
	if err != nil {
		t.Fatal(err)
	}
	read, err := store.Campaign(t.Context(), created.ID)
	if err != nil {
		t.Fatal(err)
	}
	if read.Request != request {
		t.Errorf("got %q, want %q", read.Request, request)
	}
}

// audience saves the preview of a rule and reads its counts back.
func audience(t *testing.T, pool *pgxpool.Pool, ruleJSON string) app.Audience {
	t.Helper()
	rule, err := domain.ParseRule([]byte(ruleJSON))
	if err != nil {
		t.Fatal(err)
	}
	var store app.Store = postgres.NewStore(pool)
	campaign, err := store.CreateCampaign(t.Context(), "request", "test")
	if err != nil {
		t.Fatal(err)
	}
	if err := store.SavePreview(t.Context(), campaign.ID, rule, calculatedAt); err != nil {
		t.Fatal(err)
	}
	campaign, err = store.Campaign(t.Context(), campaign.ID)
	if err != nil {
		t.Fatal(err)
	}
	if campaign.Preview == nil {
		t.Fatal("no preview was stored")
	}
	return campaign.Preview.Audience
}

func mustExec(t *testing.T, pool *pgxpool.Pool, sql string, args ...any) {
	t.Helper()
	if _, err := pool.Exec(t.Context(), sql, args...); err != nil {
		t.Fatal(err)
	}
}
