package postgres_test

import (
	"reflect"
	"slices"
	"strings"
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
		notIstanbul      = `{"type": "city", "op": "not_in", "values": ["İstanbul"]}`
		notIzmirAnkara   = `{"type": "city", "op": "not_in", "values": ["İzmir", "Ankara"]}`
		cartIn2Weeks     = `{"type": "cart_add", "op": "did", "last": {"value": 2, "unit": "week"}}`
		cartIn3Months    = `{"type": "cart_add", "op": "did", "last": {"value": 3, "unit": "month"}}`
		cartIn2Years     = `{"type": "cart_add", "op": "did", "last": {"value": 2, "unit": "year"}}`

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
		{"excluded city", "İstanbul", nil, nil, notIstanbul, false},
		{"another city is excluded", "İzmir", nil, nil, notIstanbul, true},
		{"unknown city may be the excluded one (KIT-11)", nil, nil, nil, notIstanbul, false},
		{"second of the excluded cities", "Ankara", nil, nil, notIzmirAnkara, false},
		{"two exclusions: in the first", "İstanbul", nil, nil, notIstanbul + "," + notIzmirAnkara, false},
		{"two exclusions: in neither", "Bursa", nil, nil, notIstanbul + "," + notIzmirAnkara, true},
		{"targeted and not excluded", "Ankara", nil, nil, inIstanbulAnkara + "," + notIstanbul, true},
		{"targeted and excluded", "İstanbul", nil, nil, inIstanbulAnkara + "," + notIstanbul, false},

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

		{"a week is 7 days: inside", "İzmir", ago{14 * day}, nil, cartIn2Weeks, true},
		{"a week is 7 days: outside", "İzmir", ago{14*day + time.Second}, nil, cartIn2Weeks, false},
		{"a month is 30 days: inside", "İzmir", ago{90 * day}, nil, cartIn3Months, true},
		{"a month is 30 days: outside", "İzmir", ago{90*day + time.Second}, nil, cartIn3Months, false},
		{"a year is 365 days: inside", "İzmir", ago{730 * day}, nil, cartIn2Years, true},
		{"a year is 365 days: outside", "İzmir", ago{730*day + time.Second}, nil, cartIn2Years, false},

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
			who := person{city: c.city, carts: c.carts}
			for _, before := range c.orders {
				who.orders = append(who.orders, order{before, 10000})
			}
			if got := selected(t, pool, who, c.criteria); got != c.wantSelected {
				t.Errorf("selected: got %v, want %v", got, c.wantSelected)
			}
		})
	}
}

func TestSignup(t *testing.T) {
	const (
		joined    = `{"type": "signup", "op": "did", "last": {"value": 2, "unit": "week"}}`
		notJoined = `{"type": "signup", "op": "did_not", "last": {"value": 2, "unit": "week"}}`
	)
	pool := postgrestest.New(t)
	for _, c := range []struct {
		name     string
		signedUp time.Duration
		recent   bool
	}{
		{"just now", 0, true},
		{"exactly 14 days ago counts", 14 * day, true},
		{"just outside 14 days", 14*day + time.Second, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			who := person{signedUp: c.signedUp}
			if got := selected(t, pool, who, joined); got != c.recent {
				t.Errorf("signed up in 2 weeks: got %v, want %v", got, c.recent)
			}
			if got := selected(t, pool, who, notJoined); got == c.recent {
				t.Errorf("did not sign up in 2 weeks: got %v, want %v", got, !c.recent)
			}
		})
	}
}

