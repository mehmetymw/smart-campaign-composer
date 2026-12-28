package provider_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"

	"smart-campaign-composer/internal/app"
	"smart-campaign-composer/internal/domain"
	"smart-campaign-composer/internal/provider"
)

var delivery = app.Delivery{
	Key: "m1", Address: "+905550000001",
	Message: domain.Message{Channel: domain.SMS, Body: "Merhaba Ayşe"},
}

// Architecture section 9.
func TestOutcomeOfAnswer(t *testing.T) {
	answer := func(status int) http.HandlerFunc {
		return func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(status) }
	}
	cases := []struct {
		name   string
		answer http.HandlerFunc
		want   app.Outcome
	}{
		{"200", answer(200), app.OutcomeAccepted},
		{"202", answer(202), app.OutcomeAccepted},
		{"400", answer(400), app.OutcomeRejected},
		{"422", answer(422), app.OutcomeRejected},
		{"429", answer(429), app.OutcomeThrottled},
		{"500", answer(500), app.OutcomeTemporary},
		{"503", answer(503), app.OutcomeTemporary},
		{"502", answer(502), app.OutcomeUnknown},
		{"504", answer(504), app.OutcomeUnknown},
		{"unreadable answer", answerGarbage, app.OutcomeUnknown},
		{"connection breaks before the answer", breakConnection, app.OutcomeUnknown},
		{"answer never comes", neverAnswer, app.OutcomeUnknown},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			server, requests := newServer(t, c.answer)
			// Shorter than the real limit, so the test does not wait 10 seconds.
			ctx, cancel := context.WithTimeout(t.Context(), 500*time.Millisecond)
			defer cancel()
			got, err := provider.NewClient(server.URL, prometheus.NewRegistry()).Send(ctx, delivery)
			if got.Outcome != c.want || (err == nil) != (c.want == app.OutcomeAccepted) {
				t.Errorf("got outcome %v and error %v, want outcome %v and an error unless accepted", got.Outcome, err, c.want)
			}
			if requests.Load() != 1 {
				t.Errorf("got %d requests, want 1", requests.Load())
			}
		})
	}
}

// GON-8, K-041. The clock of this provider is years behind, so a date only makes sense next to its Date header.
func TestRetryAfter(t *testing.T) {
	const date = "Wed, 01 Jan 2020 10:00:00 GMT"
	cases := []struct {
		name, value string
		want        time.Duration
	}{
		{"seconds", "7", 7 * time.Second},
		{"date", "Wed, 01 Jan 2020 10:00:30 GMT", 30 * time.Second},

		{"missing", "", time.Second},
		{"not a time", "soon", time.Second},
		{"fraction", "2.5", time.Second},
		{"zero", "0", time.Second},
		{"negative", "-5", time.Second},
		{"date in the past", "Wed, 01 Jan 2020 09:59:00 GMT", time.Second},
		{"date is now", date, time.Second},

		{"one hour", "3600", time.Hour},
		{"seconds over one hour", "3601", time.Hour},
		{"date over one hour", "Fri, 03 Jan 2020 10:00:00 GMT", time.Hour},
		{"too many digits for a number", strings.Repeat("9", 100), time.Hour},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			server, _ := newServer(t, func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Date", date)
				if c.value != "" {
					w.Header().Set("Retry-After", c.value)
				}
				w.WriteHeader(http.StatusTooManyRequests)
			})
			got, _ := provider.NewClient(server.URL, prometheus.NewRegistry()).Send(t.Context(), delivery)
			if want := (app.Answer{Outcome: app.OutcomeThrottled, RetryAfter: c.want}); got != want {
				t.Errorf("Retry-After %q: got %+v, want %+v", c.value, got, want)
			}
		})
	}
}

// Architecture section 9: without a connection the message cannot have been accepted.
func TestUnreachableProviderIsTemporary(t *testing.T) {
	server, _ := newServer(t, nil)
	server.Close()
	if got, err := provider.NewClient(server.URL, prometheus.NewRegistry()).Send(t.Context(), delivery); got.Outcome != app.OutcomeTemporary || err == nil {
		t.Errorf("got outcome %v and error %v, want temporary with an error", got.Outcome, err)
	}
}

