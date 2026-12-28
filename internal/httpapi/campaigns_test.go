package httpapi_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/prometheus/client_golang/prometheus"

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
		t.Fatalf("got content for %v, want both channels", channels)
	}
	if sms, email := got.Content.Messages[0].MaxLength, got.Content.Messages[1].MaxLength; sms != 160 || email != 80 {
		t.Errorf("got the limits %d for SMS and %d for e-mail, want 160 and 80 (ICR-1)", sms, email)
	}
}

// SIS-2, K-047: every example ends with the people it asks for, or stops for the right reason.
func TestMockExamples(t *testing.T) {
	api := newAPI(t, llm.Mock{})
	// Everyone but "refuses" has both consents. The names say what is special about a user.
	api.exec(t, `
		INSERT INTO users (id, first_name, phone, email, city, signed_up_at, sms_consent, email_consent)
		SELECT id, name, '+9055500000' || lpad(id::text, 2, '0'), id || '@example.com', city, now() - joined * interval '1 day',
		       name <> 'refuses', name <> 'refuses'
		FROM (VALUES
			(1, 'cart',          'İstanbul', 500),
			(2, 'bought',        'İstanbul', 500),
			(3, 'spent1000',     'Bursa',    500),
			(4, 'spent999',      'Bursa',    500),
			(5, 'spentLongAgo',  'İzmir',    500),
			(6, 'spent500',      'İzmir',    500),
			(7, 'new',           'Ankara',   10),
			(8, 'newBought',     'Bursa',    10),
			(9, 'newInIstanbul', 'İstanbul', 10),
			(10, 'newNoCity',    NULL,       10),
			(11, 'refuses',      'Ankara',   10),
			(12, 'spent600',     'İzmir',    500),
			(13, 'before80days', 'Ankara',   500),
			(14, 'before100',    'Ankara',   500)
		) AS u (id, name, city, joined)`)
	api.exec(t, `INSERT INTO cart_events (user_id, occurred_at)
		SELECT id, now() - interval '5 days' FROM users WHERE first_name IN ('cart', 'bought')`)
	api.exec(t, `
		INSERT INTO orders (user_id, amount_kurus, occurred_at)
		SELECT u.id, tl * 100, now() - days * interval '1 day'
		FROM (VALUES
			('bought', 10, 20),
			('spent1000', 600, 10), ('spent1000', 400, 80),
			('spent999', 999, 10), ('spent999', 5000, 100),
			('spentLongAgo', 499, 300), ('spentLongAgo', 5000, 400),
			('spent500', 500, 300),
			('spent600', 600, 170),
			('before80days', 600, 80),
			('before100', 600, 100),
			('newBought', 10, 5)
		) AS o (name, tl, days) JOIN users u ON u.first_name = o.name`)

	examples := map[string]struct {
		channels []string
		people   []string
		// warns is true if the request has no percentage (ICR-7).
		warns bool
		// A stopped example has a reason instead of people.
		reason      app.Reason
		unsupported []domain.Unsupported
	}{
		exampleRequest: {channels: []string{"sms", "email"}, people: []string{"cart"}},
		"Son 3 ayda en az 1.000 TL harcayan kullanıcılara sadece SMS ile %15 indirim duyurusu gönder.": {
			channels: []string{"sms"}, people: []string{"spent1000"}},
		"Tüm kullanıcılara %10 indirim duyurusu gönder.": {
			channels: []string{"sms", "email"}, people: []string{
				"cart", "bought", "spent1000", "spent999", "spentLongAgo", "spent500",
				"new", "newBought", "newInIstanbul", "newNoCity", "spent600",
				"before80days", "before100",
			}},
		"İstanbul hariç, son 2 haftada kayıt olmuş ve hiç alışveriş yapmamış kullanıcılara %20 hoş geldin indirimi gönder.": {
			channels: []string{"sms", "email"}, people: []string{"new"}},
		"Email a 25% discount to customers in Ankara or Izmir who spent less than 500 TL in the last year.": {
			channels: []string{"email"}, people: []string{"spentLongAgo", "new"}},
		"Son 6 ayda alışveriş yapmış İzmir'deki kullanıcılara yeni sezon ürünlerinin geldiğini duyur.": {
			channels: []string{"sms", "email"}, people: []string{"spent600"},
			warns: true},
		"Son 90 günde alışveriş yapmamış Ankara'daki kullanıcılara %15 indirimi sıcak bir dille duyur.": {
			channels: []string{"sms", "email"}, people: []string{"new", "before100"}},
		"Ankara'da yaşayan 30 yaşından küçük kullanıcılara %20 indirim gönder.": {
			reason:      app.ReasonUnsupported,
			unsupported: []domain.Unsupported{{Text: "30 yaşından küçük", Reason: domain.UnsupportedCriterion}}},
		"Çok harcayan kullanıcılara %20 indirim gönder.": {
			reason:      app.ReasonUnsupported,
			unsupported: []domain.Unsupported{{Text: "Çok harcayan", Reason: domain.UnsupportedVague}}},
		"SMS ile %20 indirim duyurusu gönder.": {reason: app.ReasonNoAudience},
	}
	if got := len(llm.Mock{}.Examples()); got != len(examples) {
		t.Errorf("the mock has %d examples, %d are tested", got, len(examples))
	}
	for request, want := range examples {
		t.Run(request, func(t *testing.T) {
			got := api.prepare(t, request)
			if want.reason != "" {
				stored, err := api.campaigns.Get(t.Context(), got.ID)
				if err != nil {
					t.Fatal(err)
				}
				if stored.Status != app.Stopped || stored.Reason != want.reason || !slices.Equal(stored.Unsupported, want.unsupported) {
					t.Errorf("got %s because of %q %+v, want stopped because of %q %+v",
						stored.Status, stored.Reason, stored.Unsupported, want.reason, want.unsupported)
				}
				return
			}

			if got.Status != "draft" || !slices.Equal(got.Preview.Channels, want.channels) {
				t.Fatalf("got %+v, want a draft for %v", got, want.channels)
			}
			var written []string
			for _, message := range got.Content.Messages {
				written = append(written, message.Channel)
			}
			if !slices.Equal(written, want.channels) {
				t.Errorf("got content for %v, want %v", written, want.channels)
			}
			if len(got.Blockers) != 0 || (len(got.Warnings) > 0) != want.warns {
				t.Errorf("got blockers %q and warnings %+v, want no blocker and a warning: %v", got.Blockers, got.Warnings, want.warns)
			}
			if want.warns {
				api.refuseApproval(t, got.ID, got.Version)
			}
			if status := api.approveAccepting(t, got.ID, got.Version, got.warningIDs(), nil); status != http.StatusOK {
				t.Fatalf("approve: got %d, want 200", status)
			}
			var messages, wantMessages []string
			for _, message := range api.messages(t, got.ID) {
				part := strings.Fields(message) // channel, address, name
				messages = append(messages, part[0]+" "+part[2])
			}
			for _, channel := range want.channels {
				for _, name := range want.people {
					wantMessages = append(wantMessages, channel+" "+name)
				}
			}
			slices.Sort(messages)
			slices.Sort(wantMessages)
			if !slices.Equal(messages, wantMessages) {
				t.Errorf("got messages %q, want %q", messages, wantMessages)
			}
		})
	}
}

