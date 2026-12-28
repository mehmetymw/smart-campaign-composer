package httpapi_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"testing/synctest"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/prometheus/client_golang/prometheus"

	"smart-campaign-composer/internal/httpapi"
)

// TKP-5: live is about the process, ready is about the database.
func TestHealth(t *testing.T) {
	up := func(context.Context) error { return nil }
	down := func(context.Context) error { return errors.New("connection refused") }
	answersAfter := func(delay time.Duration) func(context.Context) error {
		return func(ctx context.Context) error {
			select {
			case <-time.After(delay):
				return nil
			case <-ctx.Done():
				return ctx.Err()
			}
		}
	}

	cases := []struct {
		name  string
		ping  func(context.Context) error
		ready int
	}{
		{"database up", up, http.StatusOK},
		{"database down", down, http.StatusServiceUnavailable},
		{"database slow but within 1 second", answersAfter(900 * time.Millisecond), http.StatusOK},
		{"database hanging", answersAfter(time.Hour), http.StatusServiceUnavailable},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			// synctest uses a fake clock: the durations are exact and nothing really waits.
			synctest.Test(t, func(t *testing.T) {
				handler := httpapi.NewHandler(nil, c.ping, prometheus.NewRegistry())
				if got := get(handler, "/health/live"); got != http.StatusOK {
					t.Errorf("live: got %d, want 200", got)
				}
				start := time.Now()
				if got := get(handler, "/health/ready"); got != c.ready {
					t.Errorf("ready: got %d, want %d", got, c.ready)
				}
				if took := time.Since(start); took > time.Second {
					t.Errorf("ready took %v, want at most 1s", took)
				}
			})
		})
	}
}

func TestNotReadyWhenNothingListensOnDatabasePort(t *testing.T) {
	pool, err := pgxpool.New(t.Context(), "postgres://campaign:campaign@127.0.0.1:1/campaign")
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()

	if got := get(httpapi.NewHandler(nil, pool.Ping, prometheus.NewRegistry()), "/health/ready"); got != http.StatusServiceUnavailable {
		t.Errorf("got %d, want 503", got)
	}
}

func get(handler http.Handler, path string) int {
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, path, nil))
	return response.Code
}
