package httpapi_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"smart-campaign-composer/internal/app"
	"smart-campaign-composer/internal/domain"
	"smart-campaign-composer/internal/httpapi"
	"smart-campaign-composer/internal/llm"
	"smart-campaign-composer/internal/postgres"
	"smart-campaign-composer/internal/postgres/postgrestest"
)

// exampleRequest is the request in requirements section 1.
const exampleRequest = "Son 30 günde sepetine ürün ekleyip alışveriş yapmayan İstanbul'daki kullanıcılara " +
	"%30 indirim hatırlatması gönder. Samimi ama kısa olsun."

// SIS-2, LLM-2.
func TestExampleRequestBecomesDraft(t *testing.T) {
	api := newAPI(t, llm.Mock{})
	api.insertIstanbulUsersWithCart(t)

	got := api.prepare(t, exampleRequest)
	if got.Status != "draft" || got.Request != exampleRequest {
		t.Fatalf("got %+v, want a draft of the example request", got)
	}
	if got.Preview == nil || got.Content == nil {
		t.Fatalf("preview or content is missing: %+v", got)
	}
	if !slices.Equal(got.Preview.Channels, []string{"sms", "email"}) {
		t.Errorf("got channels %v, want both (KAN-1)", got.Preview.Channels)
	}
	if want := (audience{Total: 3, SMS: 2, Email: 2}); got.Preview.Audience != want {
		t.Errorf("got audience %+v, want %+v", got.Preview.Audience, want)
	}
	description := strings.Join(got.Preview.Description, "\n")
	if !strings.Contains(description, "İstanbul") || strings.Count(description, "30 gün") != 2 {
		t.Errorf("description must name the city and both periods: %q", description)
	}
	if got.Content.Salutation == "" {
		t.Error("salutation is empty (ICR-5)")
	}
	var channels []string
	for _, message := range got.Content.Messages {
		channels = append(channels, message.Channel)
		if !strings.Contains(message.Body, "%30") {
			t.Errorf("%s does not mention the discount: %q", message.Channel, message.Body)
		}
	}
	if !slices.Equal(channels, []string{"sms", "email"}) {
		t.Errorf("got content for %v, want both channels", channels)
	}
}

// K-047.
func TestMockStopsOnOtherRequests(t *testing.T) {
	got := newAPI(t, llm.Mock{}).prepare(t, "Ankara'daki herkese SMS gönder.")
	if got.Status != "stopped" || got.Preview != nil || got.Content != nil {
		t.Errorf("got %+v, want stopped without preview and content", got)
	}
	if !strings.Contains(strings.ToLower(got.Message), "mock") {
		t.Errorf("message %q does not mention the mock mode", got.Message)
	}
}

// LLM-2, LLM-4: nothing invalid is shown, and the mock does not take over.
func TestLLMFailureEndsAsFailed(t *testing.T) {
	const validRule = `{
		"audience": "filtered",
		"criteria": [{"type": "city", "op": "in", "values": ["İstanbul"]}],
		"channels": null,
		"unsupported": []
	}`
	sms := domain.Message{Channel: domain.SMS, Body: "Merhaba"}
	email := domain.Message{Channel: domain.Email, Subject: "Merhaba", Body: "Merhaba"}
	unavailable := errors.New("LLM is unavailable")

	cases := []struct {
		name        string
		llm         fakeLLM
		wantPreview bool
	}{
		{"rule call fails", fakeLLM{ruleErr: unavailable}, false},
		{"rule is not JSON", fakeLLM{rule: "SELECT * FROM users"}, false},
		{"rule has an unknown city", fakeLLM{rule: strings.Replace(validRule, "İstanbul", "Berlin", 1)}, false},
		{"content call fails", fakeLLM{rule: validRule, contentErr: unavailable}, true},
		{"content has no SMS", fakeLLM{rule: validRule, messages: []domain.Message{email}}, true},
		{"content has no e-mail", fakeLLM{rule: validRule, messages: []domain.Message{sms}}, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := newAPI(t, c.llm).prepare(t, exampleRequest)
			if got.Status != "failed" || got.Message == "" {
				t.Errorf("got status %q and message %q, want failed with a message", got.Status, got.Message)
			}
			if got.Content != nil {
				t.Errorf("content is shown: %+v", got.Content)
			}
			if (got.Preview != nil) != c.wantPreview {
				t.Errorf("preview: got %+v, want present: %v", got.Preview, c.wantPreview)
			}
		})
	}
}

