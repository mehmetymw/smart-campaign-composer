// Package postgrestest gives each test its own PostgreSQL database.
package postgrestest

import (
	"context"
	"crypto/rand"
	"os"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"smart-campaign-composer/internal/postgres"
)

// maxConns is small, because the tests of several packages share one server and some tests open a dozen
// pools. It is also the smallest default of pgxpool.
const maxConns = 4

// New creates a migrated, empty database and drops it when the test ends.
func New(t testing.TB) *pgxpool.Pool {
	t.Helper()
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Fatal("TEST_DATABASE_URL is not set; run the tests with: docker compose -f compose.test.yaml run --rm --build test")
	}

	name := "test_" + strings.ToLower(rand.Text())
	execOnServer(t, url, "CREATE DATABASE "+name)
	t.Cleanup(func() { execOnServer(t, url, "DROP DATABASE "+name+" WITH (FORCE)") })

	config, err := pgxpool.ParseConfig(url)
	if err != nil {
		t.Fatalf("parse TEST_DATABASE_URL: %v", err)
	}
	config.ConnConfig.Database = name
	config.MaxConns = maxConns
	pool, err := pgxpool.NewWithConfig(t.Context(), config)
	if err != nil {
		t.Fatalf("open test database: %v", err)
	}
	t.Cleanup(pool.Close)

	if err := postgres.Migrate(t.Context(), pool); err != nil {
		t.Fatalf("migrate test database: %v", err)
	}
	return pool
}

func execOnServer(t testing.TB, url, sql string) {
	t.Helper()
	ctx := context.Background() // t.Context() is already cancelled during cleanup
	conn, err := pgx.Connect(ctx, url)
	if err != nil {
		t.Fatalf("connect to TEST_DATABASE_URL: %v", err)
	}
	defer conn.Close(ctx)
	if _, err := conn.Exec(ctx, sql); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
}
