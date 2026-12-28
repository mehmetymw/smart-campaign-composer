// Command eval measures the real LLM with the cases of the eval package and writes a report. Every
// run costs money.
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/prometheus/client_golang/prometheus"

	"smart-campaign-composer/internal/eval"
	"smart-campaign-composer/internal/llm"
	"smart-campaign-composer/internal/postgres"
)

const (
	times      = 3
	parallel   = 5
	reportFile = "eval-report/report.md"
)

func main() {
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stderr, nil)))
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx); err != nil {
		fmt.Fprintln(os.Stderr, "eval:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context) error {
	key := strings.TrimSpace(os.Getenv("ANTHROPIC_API_KEY"))
	if key == "" {
		return errors.New("ANTHROPIC_API_KEY is not set, and measuring the mock would say nothing about the real LLM")
	}
	pool, err := newDatabase(ctx, os.Getenv("DATABASE_URL"))
	if err != nil {
		return err
	}
	defer pool.Close()

	registry := prometheus.NewRegistry()
	model := llm.NewAnthropic(key, os.Getenv("LLM_MODEL"), registry)
	store := postgres.NewStore(pool)
	runner := eval.Runner{Store: store, LLM: model, SelectedUsers: store.SelectedUsers, Languages: model.Languages}
	results := runner.Run(ctx, eval.Cases(), times, parallel)

	tokens, err := tokenTable(registry)
	if err != nil {
		return err
	}
	report := eval.Report(eval.Setup{Model: model.Name(), Effort: string(llm.Effort), Tokens: tokens}, results)
	// The answers have been paid for, so they are also shown if the file cannot be written.
	fmt.Println(report)
	if err := os.WriteFile(reportFile, []byte(report), 0o644); err != nil {
		return err
	}
	if !eval.Passed(results) {
		return errors.New("the results are below the limits, see " + reportFile)
	}
	return nil
}

// newDatabase starts from nothing each time, because the dates of the seed data are relative to now.
func newDatabase(ctx context.Context, url string) (*pgxpool.Pool, error) {
	config, err := pgxpool.ParseConfig(url)
	if err != nil {
		return nil, err
	}
	server, err := pgx.ConnectConfig(ctx, config.ConnConfig)
	if err != nil {
		return nil, err
	}
	defer server.Close(ctx)
	for _, sql := range []string{"DROP DATABASE IF EXISTS eval WITH (FORCE)", "CREATE DATABASE eval"} {
		if _, err := server.Exec(ctx, sql); err != nil {
			return nil, err
		}
	}
	config.ConnConfig.Database = "eval"
	config.MaxConns = postgres.MaxConns
	pool, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		return nil, err
	}
	if err := postgres.Migrate(ctx, pool); err != nil {
		return nil, err
	}
	_, err = postgres.Seed(ctx, pool, time.Now())
	return pool, err
}

// tokenTable reads the metrics that the LLM client keeps anyway.
func tokenTable(registry *prometheus.Registry) (string, error) {
	families, err := registry.Gather()
	if err != nil {
		return "", err
	}
	var b strings.Builder
	b.WriteString("| Çağrı | Tür | Token |\n|---|---|---|\n")
	for _, family := range families {
		if family.GetName() != "campaign_llm_tokens_total" {
			continue
		}
		for _, metric := range family.GetMetric() {
			labels := map[string]string{}
			for _, label := range metric.GetLabel() {
				labels[label.GetName()] = label.GetValue()
			}
			fmt.Fprintf(&b, "| %s | %s | %.0f |\n", labels["call"], labels["type"], metric.GetCounter().GetValue())
		}
	}
	return b.String(), nil
}
