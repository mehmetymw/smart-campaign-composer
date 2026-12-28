// Command api serves the HTTP API.
package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/prometheus/client_golang/prometheus"

	"smart-campaign-composer/internal/app"
	"smart-campaign-composer/internal/httpapi"
	"smart-campaign-composer/internal/llm"
	"smart-campaign-composer/internal/postgres"
)

const (
	listenAddr      = ":8081"
	shutdownTimeout = 5 * time.Second
)

func main() {
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stdout, nil)))
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx); err != nil {
		slog.Error("api failed", "error", err)
		os.Exit(1)
	}
}

func run(ctx context.Context) error {
	pool, err := pgxpool.New(ctx, os.Getenv("DATABASE_URL"))
	if err != nil {
		return err
	}
	defer pool.Close()

	registry := prometheus.NewRegistry()
	model := llm.New(os.Getenv("ANTHROPIC_API_KEY"), os.Getenv("LLM_MODEL"), registry)
	campaigns := app.NewCampaigns(postgres.NewStore(pool), model, time.Now)
	server := &http.Server{
		Addr:              listenAddr,
		Handler:           httpapi.NewHandler(campaigns, pool.Ping, registry),
		ReadHeaderTimeout: 5 * time.Second,
	}
	// The preparations have to end first, because browsers stay connected to follow them.
	server.RegisterOnShutdown(campaigns.Stop)
	go campaigns.RecoverPreparations(ctx)

	failed := make(chan error, 1)
	go func() { failed <- server.ListenAndServe() }()
	slog.Info("api listening", "addr", listenAddr, "llm", model.Name())

	select {
	case err := <-failed:
		return err
	case <-ctx.Done():
	}
	shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()
	if err := server.Shutdown(shutdownCtx); err != nil && !errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	campaigns.Wait()
	return nil
}