// Each case lists the comparisons with the amount that select the user.
func TestTotalSpend(t *testing.T) {
	const (
		last30 = `, "last": {"value": 30, "unit": "day"}`

		more, equal, less = "gt gte", "gte lte", "lt lte"
	)
	cases := []struct {
		name   string
		orders []order
		amount string // in TL
		period string
		want   string
	}{
		{"one kuruş more", []order{{day, 100001}}, `1000`, ``, more},
		{"exactly the amount", []order{{day, 100000}}, `1000`, ``, equal},
		{"one kuruş less", []order{{day, 99999}}, `1000`, ``, less},
		{"one kuruş more than an amount with kuruş", []order{{day, 125051}}, `1250.5`, ``, more},
		{"exactly an amount with kuruş", []order{{day, 125050}}, `1250.5`, ``, equal},
		{"one kuruş less than an amount with kuruş", []order{{day, 125049}}, `1250.5`, ``, less},
		{"orders are added up", []order{{day, 40010}, {day, 40010}, {900 * day, 19980}}, `1000`, ``, equal},

		{"order exactly 30 days ago counts", []order{{day, 90000}, {30 * day, 10000}}, `1000`, last30, equal},
		{"order just outside 30 days", []order{{day, 90000}, {30*day + time.Second, 90000}}, `1000`, last30, less},
		{"only old orders", []order{{60 * day, 500000}}, `1000`, last30, less},

		{"no order is 0 TL, not unknown (KIT-11)", nil, `0.01`, ``, less},
		{"no order in the period", nil, `1000`, last30, less},
	}
	pool := postgrestest.New(t)
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var got []string
			for _, op := range []string{"gt", "gte", "lt", "lte"} {
				if selected(t, pool, person{orders: c.orders}, spend(op, c.amount, c.period)) {
					got = append(got, op)
				}
			}
			if got := strings.Join(got, " "); got != c.want {
				t.Errorf("selected by %q, want %q", got, c.want)
			}
		})
	}

	t.Run("compared with 0", func(t *testing.T) {
		buyer, other := person{orders: []order{{day, 1}}}, person{}
		if !selected(t, pool, buyer, spend("gt", `0`, ``)) || selected(t, pool, other, spend("gt", `0`, ``)) {
			t.Error("more than 0 must select exactly those who bought something")
		}
		if selected(t, pool, buyer, spend("lte", `0`, ``)) || !selected(t, pool, other, spend("lte", `0`, ``)) {
			t.Error("at most 0 must select exactly those who bought nothing")
		}
	})
	t.Run("two spends with their own periods (KIT-3)", func(t *testing.T) {
		criteria := spend("gte", `1000`, ``) + "," + spend("lt", `500`, last30)
		if !selected(t, pool, person{orders: []order{{day, 10000}, {60 * day, 100000}}}, criteria) {
			t.Error("spent a lot, but little of it recently: not selected")
		}
		if selected(t, pool, person{orders: []order{{day, 100000}}}, criteria) {
			t.Error("spent a lot recently: selected")
		}
	})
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
			(7, 'Ankara', true, true),
			(8, NULL, false, true)
		) AS u (n, city, sms, email)`)

	const (
		izmir    = `"audience": "filtered", "criteria": [{"type": "city", "op": "in", "values": ["İzmir"]}]`
		everyone = `"audience": "all", "criteria": []`
	)
	cases := []struct {
		name, who, channels string
		want                app.Audience
	}{
		{"both channels", izmir, `null`, app.Audience{Total: 6, SMS: 3, Email: 4}},
		{"only SMS", izmir, `["sms"]`, app.Audience{Total: 3, SMS: 3, Email: 0}},
		{"only e-mail", izmir, `["email"]`, app.Audience{Total: 4, SMS: 0, Email: 4}},
		{"everyone, even without a city (KIT-7)", everyone, `null`, app.Audience{Total: 8, SMS: 4, Email: 6}},
		{"everyone, only SMS", everyone, `["sms"]`, app.Audience{Total: 4, SMS: 4, Email: 0}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := audience(t, pool, `{`+c.who+`, "channels": `+c.channels+`, "unsupported": []}`)
			if got != c.want {
				t.Errorf("got %+v, want %+v", got, c.want)
			}
		})
	}
}

// Section 15: the eval compares rules, so consent must not hide a difference between them.
func TestSelectedUsers(t *testing.T) {
	pool := postgrestest.New(t)
	store := postgres.NewStore(pool)
	mustExec(t, pool, `
		INSERT INTO users (id, phone, email, city, signed_up_at, sms_consent, email_consent)
		OVERRIDING SYSTEM VALUE
		SELECT id, '+90555000000' || id, id || '@example.com', city, $1::timestamptz - age, sms, email
		FROM (VALUES
			(4, 'İzmir', interval '14 days', false, false),
			(2, 'İzmir', interval '14 days', true, false),
			(3, 'İzmir', interval '14 days 1 second', true, true),
			(1, 'Ankara', interval '1 day', true, true)
		) AS u (id, city, age, sms, email)`, calculatedAt)
	const (
		izmir  = `{"type": "city", "op": "in", "values": ["İzmir"]}`
		recent = `{"type": "signup", "op": "did", "last": {"value": 2, "unit": "week"}}`
	)
	for _, c := range []struct {
		name, rule string
		want       []int64
		fails      bool
	}{
		{"criteria", `"audience": "filtered", "criteria": [` + izmir + `, ` + recent + `], "channels": ["sms"], "unsupported": []`, []int64{2, 4}, false},
		{"everyone", `"audience": "all", "criteria": [], "channels": null, "unsupported": []`, []int64{1, 2, 3, 4}, false},
		{"unsupported part", `"audience": "filtered", "criteria": [` + izmir + `], "channels": null, "unsupported": [{"text": "x", "reason": "vague"}]`, nil, true},
		{"everyone with an unsupported part", `"audience": "all", "criteria": [], "channels": null, "unsupported": [{"text": "x", "reason": "schedule"}]`, nil, true},
		{"no audience", `"audience": "unspecified", "criteria": [], "channels": null, "unsupported": []`, nil, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			got, err := store.SelectedUsers(t.Context(), parse(t, "{"+c.rule+"}"), calculatedAt)
			if (err != nil) != c.fails || !slices.Equal(got, c.want) {
				t.Errorf("got users %v and error %v, want %v and an error: %v", got, err, c.want, c.fails)
			}
		})
	}
}

// Approval selects the audience with the rule that was stored for the preview.
func TestStoredRuleSelectsTheSamePeople(t *testing.T) {
	pool := postgrestest.New(t)
	store := postgres.NewStore(pool)
	insertUsers(t, pool, 2)
	mustExec(t, pool, `UPDATE users SET signed_up_at = $1`, calculatedAt.Add(-day))
	mustExec(t, pool, `
		INSERT INTO orders (user_id, amount_kurus, occurred_at)
		SELECT id, CASE email WHEN '1@example.com' THEN 125050 ELSE 125049 END, $1 FROM users`,
		calculatedAt.Add(-day))
	rule := parse(t, `{
		"audience": "filtered",
		"criteria": [
			{"type": "city", "op": "not_in", "values": ["İstanbul"]},
			{"type": "signup", "op": "did", "last": {"value": 1, "unit": "week"}},
			{"type": "purchase", "op": "did"},
			{"type": "total_spend", "op": "gte", "amount": 1250.5, "last": {"value": 1, "unit": "year"}}
		],
		"channels": ["sms"],
		"unsupported": []
	}`)

	campaign, err := store.CreateCampaign(t.Context(), "request", "test", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.SavePreview(t.Context(), preparation(campaign), rule, calculatedAt); err != nil {
		t.Fatal(err)
	}
	content := domain.Content{Salutation: "x", Messages: []domain.Message{{Channel: domain.SMS, Body: "x"}}}
	if err := store.SaveContent(t.Context(), preparation(campaign), content); err != nil {
		t.Fatal(err)
	}
	if campaign, err = store.Campaign(t.Context(), campaign.ID); err != nil {
		t.Fatal(err)
	}
	if got := campaign.Preview.Rule; !reflect.DeepEqual(got, rule) {
		t.Errorf("stored rule: got %+v, want %+v", got, rule)
	}
	if _, err := store.Approve(t.Context(), campaign.ID, campaign.Version, calculatedAt, noCheck); err != nil {
		t.Fatal(err)
	}
	if got := count(t, pool, `SELECT count(*) FROM messages WHERE address = '+905550000001'`); got != 1 {
		t.Errorf("got %d messages for the user who spent exactly the amount, want 1", got)
	}
	if got := count(t, pool, `SELECT count(*) FROM messages`); got != 1 {
		t.Errorf("got %d messages, want 1", got)
	}
}

// LLM-3: the request is untrusted text.
func TestHostileRequestIsStoredUnchanged(t *testing.T) {
	const request = `'); DROP TABLE users; -- $1 "x" \ <script>alert(1)</script> {{first_name}} ığüşöç 🎉`
	store := postgres.NewStore(postgrestest.New(t))
	created, err := store.CreateCampaign(t.Context(), request, "test", time.Hour)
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

