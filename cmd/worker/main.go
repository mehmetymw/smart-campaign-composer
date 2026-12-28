// Command worker takes messages from the queue and sends them.
package main

import (
	"context"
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
	"smart-campaign-composer/internal/openfiles"
	"smart-campaign-composer/internal/postgres"
	"smart-campaign-composer/internal/provider"
)

const (
	monitoringAddr = ":9100"
	// openFiles is more than the connections for the messages of both channels.
	openFiles = 512
)

func main() {
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stdout, nil)))
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx); err != nil {
		slog.Error("worker failed", "error", err)
		os.Exit(1)
	}
}

func run(ctx context.Context) error {
	openfiles.Reserve(openFiles)
	pool, err := pgxpool.New(ctx, os.Getenv("DATABASE_URL"))
	if err != nil {
		return err
	}
	defer pool.Close()

	registry := prometheus.NewRegistry()
	monitoring := &http.Server{
		Addr: monitoringAddr, Handler: httpapi.NewMonitoringHandler(pool.Ping, registry), ReadHeaderTimeout: 5 * time.Second,
	}
	go func() { slog.Error("monitoring server ended", "error", monitoring.ListenAndServe()) }()

	store := postgres.NewStore(pool)
	sender := app.NewSender(store, provider.NewClient(os.Getenv("PROVIDER_URL"), registry))
	slog.Info("worker started")
	store.Consume(ctx, func(ctx context.Context, m app.QueuedMessage) {
		if err := sender.Send(ctx, m); err != nil {
			slog.Error("send message", "message", m.ID, "error", err)
		}
	})
	slog.Info("worker stopped")
	return nil
}
