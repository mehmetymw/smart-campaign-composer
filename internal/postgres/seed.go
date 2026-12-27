package postgres

import (
	"context"
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"smart-campaign-composer/internal/domain"
)

const (
	seedUsers         = 5000
	seedIstanbul      = seedUsers / 4
	seedWithoutCity   = 20
	seedBothConsents  = seedUsers * 70 / 100
	seedSMSOnly       = seedUsers * 10 / 100
	seedEmailOnly     = seedUsers * 10 / 100
	seedRandomStream  = 20261227
	day               = 24 * time.Hour
	seedMaxSignupDays = 1095
	seedMaxCartDays   = 180
	seedMaxOrderDays  = 365
)

var seedNames = []string{
	"Ahmet", "Ali", "Arda", "Aslı", "Ayşe", "Barış", "Berk", "Burcu", "Can", "Cem", "Ceren", "Çağla",
	"Deniz", "Derya", "Ebru", "Ece", "Elif", "Emine", "Emre", "Eren", "Esra", "Fatma", "Furkan", "Gizem",
	"Gökhan", "Hakan", "Hatice", "Hüseyin", "İbrahim", "İrem", "Kaan", "Kerem", "Kübra", "Mehmet", "Melis",
	"Merve", "Murat", "Mustafa", "Nazlı", "Onur", "Ömer", "Özge", "Pınar", "Selin", "Serkan", "Sinem",
	"Şeyma", "Tolga", "Tuğçe", "Uğur", "Volkan", "Yasemin", "Yusuf", "Zeynep",
}

type seedOrder struct {
	age   time.Duration
	kurus int64
}

// seedUser holds ages instead of dates, so the same user fits any installation time.
type seedUser struct {
	firstName    *string
	phone        string
	email        string
	city         *string
	signupAge    time.Duration
	smsConsent   bool
	emailConsent bool
	cartAges     []time.Duration
	orders       []seedOrder
}

// Seed fills an empty database with demo users. It reports false and changes nothing
// if there is already a user. Dates are relative to now, everything else is always the same.
func Seed(ctx context.Context, pool *pgxpool.Pool, now time.Time) (bool, error) {
	seeded := false
	err := pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		// Blocks a second setup process until this one commits.
		if _, err := tx.Exec(ctx, "LOCK TABLE users IN EXCLUSIVE MODE"); err != nil {
			return err
		}
		var exists bool
		if err := tx.QueryRow(ctx, "SELECT EXISTS (SELECT FROM users)").Scan(&exists); err != nil {
			return err
		}
		if exists {
			return nil
		}
		seeded = true
		return insertSeed(ctx, tx, generateSeed(), now)
	})
	if err != nil {
		return false, err
	}
	return seeded, nil
}

func insertSeed(ctx context.Context, tx pgx.Tx, users []seedUser, now time.Time) error {
	var userRows, cartRows, orderRows [][]any
	for i, u := range users {
		id := int64(i + 1)
		userRows = append(userRows, []any{
			id, u.firstName, u.phone, u.email, u.city, now.Add(-u.signupAge), u.smsConsent, u.emailConsent,
		})
		for _, age := range u.cartAges {
			cartRows = append(cartRows, []any{id, now.Add(-age)})
		}
		for _, o := range u.orders {
			orderRows = append(orderRows, []any{id, o.kurus, now.Add(-o.age)})
		}
	}
	for _, t := range []struct {
		name    string
		columns []string
		rows    [][]any
	}{
		{"users", []string{"id", "first_name", "phone", "email", "city", "signed_up_at", "sms_consent", "email_consent"}, userRows},
		{"cart_events", []string{"user_id", "occurred_at"}, cartRows},
		{"orders", []string{"user_id", "amount_kurus", "occurred_at"}, orderRows},
	} {
		if _, err := tx.CopyFrom(ctx, pgx.Identifier{t.name}, t.columns, pgx.CopyFromRows(t.rows)); err != nil {
			return fmt.Errorf("copy %s: %w", t.name, err)
		}
	}
	// The ids above were written explicitly, so the sequence has to catch up.
	_, err := tx.Exec(ctx, "SELECT setval(pg_get_serial_sequence('users', 'id'), $1)", len(users))
	return err
}