// KIT-6, KIT-7, GON-11: a request that cannot be fulfilled stops before its audience is counted
// or its content is written.
func TestUnfulfillableRequestStops(t *testing.T) {
	const istanbul = `{"type": "city", "op": "in", "values": ["İstanbul"]}`
	var all []string
	for _, reason := range domain.UnsupportedReasons() {
		all = append(all, string(reason))
	}
	cases := []struct {
		name, audience, criteria string
		reasons                  []string
		explains                 string // has to be in the message of every part
	}{
		{"every reason next to a valid criterion", "filtered", istanbul, all, ``},
		{"nothing but an unsupported criterion", "filtered", ``, []string{"vague"}, ``},
		{"everyone on an unsupported channel", "all", ``, []string{"channel"}, ``},
		// Without this explanation the marketer could expect the campaign to start later.
		{"complete audience, but a sending time", "filtered", istanbul, []string{"schedule"}, "onaydan hemen sonra"},
		{"no audience", "unspecified", ``, nil, ``},
	}
	general := map[string]string{} // message by case
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var parts []string
			for _, reason := range c.reasons {
				parts = append(parts, fmt.Sprintf(`{"text": "part <%s>", "reason": %[1]q}`, reason))
			}
			contentAsked := false
			got := newAPI(t, fakeLLM{contentAsked: &contentAsked, rule: `{
				"audience": "` + c.audience + `",
				"criteria": [` + c.criteria + `],
				"channels": null,
				"unsupported": [` + strings.Join(parts, ",") + `]
			}`}).prepare(t, exampleRequest)

			if got.Status != "stopped" || got.Message == "" {
				t.Errorf("got status %q and message %q, want stopped with a message", got.Status, got.Message)
			}
			if got.Preview != nil || got.Content != nil || contentAsked {
				t.Errorf("got preview %+v, content %+v, content asked from the LLM: %v, want none",
					got.Preview, got.Content, contentAsked)
			}
			if len(got.Unsupported) != len(c.reasons) {
				t.Fatalf("got unsupported parts %+v, want one for each of %v", got.Unsupported, c.reasons)
			}
			explained := map[string]string{"": "no message"}
			for i, part := range got.Unsupported {
				if want := "part <" + c.reasons[i] + ">"; part.Text != want {
					t.Errorf("part %d: got text %q, want %q", i+1, part.Text, want)
				}
				if other, repeated := explained[part.Message]; repeated {
					t.Errorf("reason %s: message %q is the same as for %s", c.reasons[i], part.Message, other)
				}
				explained[part.Message] = c.reasons[i]
				if !strings.Contains(part.Message, c.explains) {
					t.Errorf("reason %s: message %q does not say %q", c.reasons[i], part.Message, c.explains)
				}
			}
			general[c.name] = got.Message
		})
	}
	if general["no audience"] == general["nothing but an unsupported criterion"] {
		t.Errorf("a missing audience is explained like an unsupported part: %q", general["no audience"])
	}
}

