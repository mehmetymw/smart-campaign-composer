package httpapi

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"smart-campaign-composer/internal/app"
)

// maxBodyBytes leaves room for the longest request with every character escaped.
const maxBodyBytes = 64 << 10

// reasonMessages are shown to the marketer when a campaign stops or fails.
var reasonMessages = map[app.Reason]string{
	app.ReasonMockLimit:      "Mock LLM yalnızca örnek istekleri tanır. Başka bir istek için API key gerekir.",
	app.ReasonLLMError:       "LLM yanıt vermedi.",
	app.ReasonInvalidRule:    "LLM geçerli bir kitle kuralı üretemedi.",
	app.ReasonInvalidContent: "LLM geçerli bir içerik üretemedi.",
	app.ReasonInternal:       "Beklenmeyen bir hata oluştu.",
}

// blockerMessages say why a draft cannot be approved.
var blockerMessages = map[app.Blocker]string{
	app.BlockerNoChannel:      "Hiç kanal seçili değil.",
	app.BlockerMissingContent: "Seçili bir kanalın içeriği yok.",
	app.BlockerNoRecipients:   "Bu kampanyadan mesaj alacak kimse yok.",
}

type campaignResponse struct {
	ID        string           `json:"id"`
	CreatedAt time.Time        `json:"created_at"`
	Request   string           `json:"request"`
	LLM       string           `json:"llm"`
	Status    app.Status       `json:"status"`
	Message   string           `json:"message,omitempty"`
	Version   int              `json:"version"`
	Blockers  []string         `json:"blockers"`
	Preview   *previewResponse `json:"preview"`
	Content   *contentResponse `json:"content"`
}

type previewResponse struct {
	Description []string         `json:"description"`
	Channels    []string         `json:"channels"`
	Audience    audienceResponse `json:"audience"`
}

type audienceResponse struct {
	Total int `json:"total"`
	SMS   int `json:"sms"`
	Email int `json:"email"`
}

type contentResponse struct {
	Salutation string            `json:"salutation"`
	Messages   []messageResponse `json:"messages"`
}

type messageResponse struct {
	Channel string `json:"channel"`
	Subject string `json:"subject,omitempty"`
	Body    string `json:"body"`
}

type summaryResponse struct {
	ID        string     `json:"id"`
	CreatedAt time.Time  `json:"created_at"`
	Request   string     `json:"request"`
	Status    app.Status `json:"status"`
}

func createCampaign(campaigns *app.Campaigns) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Request string `json:"request"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBodyBytes)).Decode(&body); err != nil {
			writeError(w, http.StatusBadRequest, "İstek okunamadı.")
			return
		}
		campaign, err := campaigns.Create(r.Context(), body.Request)
		switch {
		case errors.Is(err, app.ErrRequestEmpty):
			writeError(w, http.StatusBadRequest, "Kampanya isteği boş olamaz.")
		case errors.Is(err, app.ErrRequestTooLong):
			writeError(w, http.StatusBadRequest, fmt.Sprintf("Kampanya isteği en fazla %d karakter olabilir.", app.MaxRequestLength))
		case err != nil:
			writeInternalError(w, "create campaign", err)
		default:
			writeJSON(w, http.StatusCreated, toResponse(campaign))
		}
	}
}

func getCampaign(campaigns *app.Campaigns) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		campaign, err := campaigns.Get(r.Context(), r.PathValue("id"))
		switch {
		case errors.Is(err, app.ErrNotFound):
			writeError(w, http.StatusNotFound, "Kampanya bulunamadı.")
		case err != nil:
			writeInternalError(w, "get campaign", err)
		default:
			writeJSON(w, http.StatusOK, toResponse(campaign))
		}
	}
}

func listCampaigns(campaigns *app.Campaigns) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		list, err := campaigns.List(r.Context())
		if err != nil {
			writeInternalError(w, "list campaigns", err)
			return
		}
		response := make([]summaryResponse, 0, len(list))
		for _, c := range list {
			response = append(response, summaryResponse(c))
		}
		writeJSON(w, http.StatusOK, response)
	}
}

func getConfig(campaigns *app.Campaigns) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		name, examples := campaigns.LLM()
		writeJSON(w, http.StatusOK, map[string]any{
			"llm":                name,
			"mock":               examples != nil,
			"examples":           append([]string{}, examples...),
			"max_request_length": app.MaxRequestLength,
		})
	}
}

func toResponse(c app.Campaign) campaignResponse {
	response := campaignResponse{
		ID: c.ID, CreatedAt: c.CreatedAt, Request: c.Request, LLM: c.LLM,
		Status: c.Status, Message: reasonMessages[c.Reason], Version: c.Version,
		Blockers: []string{},
	}
	for _, blocker := range c.Blockers() {
		response.Blockers = append(response.Blockers, blockerMessages[blocker])
	}
	if p := c.Preview; p != nil {
		response.Preview = &previewResponse{
			Description: p.Rule.Describe(),
			Audience:    audienceResponse(p.Audience),
		}
		for _, channel := range p.Channels {
			response.Preview.Channels = append(response.Preview.Channels, string(channel))
		}
	}
	if c.Content != nil {
		response.Content = &contentResponse{Salutation: c.Content.Salutation}
		for _, m := range c.Content.Messages {
			response.Content.Messages = append(response.Content.Messages, messageResponse{
				Channel: string(m.Channel), Subject: m.Subject, Body: m.Body,
			})
		}
	}
	return response
}

func writeError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, map[string]string{"error": message})
}

func writeInternalError(w http.ResponseWriter, action string, err error) {
	slog.Error(action, "error", err)
	writeError(w, http.StatusInternalServerError, "Beklenmeyen bir hata oluştu.")
}
