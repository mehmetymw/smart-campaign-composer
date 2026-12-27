package httpapi

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"smart-campaign-composer/internal/app"
)

// maxBodyBytes leaves room for the longest request with every character escaped.
const maxBodyBytes = 64 << 10

type campaignResponse struct {
	ID          string                `json:"id"`
	CreatedAt   time.Time             `json:"created_at"`
	Request     string                `json:"request"`
	LLM         string                `json:"llm"`
	Status      app.Status            `json:"status"`
	Message     string                `json:"message,omitempty"`
	Unsupported []unsupportedResponse `json:"unsupported"`
	Version     int                   `json:"version"`
	Blockers    []string              `json:"blockers"`
	Warnings    []warningResponse     `json:"warnings"`
	Preview     *previewResponse      `json:"preview"`
	Content     *contentResponse      `json:"content"`
}

// unsupportedResponse quotes the request and says why that part cannot be fulfilled.
type unsupportedResponse struct {
	Text    string `json:"text"`
	Message string `json:"message"`
}

// warningResponse has to be accepted by its id to approve this version.
type warningResponse struct {
	ID      string `json:"id"`
	Message string `json:"message"`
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
	// MaxLength is the limit in characters for the body of an SMS and the subject of an e-mail.
	MaxLength int `json:"max_length"`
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
			writeError(w, http.StatusBadRequest, messageUnreadableRequest)
			return
		}
		campaign, err := campaigns.Create(r.Context(), body.Request)
		switch {
		case errors.Is(err, app.ErrRequestEmpty):
			writeError(w, http.StatusBadRequest, messageRequestEmpty)
		case errors.Is(err, app.ErrRequestTooLong):
			writeError(w, http.StatusBadRequest, messageRequestTooLong)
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
			writeError(w, http.StatusNotFound, messageCampaignNotFound)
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
		Unsupported: []unsupportedResponse{}, Blockers: []string{}, Warnings: []warningResponse{},
	}
	for _, u := range c.Unsupported {
		response.Unsupported = append(response.Unsupported, unsupportedResponse{
			Text: u.Text, Message: unsupportedMessages[u.Reason],
		})
	}
	for _, blocker := range c.Blockers() {
		response.Blockers = append(response.Blockers, describeBlocker(blocker))
	}
	for _, warning := range c.Warnings() {
		response.Warnings = append(response.Warnings, warningResponse{warning.ID(), describeWarning(warning)})
	}
	if p := c.Preview; p != nil {
		response.Preview = &previewResponse{
			Description: describeRule(p.Rule),
			Channels:    []string{},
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
				Channel: string(m.Channel), Subject: m.Subject, Body: m.Body, MaxLength: m.Channel.MaxLength(),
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
	writeError(w, http.StatusInternalServerError, messageInternalError)
}