// LLM-8: the limit counts characters, not bytes.
func TestRequestLength(t *testing.T) {
	api := newAPI(t, llm.Mock{})

	for name, request := range map[string]string{"empty": "", "2,001 characters": strings.Repeat("ş", 2001)} {
		var body struct{ Error string }
		if status := api.create(t, request, &body); status != http.StatusBadRequest || body.Error == "" {
			t.Errorf("%s: got %d with error %q, want 400 with an error", name, status, body.Error)
		}
	}
	var list []campaign
	if api.get(t, "/api/campaigns", &list); len(list) != 0 {
		t.Errorf("rejected requests were saved: %+v", list)
	}

	longest := strings.Repeat("ş", 2000)
	if got := api.prepare(t, longest); got.Request != longest {
		t.Errorf("2,000 characters came back changed: %q", got.Request)
	}
}

func TestUnknownCampaignIsNotFound(t *testing.T) {
	api := newAPI(t, llm.Mock{})
	for _, id := range []string{"00000000-0000-4000-8000-000000000000", "not-a-uuid"} {
		if status := api.get(t, "/api/campaigns/"+id, nil); status != http.StatusNotFound {
			t.Errorf("read %s: got %d, want 404", id, status)
		}
		if status := api.get(t, "/api/campaigns/"+id+"/stats", nil); status != http.StatusNotFound {
			t.Errorf("stats of %s: got %d, want 404", id, status)
		}
		if status := api.approve(t, id, 1, nil); status != http.StatusNotFound {
			t.Errorf("approve %s: got %d, want 404", id, status)
		}
	}
}

func TestListShowsNewestFirst(t *testing.T) {
	api := newAPI(t, llm.Mock{})
	var list []campaign
	if api.get(t, "/api/campaigns", &list); list == nil || len(list) != 0 {
		t.Errorf("without campaigns: got %#v, want an empty array", list)
	}

	first := api.prepare(t, exampleRequest)
	second := api.prepare(t, "Başka bir istek")
	api.get(t, "/api/campaigns", &list)
	if len(list) != 2 || list[0].ID != second.ID || list[1].ID != first.ID {
		t.Fatalf("got %+v, want the second campaign, then the first", list)
	}
	if list[0].Request != "Başka bir istek" || list[0].Status != "stopped" || list[1].Status != "draft" {
		t.Errorf("got %+v, want the request and status of each campaign", list)
	}
}

// LLM-2.
func TestConfig(t *testing.T) {
	cases := []struct {
		name     string
		llm      app.LLM
		mock     bool
		examples []string
	}{
		{"mock LLM", llm.Mock{}, true, []string{exampleRequest}},
		{"real LLM", fakeLLM{}, false, nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var config struct {
				Mock             bool     `json:"mock"`
				Examples         []string `json:"examples"`
				MaxRequestLength int      `json:"max_request_length"`
			}
			newAPI(t, c.llm).get(t, "/api/config", &config)
			if config.Mock != c.mock || config.MaxRequestLength != 2000 {
				t.Errorf("got %+v, want mock %v and max_request_length 2000", config, c.mock)
			}
			if config.Examples == nil {
				t.Error("examples is null, the page expects an array")
			}
			for _, example := range c.examples {
				if !slices.Contains(config.Examples, example) {
					t.Errorf("example %q is missing", example)
				}
			}
			if !c.mock && len(config.Examples) != 0 {
				t.Errorf("a real LLM has no examples, got %q", config.Examples)
			}
		})
	}
}

