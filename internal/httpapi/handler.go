// Package httpapi serves the HTTP API.
package httpapi

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"

	"smart-campaign-composer/internal/app"
)

// NewHandler returns the API routes. ping checks that the database answers.
func NewHandler(campaigns *app.Campaigns, ping func(context.Context) error) http.Handler {
	mux := http.NewServeMux()
	mux.Handle("/health/", NewHealthHandler(ping))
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
