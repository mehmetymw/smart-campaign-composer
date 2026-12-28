package postgres

import (
	"context"

	"github.com/jackc/pgx/v5/pgxpool"
)

// MaxConns is the most connections a process opens. The default of pgxpool grows with the number of
// CPUs, and a few processes on a large machine would use up the 100 connections of PostgreSQL.
const MaxConns = 10

// Open connects to the database with at most MaxConns connections.
func Open(ctx context.Context, url string) (*pgxpool.Pool, error) {
	config, err := pgxpool.ParseConfig(url)
	if err != nil {
		return nil, err
	}
	config.MaxConns = MaxConns
	return pgxpool.NewWithConfig(ctx, config)
}
