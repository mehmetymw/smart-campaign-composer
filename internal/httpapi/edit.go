package httpapi

import (
	"encoding/json"
	"errors"
	"net/http"

	"smart-campaign-composer/internal/app"
	"smart-campaign-composer/internal/domain"
)

// editRequest leaves out what stays as it is.
type editRequest struct {
	Version    int     `json:"version"`
	Salutation *string `json:"salutation"`
	Messages   []struct {
		Channel domain.Channel `json:"channel"`
		Subject string         `json:"subject"`
		Body    string         `json:"body"`
	} `json:"messages"`
	Channels []domain.Channel `json:"channels"`
}

func editCampaign(campaigns *app.Campaigns) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var body editRequest
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBodyBytes)).Decode(&body); err != nil {
			writeError(w, http.StatusBadRequest, messageUnreadableRequest)
			return
		}
		edit := app.Edit{Salutation: body.Salutation, Channels: body.Channels}
		for _, m := range body.Messages {
			edit.Messages = append(edit.Messages, domain.Message{Channel: m.Channel, Subject: m.Subject, Body: m.Body})
		}
		campaign, err := campaigns.Edit(r.Context(), r.PathValue("id"), body.Version, edit)
		switch {
		case errors.Is(err, app.ErrNotFound):
			writeError(w, http.StatusNotFound, messageCampaignNotFound)
		case errors.Is(err, app.ErrStaleVersion):
			writeError(w, http.StatusConflict, messageStaleEdit)
		case errors.Is(err, app.ErrNotDraft):
			writeError(w, http.StatusConflict, messageNotEditable)
		case errors.Is(err, app.ErrChannelNotWritten):
			writeError(w, http.StatusBadRequest, messageChannelNotWritten)
		case err != nil:
			writeInternalError(w, "edit campaign", err)
		default:
			writeJSON(w, http.StatusOK, toResponse(campaign))
		}
	}
}