// person is a user with every consent. Times are counted back from the calculation.
type person struct {
	city     any // nil is unknown
	signedUp time.Duration
	carts    []time.Duration
	orders   []order
}

type order struct {
	ago   time.Duration
	kurus int
}

func spend(op, amount, period string) string {
	return `{"type": "total_spend", "op": "` + op + `", "amount": ` + amount + period + `}`
}

// selected reports whether the criteria select the person, who replaces all earlier users.
func selected(t *testing.T, pool *pgxpool.Pool, who person, criteria string) bool {
	t.Helper()
	mustExec(t, pool, `TRUNCATE users, cart_events, orders, messages`)
	err := insertUser(t, pool, pgx.NamedArgs{"city": who.city, "signed_up_at": calculatedAt.Add(-who.signedUp)})
	if err != nil {
		t.Fatal(err)
	}
	for _, before := range who.carts {
		mustExec(t, pool, `INSERT INTO cart_events (user_id, occurred_at) SELECT id, $1 FROM users`,
			calculatedAt.Add(-before))
	}
	for _, o := range who.orders {
		mustExec(t, pool, `INSERT INTO orders (user_id, amount_kurus, occurred_at) SELECT id, $1, $2 FROM users`,
			o.kurus, calculatedAt.Add(-o.ago))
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
	return audience(t, pool, `{"audience": "filtered", "criteria": [`+criteria+`], "channels": null, "unsupported": []}`).Total == 1
}

func parse(t *testing.T, ruleJSON string) domain.Rule {
	t.Helper()
	rule, err := domain.ParseRule([]byte(ruleJSON))
	if err != nil {
		t.Fatal(err)
	}
	return rule
}

// audience saves the preview of a rule and reads its counts back.
func audience(t *testing.T, pool *pgxpool.Pool, ruleJSON string) app.Audience {
	t.Helper()
	rule := parse(t, ruleJSON)
	var store app.Store = postgres.NewStore(pool)
	campaign, err := store.CreateCampaign(t.Context(), "request", "test", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.SavePreview(t.Context(), preparation(campaign), rule, calculatedAt); err != nil {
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
