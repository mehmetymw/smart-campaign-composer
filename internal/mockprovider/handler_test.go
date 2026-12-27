package mockprovider_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"smart-campaign-composer/internal/mockprovider"
	"smart-campaign-composer/internal/postgres/postgrestest"
)

type message struct {
	Channel string `json:"channel"`
	To      string `json:"to"`
	Subject string `json:"subject"`
	Body    string `json:"body"`
}

var sms = message{Channel: "sms", To: "+905550000001", Body: "Merhaba"}

// connectionBroke stands for a request that got no answer.
const connectionBroke = 0

// GON-5, K-039: the decision about a key is kept in the database, so a restart does not forget it.
func TestDecisionSurvivesRestart(t *testing.T) {
	invalid := sms
	invalid.To = "+900000000001"
	cases := []struct {
		name    string
		message message
		want    int
		stored  string
	}{
		{"accepted", sms, http.StatusAccepted, "accepted"},
		{"rejected for good", invalid, http.StatusUnprocessableEntity, "rejected"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			pool := postgrestest.New(t)
			var first string
			for _, when := range []string{"first request", "after a restart"} {
				if got := send(t, start(t, pool, mockprovider.Faults{}), "key", c.message); got != c.want {
					t.Errorf("%s: got %d, want %d", when, got, c.want)
				}
				// The time shows whether this is still the first decision. Scan fails if there is none.
				var decision, receivedAt string
				if err := pool.QueryRow(t.Context(), `SELECT CASE WHEN accepted THEN 'accepted' ELSE 'rejected' END, received_at::text
					FROM provider_messages`).Scan(&decision, &receivedAt); err != nil {
					t.Fatal(err)
				}
				if first == "" {
					first = receivedAt
				}
				if decision != c.stored || receivedAt != first {
					t.Errorf("%s: stored as %s at %s, want %s at %s", when, decision, receivedAt, c.stored, first)
				}
			}
			expectCount(t, pool, "decisions", 1, `SELECT count(*) FROM provider_messages`)
		})
	}
}

// GON-5, GON-10: a repeated request must have a chance after a temporary error.
func TestTemporaryErrorIsNotRemembered(t *testing.T) {
	pool := postgrestest.New(t)
	if got := send(t, start(t, pool, mockprovider.Faults{ErrorRate: 1}), "key", sms); got < 500 {
		t.Errorf("got %d, want a 5xx", got)
	}
	expectCount(t, pool, "decisions after the error", 0, `SELECT count(*) FROM provider_messages`)

	if got := send(t, start(t, pool, mockprovider.Faults{}), "key", sms); got != http.StatusAccepted {
		t.Errorf("repeated request: got %d, want 202", got)
	}
}

// GON-10: the message is accepted, but the sender does not learn it.
func TestConnectionBreaksAfterAcceptance(t *testing.T) {
	pool := postgrestest.New(t)
	if got := send(t, start(t, pool, mockprovider.Faults{DropRate: 1}), "key", sms); got != connectionBroke {
		t.Errorf("got %d, want no answer", got)
	}
	expectCount(t, pool, "accepted messages", 1, `SELECT count(*) FROM provider_messages WHERE accepted`)
}

// GON-5, architecture section 8.
func TestSameKeyAtTheSameTimeIsAcceptedOnce(t *testing.T) {
	pool := postgrestest.New(t)
	url := start(t, pool, mockprovider.Faults{})
	var requests sync.WaitGroup
	for range 20 {
		requests.Go(func() {
			if got := send(t, url, "key", sms); got != http.StatusAccepted {
				t.Errorf("got %d, want 202", got)
			}
		})
	}
	requests.Wait()
	expectCount(t, pool, "accepted messages", 1, `SELECT count(*) FROM provider_messages WHERE accepted`)
}

// Architecture section 8.
func TestKeyOfAnotherMessageIsAnError(t *testing.T) {
	pool := postgrestest.New(t)
	url := start(t, pool, mockprovider.Faults{})
	first := message{Channel: "email", To: "1@example.com", Subject: "Merhaba", Body: "Merhaba"}
	if got := send(t, url, "key", first); got != http.StatusAccepted {
		t.Fatalf("first message: got %d, want 202", got)
	}
	for name, change := range map[string]func(*message){
		"channel":   func(m *message) { m.Channel = "sms" },
		"recipient": func(m *message) { m.To = "2@example.com" },
		"subject":   func(m *message) { m.Subject = "Selam" },
		"body":      func(m *message) { m.Body = "Selam" },
	} {
		other := first
		change(&other)
		if got := send(t, url, "key", other); got < 400 || got > 499 {
			t.Errorf("other %s: got %d, want a 4xx", name, got)
		}
	}
	expectCount(t, pool, "messages like the first", 1, `SELECT count(*) FROM provider_messages
		WHERE channel = 'email' AND recipient = '1@example.com' AND subject = 'Merhaba' AND body = 'Merhaba'`)
	expectCount(t, pool, "messages", 1, `SELECT count(*) FROM provider_messages`)
}

