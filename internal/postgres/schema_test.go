package postgres_test

import (
	"errors"
	"maps"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"smart-campaign-composer/internal/postgres"
	"smart-campaign-composer/internal/postgres/postgrestest"
)

// GON-3 and architecture section 4.
func TestUsersTableRejectsInvalidData(t *testing.T) {
	pool := postgrestest.New(t)
	if err := insertUser(t, pool, pgx.NamedArgs{"phone": "+905550000001", "email": "first@example.com"}); err != nil {
		t.Fatal(err)
	}

	const notNull, unique, check = "23502", "23505", "23514" // SQLSTATE codes
	cases := []struct {
		name   string
		change pgx.NamedArgs
		want   string
	}{
		{"phone already used", pgx.NamedArgs{"phone": "+905550000001"}, unique},
		{"e-mail already used", pgx.NamedArgs{"email": "first@example.com"}, unique},
		{"phone without +90", pgx.NamedArgs{"phone": "05550000002"}, check},
		{"phone with another country code", pgx.NamedArgs{"phone": "+495550000002"}, check},
		{"phone too short", pgx.NamedArgs{"phone": "+90555000000"}, check},
		{"phone with spaces", pgx.NamedArgs{"phone": "+90 555 000 00 02"}, check},
		{"e-mail with upper case", pgx.NamedArgs{"email": "Second@example.com"}, check},
		{"no phone", pgx.NamedArgs{"phone": nil}, notNull},
		{"no e-mail", pgx.NamedArgs{"email": nil}, notNull},
		{"no sign-up date", pgx.NamedArgs{"signed_up_at": nil}, notNull},
		{"no SMS consent value", pgx.NamedArgs{"sms_consent": nil}, notNull},
		{"no e-mail consent value", pgx.NamedArgs{"email_consent": nil}, notNull},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			err := insertUser(t, pool, c.change)
			var pgErr *pgconn.PgError
			if !errors.As(err, &pgErr) || pgErr.Code != c.want {
				t.Errorf("got error %v, want SQLSTATE %s", err, c.want)
			}
		})
	}
}

func TestNameAndCityMayBeUnknown(t *testing.T) {
	pool := postgrestest.New(t)
	if err := insertUser(t, pool, pgx.NamedArgs{"first_name": nil, "city": nil}); err != nil {
		t.Error(err)
	}
}

func TestMigrateAgainKeepsData(t *testing.T) {
	pool := postgrestest.New(t) // already migrated once
	if err := insertUser(t, pool, nil); err != nil {
		t.Fatal(err)
	}
	if err := postgres.Migrate(t.Context(), pool); err != nil {
		t.Fatalf("second Migrate: %v", err)
	}
	if got := count(t, pool, `SELECT count(*) FROM users`); got != 1 {
		t.Errorf("got %d users, want 1", got)
	}
}

// insertUser inserts a valid user with the given columns changed.
func insertUser(t *testing.T, pool *pgxpool.Pool, change pgx.NamedArgs) error {
	t.Helper()
	user := pgx.NamedArgs{
		"first_name": "Ayşe", "phone": "+905550000002", "email": "second@example.com", "city": "İzmir",
		"signed_up_at": time.Now(), "sms_consent": true, "email_consent": true,
	}
	maps.Copy(user, change)
	_, err := pool.Exec(t.Context(), `
		INSERT INTO users (first_name, phone, email, city, signed_up_at, sms_consent, email_consent)
		VALUES (@first_name, @phone, @email, @city, @signed_up_at, @sms_consent, @email_consent)`, user)
	return err
}
