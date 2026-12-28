package httpapi

import (
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"slices"

	"smart-campaign-composer/internal/app"
	"smart-campaign-composer/internal/domain"
)

func approveCampaign(campaigns *app.Campaigns) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Version int `json:"version"`
			// AcceptedWarnings holds the ids of the warnings the marketer has accepted.
			AcceptedWarnings []string `json:"accepted_warnings"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBodyBytes)).Decode(&body); err != nil {
			writeError(w, http.StatusBadRequest, messageUnreadableRequest)
			return
		}
		campaign, err := campaigns.Approve(r.Context(), r.PathValue("id"), body.Version, body.AcceptedWarnings)
		var blocked *app.BlockedError
		switch {
		case errors.Is(err, app.ErrNotFound):
			writeError(w, http.StatusNotFound, messageCampaignNotFound)
		case errors.Is(err, app.ErrStaleVersion):
			writeError(w, http.StatusConflict, messageStaleVersion)
		case errors.Is(err, app.ErrNotDraft):
			writeError(w, http.StatusConflict, messageNotDraft)
		case errors.Is(err, app.ErrAudienceChanged):
			writeError(w, http.StatusConflict, messageAudienceChanged)
		case errors.Is(err, app.ErrWarningNotAccepted):
			writeError(w, http.StatusConflict, messageWarningNotAccepted)
		case errors.As(err, &blocked):
			writeError(w, http.StatusConflict, describeBlocker(blocked.Blockers[0]))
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
	Channel   string           `json:"channel"`
	Pending   int              `json:"pending"`
	Sending   int              `json:"sending"`
	Sent      int              `json:"sent"`
	Failed    int              `json:"failed"`
	Skipped   int              `json:"skipped"`
	Uncertain int              `json:"uncertain"`
	Reasons   []reasonResponse `json:"reasons"`
	// PausedSeconds is how long the channel still waits after a 429, or 0.
	PausedSeconds int `json:"paused_seconds"`
}

// reasonResponse says why messages have ended with this status.
type reasonResponse struct {
	Status  string `json:"status"`
	Reason  string `json:"reason"`
	Message string `json:"message"`
	Count   int    `json:"count"`
}

func getStats(campaigns *app.Campaigns) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		stats, err := campaigns.Stats(r.Context(), r.PathValue("id"))
		if errors.Is(err, app.ErrNotFound) {
			writeError(w, http.StatusNotFound, messageCampaignNotFound)
			return
		}
		if err != nil {
			writeInternalError(w, "read stats", err)
			return
		}
		response := statsResponse{Finished: stats.Finished(), Channels: []channelStatsResponse{}}
		channels := slices.DeleteFunc(domain.Channels(), func(c domain.Channel) bool { return stats[c] == nil })
		for _, channel := range channels {
			counts := stats[channel].Messages
			reasons := []reasonResponse{}
			for _, r := range stats[channel].Reasons {
				reasons = append(reasons, reasonResponse{
					Status: string(r.Status), Reason: string(r.Reason), Message: messageReasons[r.Reason], Count: r.Count,
				})
			}
			response.Channels = append(response.Channels, channelStatsResponse{
				Channel: string(channel),
				Pending: counts[app.Pending], Sending: counts[app.Sending], Sent: counts[app.Sent],
				Failed: counts[app.SendFailed], Skipped: counts[app.Skipped], Uncertain: counts[app.Uncertain],
				Reasons: reasons, PausedSeconds: int(math.Ceil(stats[channel].Pause.Seconds())),
			})
		}
		writeJSON(w, http.StatusOK, response)
	}
}
