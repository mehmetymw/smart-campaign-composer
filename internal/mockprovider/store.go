package mockprovider

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Store remembers what the provider has received. It must outlive a restart: a forgotten key
// would let a repeated request through as a second message.
type Store struct {
	pool *pgxpool.Pool
}

// CreateDatabase creates the database named in the URL unless it exists.
func CreateDatabase(ctx context.Context, url string) error {
	config, err := pgx.ParseConfig(url)
	if err != nil {
		return err
	}
	name := config.Database
	config.Database = "postgres"
	conn, err := pgx.ConnectConfig(ctx, config)
	if err != nil {
		return err
	}
	defer conn.Close(ctx)
	var exists bool
	if err := conn.QueryRow(ctx, "SELECT EXISTS (SELECT FROM pg_database WHERE datname = $1)", name).Scan(&exists); err != nil || exists {
		return err
	}
	_, err = conn.Exec(ctx, "CREATE DATABASE "+pgx.Identifier{name}.Sanitize())
	return err
}

// NewStore creates the tables unless they exist.
func NewStore(ctx context.Context, pool *pgxpool.Pool) (*Store, error) {
	_, err := pool.Exec(ctx, `
		-- One row per idempotency key: the messages that were accepted or rejected for good.
		CREATE TABLE IF NOT EXISTS provider_messages (
			key         text PRIMARY KEY,
			accepted    boolean NOT NULL,
			channel     text NOT NULL,
			recipient   text NOT NULL,
			subject     text NOT NULL,
			body        text NOT NULL,
			received_at timestamptz NOT NULL DEFAULT now()
		);
		-- Every request, also repeated and failed ones.
		CREATE TABLE IF NOT EXISTS provider_requests (
			id         bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
			key        text NOT NULL,
			channel    text NOT NULL,
			arrived_at timestamptz NOT NULL
		);`)
	return &Store{pool: pool}, err
}

func (s *Store) addRequest(ctx context.Context, key, channel string, arrivedAt time.Time) error {
	_, err := s.pool.Exec(ctx,
		"INSERT INTO provider_requests (key, channel, arrived_at) VALUES ($1, $2, $3)", key, channel, arrivedAt)
	return err
}

var errKeyReused = errors.New("key was used for another message")

// decide stores the message under its key and returns whether it was accepted. For a known key it
// returns the first decision. Two requests with the same key cannot both be the first.
func (s *Store) decide(ctx context.Context, key string, m message, accept bool) (accepted bool, err error) {
	if _, err := s.pool.Exec(ctx, `
		INSERT INTO provider_messages (key, accepted, channel, recipient, subject, body)
		VALUES ($1, $2, $3, $4, $5, $6) ON CONFLICT (key) DO NOTHING`,
		key, accept, m.Channel, m.To, m.Subject, m.Body); err != nil {
		return false, err
	}
	var same bool
	err = s.pool.QueryRow(ctx, `
		SELECT accepted, (channel, recipient, subject, body) = ($2, $3, $4, $5)
		FROM provider_messages WHERE key = $1`, key, m.Channel, m.To, m.Subject, m.Body).Scan(&accepted, &same)
	if err == nil && !same {
		return false, errKeyReused
	}
	return accepted, err
}