// campaign is the JSON the page reads (web/src/api.ts).
type campaign struct {
	ID       string   `json:"id"`
	Request  string   `json:"request"`
	Status   string   `json:"status"`
	Message  string   `json:"message"`
	Version  int      `json:"version"`
	Blockers []string `json:"blockers"`
	Preview  *struct {
		Description []string `json:"description"`
		Channels    []string `json:"channels"`
		Audience    audience `json:"audience"`
	} `json:"preview"`
	Content *struct {
		Salutation string `json:"salutation"`
		Messages   []struct {
			Channel string `json:"channel"`
			Body    string `json:"body"`
		} `json:"messages"`
	} `json:"content"`
}

type audience struct{ Total, SMS, Email int }

// api is a running server with its own empty database.
type api struct {
	url       string
	campaigns *app.Campaigns
	pool      *pgxpool.Pool
}

// newAPI uses a real HTTP server, because it cancels a request's context once it is answered.
func newAPI(t *testing.T, model app.LLM) api {
	t.Helper()
	return newAPIWithClock(t, model, time.Now)
}

func newAPIWithClock(t *testing.T, model app.LLM, now func() time.Time) api {
	t.Helper()
	pool := postgrestest.New(t)
	campaigns := app.NewCampaigns(postgres.NewStore(pool), model, now)
	server := httptest.NewServer(httpapi.NewHandler(campaigns, pool.Ping))
	t.Cleanup(func() {
		server.Close()
		campaigns.Wait()
	})
	return api{server.URL, campaigns, pool}
}

// prepare creates a campaign and returns it when its preparation has ended.
func (a api) prepare(t *testing.T, request string) campaign {
	t.Helper()
	var created, prepared campaign
	if status := a.create(t, request, &created); status < 200 || status > 299 {
		t.Fatalf("create: got %d, want 2xx", status)
	}
	a.campaigns.Wait()
	if status := a.get(t, "/api/campaigns/"+created.ID, &prepared); status != http.StatusOK {
		t.Fatalf("read: got %d, want 200", status)
	}
	return prepared
}

func (a api) create(t *testing.T, request string, body any) int {
	t.Helper()
	payload, err := json.Marshal(map[string]string{"request": request})
	if err != nil {
		t.Fatal(err)
	}
	response, err := http.Post(a.url+"/api/campaigns", "application/json", strings.NewReader(string(payload)))
	return decode(t, response, err, body)
}

func (a api) get(t *testing.T, path string, body any) int {
	t.Helper()
	response, err := http.Get(a.url + path)
	return decode(t, response, err, body)
}

// decode reads the JSON body unless body is nil, and returns the status code.
func decode(t *testing.T, response *http.Response, err error, body any) int {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if body != nil {
		if err := json.NewDecoder(response.Body).Decode(body); err != nil {
			t.Fatalf("status %d, invalid JSON: %v", response.StatusCode, err)
		}
	}
	return response.StatusCode
}

// insertIstanbulUsersWithCart adds one user per consent combination.
func (a api) insertIstanbulUsersWithCart(t *testing.T) {
	t.Helper()
	_, err := a.pool.Exec(t.Context(), `
		WITH added AS (
			INSERT INTO users (phone, email, city, signed_up_at, sms_consent, email_consent) VALUES
				('+905550000001', '1@example.com', 'İstanbul', now(), true, true),
				('+905550000002', '2@example.com', 'İstanbul', now(), true, false),
				('+905550000003', '3@example.com', 'İstanbul', now(), false, true),
				('+905550000004', '4@example.com', 'İstanbul', now(), false, false)
			RETURNING id
		)
		INSERT INTO cart_events (user_id, occurred_at) SELECT id, now() - interval '5 days' FROM added`)
	if err != nil {
		t.Fatal(err)
	}
}

// fakeLLM stands for a real LLM: it has no examples.
type fakeLLM struct {
	rule       string
	ruleErr    error
	messages   []domain.Message
	contentErr error
}

func (fakeLLM) Name() string       { return "fake" }
func (fakeLLM) Examples() []string { return nil }

func (f fakeLLM) GenerateRule(context.Context, string) ([]byte, error) {
	return []byte(f.rule), f.ruleErr
}

func (f fakeLLM) GenerateContent(context.Context, string, []domain.Channel) (domain.Content, error) {
	return domain.Content{Salutation: "Değerli müşterimiz", Messages: f.messages}, f.contentErr
}
