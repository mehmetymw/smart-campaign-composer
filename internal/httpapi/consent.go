package httpapi

import (
	"errors"
	"net/http"
	"strconv"

	"smart-campaign-composer/internal/app"
	"smart-campaign-composer/internal/domain"
)

// withdrawConsent answers the same way when the consent is already withdrawn.
func withdrawConsent(campaigns *app.Campaigns) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		channel := domain.Channel(r.PathValue("channel"))
		if !channel.Valid() {
			writeError(w, http.StatusNotFound, "Kanal sms veya email olmalı.")
			return
		}
		userID, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		if err == nil {
			err = campaigns.WithdrawConsent(r.Context(), userID, channel)
		} else {
			err = app.ErrUserNotFound
		}
		switch {
		case errors.Is(err, app.ErrUserNotFound):
			writeError(w, http.StatusNotFound, "Kullanıcı bulunamadı.")
		case err != nil:
			writeInternalError(w, "withdraw consent", err)
		default:
			w.WriteHeader(http.StatusNoContent)
		}
	}
}
