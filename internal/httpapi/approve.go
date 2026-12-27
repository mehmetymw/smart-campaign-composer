package httpapi

import (
	"encoding/json"
	"errors"
	"net/http"
	"slices"

	"smart-campaign-composer/internal/app"
	"smart-campaign-composer/internal/domain"
)

func approveCampaign(campaigns *app.Campaigns) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Version int `json:"version"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBodyBytes)).Decode(&body); err != nil {
			writeError(w, http.StatusBadRequest, "İstek okunamadı.")
			return
		}
		campaign, err := campaigns.Approve(r.Context(), r.PathValue("id"), body.Version)
		var blocked *app.BlockedError
		switch {
		case errors.Is(err, app.ErrNotFound):
			writeError(w, http.StatusNotFound, "Kampanya bulunamadı.")
		case errors.Is(err, app.ErrStaleVersion):
			writeError(w, http.StatusConflict, "Kampanya siz bakarken değişti. Güncel halini kontrol edip yeniden onaylayın.")
		case errors.Is(err, app.ErrNotDraft):
			writeError(w, http.StatusConflict, "Yalnızca taslak kampanyalar onaylanabilir.")
		case errors.Is(err, app.ErrAudienceChanged):
			writeError(w, http.StatusConflict, "Kişi sayıları değişti, kampanya başlamadı. Yeni sayıları kontrol edip yeniden onaylayın.")
		case errors.As(err, &blocked):
			writeError(w, http.StatusConflict, blockerMessages[blocked.Blockers[0]])
		case err != nil:
			writeInternalError(w, "approve campaign", err)
		default:
			writeJSON(w, http.StatusOK, toResponse(campaign))
		}
	}
}

type statsResponse struct {
	// Finished is true when every message has its final status.
	Finished bool                   `json:"finished"`
	Channels []channelStatsResponse `json:"channels"`
}

type channelStatsResponse struct {
	Channel   string `json:"channel"`
	Pending   int    `json:"pending"`
	Sending   int    `json:"sending"`
	Sent      int    `json:"sent"`
	Failed    int    `json:"failed"`
	Skipped   int    `json:"skipped"`
	Uncertain int    `json:"uncertain"`
}

func getStats(campaigns *app.Campaigns) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		stats, err := campaigns.Stats(r.Context(), r.PathValue("id"))
		if errors.Is(err, app.ErrNotFound) {
			writeError(w, http.StatusNotFound, "Kampanya bulunamadı.")
			return
		}
		if err != nil {
			writeInternalError(w, "read stats", err)
			return
		}
		response := statsResponse{Finished: stats.Finished(), Channels: []channelStatsResponse{}}
		channels := slices.DeleteFunc(domain.Channels(), func(c domain.Channel) bool { return stats[c] == nil })
		for _, channel := range channels {
			counts := stats[channel]
			response.Channels = append(response.Channels, channelStatsResponse{
				Channel: string(channel),
				Pending: counts[app.Pending], Sending: counts[app.Sending], Sent: counts[app.Sent],
				Failed: counts[app.SendFailed], Skipped: counts[app.Skipped], Uncertain: counts[app.Uncertain],
			})
		}
		writeJSON(w, http.StatusOK, response)
	}
}