// Architecture section 13: the arrival is recorded whatever happens to the request, before the delay.
func TestEveryArrivalIsRecorded(t *testing.T) {
	const delay = 50 * time.Millisecond
	pool := postgrestest.New(t)
	slow := mockprovider.Faults{MinDelay: delay, MaxDelay: delay}
	failing, dropping := slow, slow
	failing.ErrorRate, dropping.DropRate = 1, 1
	for i, faults := range []mockprovider.Faults{slow, failing, dropping, slow} {
		url := start(t, pool, faults)
		sent := time.Now()
		send(t, url, "key", sms)
		answered := time.Now()
		if took := answered.Sub(sent); took < delay {
			t.Errorf("request %d: answered after %v, want at least %v (GON-10)", i+1, took, delay)
		}
		// PostgreSQL keeps microseconds.
		expectCount(t, pool, "arrivals of this request", 1, `SELECT count(*) FROM provider_requests
			WHERE key = 'key' AND channel = 'sms' AND arrived_at BETWEEN $1 AND $2`,
			sent.Truncate(time.Microsecond), answered.Add(-delay+time.Microsecond))
	}
	expectCount(t, pool, "arrivals", 4, `SELECT count(*) FROM provider_requests`)
}

// GON-10, architecture section 13. Every request may start a new period here, so its end shows in a
// Retry-After that is long again.
func TestThrottlingIsAPeriodOfOneChannel(t *testing.T) {
	const period = 2 * time.Second
	pool := postgrestest.New(t)
	url := start(t, pool, mockprovider.Faults{ThrottleRate: 1, ThrottleTime: period})
	email := message{Channel: "email", To: "1@example.com", Subject: "Merhaba", Body: "Merhaba"}
	requests := 0
	expectWait := func(when string, m message, want int) {
		t.Helper()
		seconds, date, sent := retryAfter(t, url, m)
		requests += sent
		if seconds != want {
			t.Errorf("%s: got Retry-After %d, want %d", when, seconds, want)
		}
		// A date has no fractions of a second either and may be up to a second later.
		if date < want || date > want+1 {
			t.Errorf("%s: got a date %d seconds ahead, want %d or one more", when, date, want)
		}
	}

	expectWait("first SMS", sms, 2)
	started := time.Now()
	time.Sleep(time.Until(started.Add(1200 * time.Millisecond)))
	expectWait("SMS after 1.2 seconds", sms, 1)
	expectWait("first e-mail", email, 2)
	time.Sleep(time.Until(started.Add(period + 50*time.Millisecond)))
	expectWait("SMS after the period", sms, 2)

	expectCount(t, pool, "arrivals", requests, `SELECT count(*) FROM provider_requests`)
	expectCount(t, pool, "decisions", 0, `SELECT count(*) FROM provider_messages`)
}

// retryAfter sends requests until the provider has answered with both forms, and returns them in seconds.
func retryAfter(t *testing.T, url string, m message) (seconds, date, requests int) {
	t.Helper()
	for requests = 1; requests <= 50; requests++ {
		response := post(t, url, "key", m)
		if response == nil || response.StatusCode != http.StatusTooManyRequests {
			t.Fatalf("got %+v, want 429", response)
		}
		value := response.Header.Get("Retry-After")
		if n, err := strconv.Atoi(value); err == nil {
			seconds = n
		} else if at, err := http.ParseTime(value); err == nil {
			now, err := http.ParseTime(response.Header.Get("Date"))
			if err != nil {
				t.Fatal(err)
			}
			date = int(at.Sub(now).Seconds())
		} else {
			t.Fatalf("got Retry-After %q, want seconds or a date", value)
		}
		if seconds != 0 && date != 0 {
			return seconds, date, requests
		}
	}
	t.Fatal("50 answers used the same form of Retry-After")
	return 0, 0, 0
}

// start runs a provider with its own store. Several of them on one database are like restarts.
func start(t *testing.T, pool *pgxpool.Pool, faults mockprovider.Faults) (url string) {
	t.Helper()
	store, err := mockprovider.NewStore(t.Context(), pool)
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(mockprovider.NewHandler(store, faults))
	t.Cleanup(server.Close)
	return server.URL
}

// send returns the status of the answer, or connectionBroke.
func send(t *testing.T, url, key string, m message) int {
	t.Helper()
	if response := post(t, url, key, m); response != nil {
		return response.StatusCode
	}
	return connectionBroke
}

// post returns nil if there was no answer. The body is already closed.
func post(t *testing.T, url, key string, m message) *http.Response {
	t.Helper()
	body, err := json.Marshal(m)
	if err != nil {
		t.Error(err)
	}
	request, err := http.NewRequest(http.MethodPost, url+"/messages", strings.NewReader(string(body)))
	if err != nil {
		t.Error(err)
		return nil
	}
	request.Header.Set("Idempotency-Key", key)
	request.Close = true // net/http may repeat a request on a reused connection
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		return nil
	}
	_ = response.Body.Close()
	return response
}

func expectCount(t *testing.T, pool *pgxpool.Pool, what string, want int, sql string, args ...any) {
	t.Helper()
	var got int
	if err := pool.QueryRow(t.Context(), sql, args...).Scan(&got); err != nil {
		t.Fatal(err)
	}
	if got != want {
		t.Errorf("got %d %s, want %d", got, what, want)
	}
}