// GON-2: net/http repeats a request by itself when it has an Idempotency-Key and a reused connection
// breaks. Repeating is the decision of the sender, so the client must not do it.
func TestBrokenReusedConnectionIsNotRetried(t *testing.T) {
	server, requests := newServer(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Idempotency-Key") == "second" {
			breakConnection(w, r)
		}
	})
	client := provider.NewClient(server.URL, prometheus.NewRegistry())
	second := delivery
	second.Key = "second"

	if got, err := client.Send(t.Context(), delivery); got.Outcome != app.OutcomeAccepted {
		t.Fatalf("first message: got outcome %v and error %v, want accepted", got.Outcome, err)
	}
	if got, _ := client.Send(t.Context(), second); got.Outcome != app.OutcomeUnknown {
		t.Errorf("second message: got outcome %v, want unknown", got.Outcome)
	}
	if requests.Load() != 2 {
		t.Errorf("got %d requests for 2 messages", requests.Load())
	}
}

// A provider may close an idle connection at any time. The next message must still arrive, once.
// Whether the client notices the closed connection in time is a race, hence the many rounds.
func TestIdleConnectionClosedByProvider(t *testing.T) {
	server, requests := newServer(t, func(http.ResponseWriter, *http.Request) {})
	client := provider.NewClient(server.URL, prometheus.NewRegistry())
	for n := range int64(500) {
		if got, err := client.Send(t.Context(), delivery); got.Outcome != app.OutcomeAccepted {
			t.Fatalf("message %d: got outcome %v and error %v, want accepted", n+1, got.Outcome, err)
		}
		if requests.Load() != n+1 {
			t.Fatalf("got %d requests for %d messages", requests.Load(), n+1)
		}
		server.CloseClientConnections()
	}
}

func TestRedirectIsNotFollowed(t *testing.T) {
	server, requests := newServer(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/elsewhere" {
			http.Redirect(w, r, "/elsewhere", http.StatusFound)
		}
	})
	_, _ = provider.NewClient(server.URL, prometheus.NewRegistry()).Send(t.Context(), delivery)
	if requests.Load() != 1 {
		t.Errorf("got %d requests, want 1", requests.Load())
	}
}

func TestRequestCarriesTheMessage(t *testing.T) {
	type body struct{ Channel, To, Subject, Body string }
	cases := []struct {
		name    string
		message domain.Message
		want    body
	}{
		{"SMS", domain.Message{Channel: domain.SMS, Body: "Merhaba Ayşe"},
			body{Channel: "sms", To: "address", Body: "Merhaba Ayşe"}},
		{"e-mail", domain.Message{Channel: domain.Email, Subject: "%30 indirim", Body: "<b>Ali</b>,\nmerhaba"},
			body{Channel: "email", To: "address", Subject: "%30 indirim", Body: "<b>Ali</b>,\nmerhaba"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var got body
			var request, key string
			server, _ := newServer(t, func(_ http.ResponseWriter, r *http.Request) {
				request, key = r.Method+" "+r.URL.Path, r.Header.Get("Idempotency-Key")
				if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
					t.Errorf("body is not JSON: %v", err)
				}
			})
			d := app.Delivery{Key: "m1", Address: "address", Message: c.message}
			if got, err := provider.NewClient(server.URL, prometheus.NewRegistry()).Send(t.Context(), d); got.Outcome != app.OutcomeAccepted {
				t.Fatalf("got outcome %v and error %v, want accepted", got.Outcome, err)
			}
			if request != "POST /messages" || key != "m1" || got != c.want {
				t.Errorf("got %s with key %q and %+v, want POST /messages with key m1 and %+v", request, key, got, c.want)
			}
		})
	}
}

// newServer counts the requests that arrive.
func newServer(t *testing.T, answer http.HandlerFunc) (*httptest.Server, *atomic.Int64) {
	t.Helper()
	var requests atomic.Int64
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		answer(w, r)
	}))
	t.Cleanup(server.Close)
	return server, &requests
}

// breakConnection closes the connection after the request has arrived.
func breakConnection(http.ResponseWriter, *http.Request) { panic(http.ErrAbortHandler) }

// answerGarbage sends something that is not HTTP.
func answerGarbage(w http.ResponseWriter, _ *http.Request) {
	conn, _, err := http.NewResponseController(w).Hijack()
	if err != nil {
		panic(err)
	}
	defer conn.Close()
	_, _ = io.WriteString(conn, "garbage\r\n\r\n")
}

// neverAnswer waits until the client gives up. The server only notices that after reading the body.
func neverAnswer(_ http.ResponseWriter, r *http.Request) {
	_, _ = io.Copy(io.Discard, r.Body)
	<-r.Context().Done()
}
