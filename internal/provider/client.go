// Package provider is the HTTP client of the message provider.
package provider

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptrace"
	"strconv"
	"strings"
	"time"

	"github.com/prometheus/client_golang/prometheus"

	"smart-campaign-composer/internal/app"
	"smart-campaign-composer/internal/domain"
)

const (
	// requestTimeout covers the whole request, including reading the answer.
	requestTimeout = 10 * time.Second
	// defaultPause is used when a 429 does not say how long to wait.
	defaultPause = time.Second
	maxPause     = time.Hour
)

// Client implements app.Provider.
type Client struct {
	url     string
	http    *http.Client
	metrics metrics
}

// NewClient takes the base address of the provider.
func NewClient(url string, registerer prometheus.Registerer) *Client {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	// A reused connection may just have been closed by the provider. Then net/http either repeats
	// the request on its own or fails in a way that leaves the outcome unknown.
	transport.DisableKeepAlives = true
	return &Client{url: url, metrics: newMetrics(registerer), http: &http.Client{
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

func (c *Client) Send(ctx context.Context, d app.Delivery) (app.Answer, error) {
	answer, err := c.send(ctx, d)
	c.metrics.count(d, answer)
	return answer, err
}

func (c *Client) send(ctx context.Context, d app.Delivery) (app.Answer, error) {
	payload, err := json.Marshal(messageRequest{
		Channel: d.Message.Channel, To: d.Address, Subject: d.Message.Subject, Body: d.Message.Body,
	})
	if err != nil {
		return app.Answer{Outcome: app.OutcomeUnknown}, err
	}
	// Without a connection nothing can have reached the provider.
	connected := false
	ctx = httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{
		GotConn: func(httptrace.GotConnInfo) { connected = true },
	})
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, c.url+"/messages", bytes.NewReader(payload))
	if err != nil {
		return app.Answer{Outcome: app.OutcomeUnknown}, err
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Idempotency-Key", d.Key)
	started := time.Now()
	response, err := c.http.Do(request)
	if err != nil && !connected {
		return app.Answer{Outcome: app.OutcomeTemporary}, err
	}
	if err != nil {
		return app.Answer{Outcome: app.OutcomeUnknown}, err
	}
	defer response.Body.Close()
	c.metrics.responseTime.WithLabelValues(string(d.Message.Channel)).Observe(time.Since(started).Seconds())

	code := response.StatusCode
	if code >= 200 && code < 300 {
		return app.Answer{Outcome: app.OutcomeAccepted}, nil
	}
	err = fmt.Errorf("provider answered %d", code)
	switch {
	case code == http.StatusTooManyRequests:
		return app.Answer{Outcome: app.OutcomeThrottled, RetryAfter: retryAfter(response.Header)}, err
	case code == http.StatusInternalServerError, code == http.StatusServiceUnavailable:
		return app.Answer{Outcome: app.OutcomeTemporary}, err
	case code >= 400 && code < 500:
		return app.Answer{Outcome: app.OutcomeRejected}, err
	default:
		return app.Answer{Outcome: app.OutcomeUnknown}, err
	}
}

// retryAfter reads how long to wait from a 429. The header holds seconds or a date.
func retryAfter(header http.Header) time.Duration {
	value := strings.TrimSpace(header.Get("Retry-After"))
	var wait time.Duration
	if at, err := http.ParseTime(value); err == nil {
		// The clock of the provider may differ from ours.
		now, err := http.ParseTime(header.Get("Date"))
		if err != nil {
			now = time.Now()
		}
		wait = at.Sub(now)
	} else if value != "" && strings.Trim(value, "0123456789") == "" {
		seconds, err := strconv.Atoi(value)
		if err != nil || seconds > int(maxPause/time.Second) {
			return maxPause // also for a number that is too long to read
		}
		wait = time.Duration(seconds) * time.Second
	}
	if wait <= 0 {
		return defaultPause
	}
	return min(wait, maxPause)
}
