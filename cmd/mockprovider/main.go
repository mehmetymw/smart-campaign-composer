// Command mockprovider runs the imitated SMS and e-mail provider.
package main

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"smart-campaign-composer/internal/mockprovider"
)

const listenAddr = ":9000"

func main() {
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stdout, nil)))
	if err := run(context.Background()); err != nil {
		slog.Error("mock provider failed", "error", err)
		os.Exit(1)
	}
}

func run(ctx context.Context) error {
	faults, err := readFaults()
	if err != nil {
		return err
	}
	url := os.Getenv("DATABASE_URL")
	if err := mockprovider.CreateDatabase(ctx, url); err != nil {
		return fmt.Errorf("create database: %w", err)
	}
	pool, err := pgxpool.New(ctx, url)
	if err != nil {
		return err
	}
	defer pool.Close()
	store, err := mockprovider.NewStore(ctx, pool)
	if err != nil {
		return fmt.Errorf("create tables: %w", err)
	}
	server := &http.Server{
		Addr: listenAddr, Handler: mockprovider.NewHandler(store, faults), ReadHeaderTimeout: 5 * time.Second,
	}
	slog.Info("mock provider listening", "addr", listenAddr, "faults", fmt.Sprintf("%+v", faults))
	return server.ListenAndServe()
}

// readFaults requires every setting. The defaults are in compose.yaml.
func readFaults() (faults mockprovider.Faults, err error) {
	if faults.MinDelay, err = time.ParseDuration(os.Getenv("MIN_DELAY")); err != nil {
		return faults, fmt.Errorf("MIN_DELAY: %w", err)
	}
	if faults.MaxDelay, err = time.ParseDuration(os.Getenv("MAX_DELAY")); err != nil {
		return faults, fmt.Errorf("MAX_DELAY: %w", err)
	}
	if faults.ErrorRate, err = strconv.ParseFloat(os.Getenv("ERROR_RATE"), 64); err != nil {
		return faults, fmt.Errorf("ERROR_RATE: %w", err)
	}
	if faults.DropRate, err = strconv.ParseFloat(os.Getenv("DROP_RATE"), 64); err != nil {
		return faults, fmt.Errorf("DROP_RATE: %w", err)
	}
	return faults, nil
}