// LLM-4: PostgreSQL cannot store a NUL character, but the campaign must not hang because of it.
func TestNULFromTheLLMEndsThePreparation(t *testing.T) {
	got := newAPI(t, fakeLLM{rule: `{
		"audience": "filtered",
		"criteria": [],
		"channels": null,
		"unsupported": [{"text": "Çok\u0000 harcayan", "reason": "vague"}]
	}`}).prepare(t, exampleRequest)
	if got.Status != "stopped" && got.Status != "failed" {
		t.Errorf("got status %q, want stopped or failed", got.Status)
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
		{"rule has an unknown reason", fakeLLM{rule: strings.Replace(validRule, `"unsupported": []`,
			`"unsupported": [{"text": "30 yaşından küçük", "reason": "age"}]`, 1)}, false},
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
		if status := api.edit(t, id, change{"version": 1, "salutation": "Merhaba"}, nil); status != http.StatusNotFound {
			t.Errorf("edit %s: got %d, want 404", id, status)
		}
		if status := api.prepareAgain(t, id, 1, nil); status != http.StatusNotFound {
			t.Errorf("prepare %s: got %d, want 404", id, status)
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

// KIT-9: the list shows how many people a campaign reaches as soon as that is known. Before that the
// number is null, which is not the same as nobody.
func TestListShowsTheAudience(t *testing.T) {
	validRule, unavailable := step{answer: istanbulRule}, step{err: errors.New("LLM is unavailable")}
	cases := []struct {
		name    string
		llm     app.LLM
		request string
		users   bool
		status  string
		want    any // JSON numbers are float64
	}{
		{"draft", llm.Mock{}, exampleRequest, true, "draft", 3.0},
		{"draft for nobody", llm.Mock{}, exampleRequest, false, "draft", 0.0},
		{"content call fails", &scriptedLLM{rules: []step{validRule}, contents: []step{unavailable}}, exampleRequest, true, "failed", 3.0},
		{"rule call fails", &scriptedLLM{rules: []step{unavailable}}, exampleRequest, true, "failed", nil},
		{"stopped by an unsupported part", llm.Mock{}, "Çok harcayan kullanıcılara %20 indirim gönder.", true, "stopped", nil},
		{"stopped without an audience", llm.Mock{}, "SMS ile %20 indirim duyurusu gönder.", true, "stopped", nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			api := newAPI(t, c.llm)
			if c.users {
				api.insertIstanbulUsersWithCart(t)
			}
			api.prepare(t, c.request)
			api.expectInList(t, c.status, c.want)
		})
	}

	t.Run("while preparing", func(t *testing.T) {
		gate, writing := make(chan struct{}), make(chan struct{})
		api := newAPI(t, &scriptedLLM{
			rules: []step{{answer: istanbulRule, write: func(ctx context.Context, _ func(domain.Content)) error {
				return wait(ctx, gate)
			}}},
			contents: []step{{content: texts("%30", "geçerli"), write: func(ctx context.Context, _ func(domain.Content)) error {
				close(writing)
				return wait(ctx, gate)
			}}},
		})
		api.insertIstanbulUsersWithCart(t)
		api.create(t, exampleRequest, nil)
		api.expectInList(t, "preparing", nil)
		pass(t, gate)
		select {
		case <-writing:
		case <-time.After(20 * time.Second):
			t.Fatal("the content was not asked for")
		}
		api.expectInList(t, "preparing", 3.0)
		pass(t, gate)
	})
}

// expectInList checks the only campaign in the list. The field must be there even if it is null.
func (a api) expectInList(t *testing.T, status string, audience any) {
	t.Helper()
	var list []map[string]any
	a.get(t, "/api/campaigns", &list)
	if len(list) != 1 {
		t.Fatalf("got %d campaigns, want 1", len(list))
	}
	total, exists := list[0]["audience_total"]
	if list[0]["status"] != status || !exists || total != audience {
		t.Errorf("got %v, want status %s and audience_total %v", list[0], status, audience)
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
	ID      string `json:"id"`
	Request string `json:"request"`
	Status  string `json:"status"`
	Message string `json:"message"`
	Version int    `json:"version"`
	// CanPrepare offers to regenerate or retry.
	CanPrepare bool     `json:"can_prepare"`
	Blockers   []string `json:"blockers"`
	Warnings   []struct {
		ID      string `json:"id"`
		Message string `json:"message"`
	} `json:"warnings"`
	// Unsupported is never null, the page reads its length.
	Unsupported []struct {
		Text    string `json:"text"`
		Message string `json:"message"`
	} `json:"unsupported"`
	Preview *struct {
		Description []string `json:"description"`
		Channels    []string `json:"channels"`
		Audience    audience `json:"audience"`
	} `json:"preview"`
	Content *struct {
		Salutation string `json:"salutation"`
		Messages   []struct {
			Channel   string `json:"channel"`
			Subject   string `json:"subject"`
			Body      string `json:"body"`
			MaxLength int    `json:"max_length"`
		} `json:"messages"`
	} `json:"content"`
}

func (c campaign) warningIDs() []string {
	var ids []string
	for _, warning := range c.Warnings {
		ids = append(ids, warning.ID)
	}
	return ids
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
	return newAPIWithMetrics(t, prometheus.NewRegistry(), model, now)
}

// newAPIWithMetrics gets the registry that the LLM reports to.
func newAPIWithMetrics(t *testing.T, registry *prometheus.Registry, model app.LLM, now func() time.Time) api {
	t.Helper()
	pool := postgrestest.New(t)
	campaigns := app.NewCampaigns(postgres.NewStore(pool), model, now)
	server := httptest.NewServer(httpapi.NewHandler(campaigns, pool.Ping, registry))
	t.Cleanup(func() {
		campaigns.Stop() // a failed test can leave a preparation behind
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
	created.expectArrays(t)
	prepared.expectArrays(t)
	return prepared
}

// expectArrays checks the lists that the page reads without looking for null.
func (c campaign) expectArrays(t *testing.T) {
	t.Helper()
	if c.Unsupported == nil || c.Blockers == nil || c.Warnings == nil || c.Preview != nil && c.Preview.Channels == nil {
		t.Errorf("a list is null or missing, the page expects an array: %+v", c)
	}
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

// fakeLLM stands for a real LLM: it has no examples. It answers a correction like the first call.
type fakeLLM struct {
	rule       string
	ruleErr    error
	messages   []domain.Message
	contentErr error
	// contentAsked is set to true when the content is requested, unless it is nil.
	contentAsked *bool
}

func (fakeLLM) Name() string       { return "fake" }
func (fakeLLM) Examples() []string { return nil }

func (f fakeLLM) GenerateRule(context.Context, string, *app.Correction) ([]byte, error) {
	return []byte(f.rule), f.ruleErr
}

func (f fakeLLM) GenerateContent(context.Context, string, []domain.Channel, *app.Correction, func(domain.Content)) (domain.Content, string, error) {
	if f.contentAsked != nil {
		*f.contentAsked = true
	}
	return domain.Content{Salutation: "Değerli müşterimiz", Messages: f.messages}, "", f.contentErr
}