func generateSeed() []seedUser {
	rng := rand.New(rand.NewPCG(seedRandomStream, 0))
	edge := edgeCases()

	// Edge cases live in İstanbul and accept both channels. They count towards the quotas,
	// the remaining quota is shuffled over the other users.
	cities := seedCities(len(edge))
	consents := seedConsents(len(edge))
	rng.Shuffle(len(cities), func(i, j int) { cities[i], cities[j] = cities[j], cities[i] })
	rng.Shuffle(len(consents), func(i, j int) { consents[i], consents[j] = consents[j], consents[i] })

	istanbul := "İstanbul"
	users := make([]seedUser, 0, seedUsers)
	for i := range seedUsers {
		u := randomUser(rng, i+1)
		if i < len(edge) {
			u.city, u.smsConsent, u.emailConsent = &istanbul, true, true
			edge[i](&u)
		} else {
			u.city = cities[i-len(edge)]
			u.smsConsent, u.emailConsent = consents[i-len(edge)][0], consents[i-len(edge)][1]
		}
		users = append(users, u)
	}
	return users
}

// edgeCases become the first users, so their ids are stable.
func edgeCases() []func(*seedUser) {
	named := func(name *string) func(*seedUser) {
		return func(u *seedUser) {
			u.firstName = name
			abandonedCart(u)
		}
	}
	text := func(s string) *string { return &s }

	cases := []func(*seedUser){
		named(nil),
		named(text("   ")),
		named(text(strings.Repeat("Abdurrahman ", 12) + "Can")),
		named(text("<b>Ayşe</b><script>alert(1)</script>")),
		named(text("{{first_name}}")),
		// Ordered 20 days ago, added to the cart 5 days ago (KIT-4).
		func(u *seedUser) {
			abandonedCart(u)
			u.orders = []seedOrder{{age: 20 * day, kurus: 45000}}
		},
	}
	// Well formed numbers that the mock provider rejects.
	for i := range 5 {
		cases = append(cases, func(u *seedUser) {
			u.phone = fmt.Sprintf("+90000%07d", i+1)
			abandonedCart(u)
		})
	}
	return cases
}

// abandonedCart puts the user in the audience of the example request.
func abandonedCart(u *seedUser) {
	u.signupAge = 400 * day
	u.cartAges = []time.Duration{5 * day}
	u.orders = nil
}

func seedCities(taken int) []*string {
	istanbul := "İstanbul"
	list := slices.Repeat([]*string{&istanbul}, seedIstanbul-taken)
	list = append(list, make([]*string, seedWithoutCity)...)
	others := slices.DeleteFunc(domain.Cities(), func(c string) bool { return c == istanbul })
	for i := 0; len(list) < seedUsers-taken; i++ {
		list = append(list, &others[i%len(others)])
	}
	return list
}

func seedConsents(taken int) [][2]bool {
	list := slices.Repeat([][2]bool{{true, true}}, seedBothConsents-taken)
	list = append(list, slices.Repeat([][2]bool{{true, false}}, seedSMSOnly)...)
	list = append(list, slices.Repeat([][2]bool{{false, true}}, seedEmailOnly)...)
	return append(list, make([][2]bool, seedUsers-taken-len(list))...)
}

func randomUser(rng *rand.Rand, number int) seedUser {
	u := seedUser{
		firstName: &seedNames[rng.IntN(len(seedNames))],
		// Made-up numbers. Nothing is ever sent to them, the provider is a mock.
		phone:     fmt.Sprintf("+90500%07d", number),
		email:     fmt.Sprintf("user%04d@example.com", number),
		signupAge: randomAge(rng, seedMaxSignupDays*day),
	}
	if rng.IntN(100) < 60 {
		for range 1 + rng.IntN(4) {
			u.cartAges = append(u.cartAges, randomAge(rng, min(u.signupAge, seedMaxCartDays*day)))
		}
	}
	if rng.IntN(100) < 50 {
		for range 1 + rng.IntN(5) {
			u.orders = append(u.orders, seedOrder{
				age:   randomAge(rng, min(u.signupAge, seedMaxOrderDays*day)),
				kurus: 5000 + rng.Int64N(500000),
			})
		}
	}
	return u
}

func randomAge(rng *rand.Rand, limit time.Duration) time.Duration {
	return time.Duration(1+rng.Int64N(int64(limit/time.Second))) * time.Second
}
