// Package httpapi serves the HTTP API.
package httpapi

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"

	"github.com/prometheus/client_golang/prometheus"

	"smart-campaign-composer/internal/app"
)

// NewHandler returns the API routes. ping checks that the database answers. The metrics are those
// in the registry and the state of the queue.
func NewHandler(campaigns *app.Campaigns, ping func(context.Context) error, registry *prometheus.Registry) http.Handler {
	registry.MustRegister(queueCollector{campaigns})
	mux := http.NewServeMux()
	monitoring := NewMonitoringHandler(ping, registry)
	mux.Handle("/health/", monitoring)
	mux.Handle("/metrics", monitoring)
	mux.HandleFunc("GET /api/config", getConfig(campaigns))
	mux.HandleFunc("POST /api/campaigns", createCampaign(campaigns))
	mux.HandleFunc("GET /api/campaigns", listCampaigns(campaigns))
	mux.HandleFunc("GET /api/campaigns/{id}", getCampaign(campaigns))
	mux.HandleFunc("PATCH /api/campaigns/{id}", editCampaign(campaigns))
	mux.HandleFunc("POST /api/campaigns/{id}/prepare", prepareCampaign(campaigns))
	mux.HandleFunc("GET /api/campaigns/{id}/stream", streamContent(campaigns))
	mux.HandleFunc("POST /api/campaigns/{id}/approve", approveCampaign(campaigns))
	mux.HandleFunc("GET /api/campaigns/{id}/stats", getStats(campaigns))
	mux.HandleFunc("DELETE /api/users/{id}/consents/{channel}", withdrawConsent(campaigns))
	return mux
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(body); err != nil {
		slog.Warn("write response", "error", err)
	}
}
