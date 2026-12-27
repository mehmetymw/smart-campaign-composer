package httpapi

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"

	"smart-campaign-composer/internal/app"
	"smart-campaign-composer/internal/domain"
)

// heartbeatInterval is shorter than the time after which nginx closes a silent connection (60 s).
const heartbeatInterval = 15 * time.Second

func prepareCampaign(campaigns *app.Campaigns) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Version int `json:"version"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBodyBytes)).Decode(&body); err != nil {
			writeError(w, http.StatusBadRequest, messageUnreadableRequest)
			return
		}
		campaign, err := campaigns.Prepare(r.Context(), r.PathValue("id"), body.Version)
		switch {
		case errors.Is(err, app.ErrNotFound):
			writeError(w, http.StatusNotFound, messageCampaignNotFound)
		case errors.Is(err, app.ErrStaleVersion):
			writeError(w, http.StatusConflict, messageStalePreparation)
		case errors.Is(err, app.ErrCannotPrepare):
			writeError(w, http.StatusConflict, messageCannotPrepare)
		case err != nil:
			writeInternalError(w, "prepare campaign", err)
		default:
			writeJSON(w, http.StatusAccepted, toResponse(campaign))
		}
	}
}

// streamContent sends the content as server-sent events while the LLM writes it. Each "content"
// event replaces the one before, so a browser that connects again misses nothing. "done" means
// that the campaign has to be read again.
func streamContent(campaigns *app.Campaigns) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		live := campaigns.Live(r.PathValue("id"))
		if live == nil {
			// It is not being prepared here. This status keeps the browser from connecting again.
			w.WriteHeader(http.StatusNoContent)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Cache-Control", "no-store")
		// Without this nginx would collect the text and deliver it all at once.
		w.Header().Set("X-Accel-Buffering", "no")

		output := http.NewResponseController(w)
		heartbeat := time.NewTicker(heartbeatInterval)
		defer heartbeat.Stop()
		for {
			content, finished, changed := live.Read()
			event, data := "content", []byte("{}")
			if finished {
				event = "done"
			} else {
				var err error
				if data, err = json.Marshal(toContentResponse(content)); err != nil {
					return
				}
			}
			if _, err := fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event, data); err != nil {
				return
			}
			if output.Flush() != nil || finished {
				return
			}
			for waiting := true; waiting; {
				select {
				case <-changed:
					waiting = false
				case <-heartbeat.C:
					if _, err := fmt.Fprint(w, ": still here\n\n"); err != nil || output.Flush() != nil {
						return
					}
				case <-r.Context().Done():
					return
				}
			}
		}
	}
}

func toContentResponse(content domain.Content) *contentResponse {
	response := &contentResponse{Salutation: content.Salutation, Messages: []messageResponse{}}
	for _, m := range content.Messages {
		response.Messages = append(response.Messages, messageResponse{
			Channel: string(m.Channel), Subject: m.Subject, Body: m.Body, MaxLength: m.Channel.MaxLength(),
		})
	}
	return response
}
