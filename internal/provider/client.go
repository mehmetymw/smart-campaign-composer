// Package provider is the HTTP client of the message provider.
package provider

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	"smart-campaign-composer/internal/app"
	"smart-campaign-composer/internal/domain"
)

// requestTimeout covers the whole request, including reading the answer.
const requestTimeout = 10 * time.Second

// Client implements app.Provider.
type Client struct {
	url  string
	http *http.Client
}

// NewClient takes the base address of the provider.
func NewClient(url string) *Client {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	// A reused connection may just have been closed by the provider. Then net/http either repeats
	// the request on its own or fails in a way that leaves the outcome unknown.
	transport.DisableKeepAlives = true
	return &Client{url: url, http: &http.Client{
		Timeout:   requestTimeout,
		Transport: transport,
		// A redirect would be a second request.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
}

type messageRequest struct {
	Channel domain.Channel `json:"channel"`
	To      string         `json:"to"`
	Subject string         `json:"subject,omitempty"`
	Body    string         `json:"body"`
}

func (c *Client) Send(ctx context.Context, d app.Delivery) (app.Outcome, error) {
	payload, err := json.Marshal(messageRequest{
		Channel: d.Message.Channel, To: d.Address, Subject: d.Message.Subject, Body: d.Message.Body,
	})
	if err != nil {
		return app.OutcomeUnknown, err
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, c.url+"/messages", bytes.NewReader(payload))
	if err != nil {
		return app.OutcomeUnknown, err
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Idempotency-Key", d.Key)
	response, err := c.http.Do(request)
	if err != nil {
		return app.OutcomeUnknown, err
	}
	defer response.Body.Close()

	switch code := response.StatusCode; {
	case code >= 200 && code < 300:
		return app.OutcomeAccepted, nil
	case code >= 400 && code < 500 && code != http.StatusTooManyRequests:
		return app.OutcomeRejected, fmt.Errorf("provider answered %d", code)
	default:
		return app.OutcomeUnknown, fmt.Errorf("provider answered %d", code)
	}
}
