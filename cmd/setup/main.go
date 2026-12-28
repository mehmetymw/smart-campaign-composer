// Command setup migrates the database, seeds it if it is empty, and exits.
package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"time"

	"smart-campaign-composer/internal/postgres"
)

func main() {
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stdout, nil)))
	if err := run(context.Background()); err != nil {
		slog.Error("setup failed", "error", err)
		os.Exit(1)
	}
}

func run(ctx context.Context) error {
	pool, err := postgres.Open(ctx, os.Getenv("DATABASE_URL"))
	if err != nil {
		return err
	}
	defer pool.Close()

	if err := postgres.Migrate(ctx, pool); err != nil {
		return fmt.Errorf("migrate: %w", err)
	}
	seeded, err := postgres.Seed(ctx, pool, time.Now())
	if err != nil {
		return fmt.Errorf("seed: %w", err)
	}
	slog.Info("setup finished", "seeded", seeded)
	return nil
}
