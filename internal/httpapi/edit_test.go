package httpapi_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/prometheus/client_golang/prometheus"

	"smart-campaign-composer/internal/app"
	"smart-campaign-composer/internal/domain"
	"smart-campaign-composer/internal/llm"
	"smart-campaign-composer/internal/mockprovider"
	"smart-campaign-composer/internal/postgres"
	"smart-campaign-composer/internal/provider"
)

// ICR-5, ICR-10, K-035: only what is sent changes, and every change needs a new approval.
func TestEditChangesOnlyWhatIsSent(t *testing.T) {
	api := newAPI(t, llm.Mock{})
	api.insertIstanbulUsersWithCart(t)
	original := api.prepare(t, exampleRequest)
	sms, email := original.Content.Messages[0], original.Content.Messages[1]

	cases := []struct {
		name  string
		patch change
		// apply makes the same change to the expected campaign. It is nil if nothing changes.
		apply func(*campaign)
	}{
		{"salutation", change{"salutation": "Sevgili dost"}, func(c *campaign) { c.Content.Salutation = "Sevgili dost" }},
		{"SMS", change{"messages": []change{{"channel": "sms", "body": "<b>%30</b> indirim"}}},
			func(c *campaign) { c.Content.Messages[0].Body = "<b>%30</b> indirim" }},
		{"subject", change{"messages": []change{{"channel": "email", "subject": "%30 senin", "body": email.Body}}},
			func(c *campaign) { c.Content.Messages[1].Subject = "%30 senin" }},
		// PostgreSQL cannot store a NUL character.
		{"NUL character", change{"salutation": "Sevgili\x00 dost"}, func(c *campaign) { c.Content.Salutation = "Sevgili dost" }},
		{"nothing", change{}, nil},
		{"everything as it was", change{
			"salutation": original.Content.Salutation,
			"messages": []change{
				{"channel": "sms", "body": sms.Body},
				{"channel": "email", "subject": email.Subject, "body": email.Body},
			},
			"channels": []string{"email", "sms"},
		}, nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			before := api.prepare(t, exampleRequest)
			c.patch["version"] = before.Version
			var edited campaign
			if status := api.edit(t, before.ID, c.patch, &edited); status != http.StatusOK {
				t.Fatalf("got %d, want 200", status)
			}
			if saved := api.read(t, before.ID); !reflect.DeepEqual(edited, saved) {
				t.Errorf("the answer is %+v, but saved is %+v", edited, saved)
			}
			if (edited.Version > before.Version) != (c.apply != nil) {
				t.Errorf("got version %d after %d, want a new one: %v", edited.Version, before.Version, c.apply != nil)
			}
			if c.apply != nil {
				c.apply(&before)
			}
			before.Version = edited.Version // checked above
			if !reflect.DeepEqual(edited, before) {
				t.Errorf("got %+v, want %+v", edited, before)
			}
		})
	}
}

// ICR-4, ICR-10, ICR-12: a text that is too long is kept, so that the marketer can shorten it.
func TestTooLongTextBlocksUntilShortened(t *testing.T) {
	api := newAPI(t, llm.Mock{})
	api.insertIstanbulUsersWithCart(t)
	draft := api.prepare(t, exampleRequest)

	// The salutation takes 10 characters, " %30" takes 4.
	texts := func(smsLetters, subjectLetters int) change {
		return change{
			"salutation": "Sayın üye!",
			"messages": []change{
				{"channel": "sms", "body": "{{first_name}} %30" + strings.Repeat("ş", smsLetters)},
				{"channel": "email", "subject": "{{first_name}} %30" + strings.Repeat("ş", subjectLetters), "body": "Merhaba"},
			},
		}
	}
	long := api.mustEdit(t, draft, texts(146+23, 66+17))
	if got := long.Content.Messages[0].Body; !strings.HasSuffix(got, strings.Repeat("ş", 146+23)) {
		t.Errorf("the long text was not kept: %q", got)
	}
	if len(long.Blockers) != 2 || !containsNumber(long.Blockers[0], 23) || !containsNumber(long.Blockers[1], 17) {
		t.Errorf("got blockers %q, want 23 characters too many in the SMS and 17 in the subject", long.Blockers)
	}
	api.refuseApproval(t, draft.ID, long.Version)

	short := api.mustEdit(t, long, texts(146, 66))
	if len(short.Blockers) != 0 {
		t.Errorf("got blockers %q at the limit, want none", short.Blockers)
	}
	if status := api.approve(t, draft.ID, short.Version, nil); status != http.StatusOK {
		t.Errorf("approve: got %d, want 200", status)
	}
}

// ICR-6, ICR-8, K-018, K-037, K-043: the same percentage blocks when the LLM wrote it, and only
// warns when the marketer did.
func TestWrongPercentage(t *testing.T) {
	api := newAPI(t, fakeLLM{rule: istanbulRule, messages: []domain.Message{
		{Channel: domain.SMS, Body: "%50 indirim"},
		{Channel: domain.Email, Subject: "%50 indirim", Body: "Merhaba"},
	}})
	api.insertIstanbulUsersWithCart(t)
	draft := api.prepare(t, exampleRequest)
	if draft.Status != "draft" || len(draft.Blockers) != 2 || len(draft.Warnings) != 0 {
		t.Fatalf("got status %q, blockers %q and warnings %+v, want a draft blocked for both channels",
			draft.Status, draft.Blockers, draft.Warnings)
	}
	api.refuseApproval(t, draft.ID, draft.Version)

	// Saving without a change is not a decision of the marketer.
	same := api.mustEdit(t, draft, change{"messages": []change{
		{"channel": "sms", "body": "%50 indirim"},
		{"channel": "email", "subject": "%50 indirim", "body": "Merhaba"},
	}})
	if len(same.Blockers) != 2 {
		t.Errorf("after saving the same texts: got blockers %q, want both", same.Blockers)
	}

	one := api.mustEdit(t, same, change{"messages": []change{{"channel": "sms", "body": "Yalnızca bugün %50 indirim"}}})
	if len(one.Blockers) != 1 || len(one.Warnings) != 1 {
		t.Fatalf("after editing the SMS: got blockers %q and warnings %+v, want one of each", one.Blockers, one.Warnings)
	}
	api.refuseApproval(t, draft.ID, one.Version, one.warningIDs()...)

	both := api.mustEdit(t, one, change{"messages": []change{{"channel": "email", "subject": "%50 indirim", "body": "Merhaba!"}}})
	ids := both.warningIDs()
	if len(both.Blockers) != 0 || len(ids) != 2 || ids[0] == ids[1] || both.Warnings[0].Message == "" {
		t.Fatalf("after editing both: got blockers %q and warnings %+v, want two different warnings", both.Blockers, both.Warnings)
	}
	api.refuseApproval(t, draft.ID, both.Version)
	api.refuseApproval(t, draft.ID, both.Version, ids[0])
	api.refuseApproval(t, draft.ID, both.Version, ids[1], "something else")
	if got := api.read(t, draft.ID).Version; got != both.Version {
		t.Errorf("got version %d after refused approvals, want still %d", got, both.Version)
	}
	if status := api.approveAccepting(t, draft.ID, both.Version, ids, nil); status != http.StatusOK {
		t.Errorf("with both accepted: got %d, want 200", status)
	}
}

// KAN-2, KIT-9, ONY-6, K-020.
func TestChannelsCanBeTurnedOffAndOn(t *testing.T) {
	api := newAPI(t, llm.Mock{})
	api.insertIstanbulUsersWithCart(t)
	current := api.prepare(t, exampleRequest)
	current = api.mustEdit(t, current, change{"messages": []change{{"channel": "sms", "body": "%30 indirim" + strings.Repeat("!", 160)}}})

	steps := []struct {
		channels []string
		audience audience
		blocked  bool
	}{
		{[]string{"email"}, audience{Total: 2, Email: 2}, false}, // the long SMS is not sent
		{[]string{}, audience{}, true},
		{[]string{"sms"}, audience{Total: 2, SMS: 2}, true},
		{[]string{"sms", "email"}, audience{Total: 3, SMS: 2, Email: 2}, true},
		{[]string{"email"}, audience{Total: 2, Email: 2}, false},
	}
	for _, step := range steps {
		next := api.mustEdit(t, current, change{"channels": step.channels})
		if next.Version <= current.Version {
			t.Errorf("%v: got version %d after %d, want a new one", step.channels, next.Version, current.Version)
		}
		if !slices.Equal(next.Preview.Channels, step.channels) || next.Preview.Audience != step.audience {
			t.Errorf("got channels %v with %+v, want %v with %+v",
				next.Preview.Channels, next.Preview.Audience, step.channels, step.audience)
		}
		if (len(next.Blockers) > 0) != step.blocked {
			t.Errorf("%v: got blockers %q, want blocked: %v", step.channels, next.Blockers, step.blocked)
		}
		if !reflect.DeepEqual(next.Content, current.Content) {
			t.Errorf("%v: the content changed to %+v", step.channels, next.Content)
		}
		if step.blocked {
			api.refuseApproval(t, next.ID, next.Version)
		}
		current = next
	}

	if status := api.approve(t, current.ID, current.Version, nil); status != http.StatusOK {
		t.Fatalf("approve: got %d, want 200", status)
	}
	want := []string{"email 1@example.com", "email 3@example.com"}
	if got := api.messages(t, current.ID); !slices.Equal(got, want) {
		t.Errorf("got messages %q, want %q", got, want)
	}
}

// KAN-2, K-020: a channel that the request does not ask for has no content.
func TestChannelWithoutContentCannotBeAdded(t *testing.T) {
	api := newAPI(t, llm.Mock{})
	draft := api.prepare(t, "Son 3 ayda en az 1.000 TL harcayan kullanıcılara sadece SMS ile %15 indirim duyurusu gönder.")
	for name, patch := range map[string]change{
		"selected":        {"channels": []string{"sms", "email"}},
		"written":         {"messages": []change{{"channel": "email", "subject": "%15", "body": "%15"}}},
		"unknown channel": {"channels": []string{"sms", "fax"}},
	} {
		patch["version"] = draft.Version
		patch["salutation"] = "Sevgili dost" // valid, but it must not be saved alone
		var body struct{ Error string }
		if status := api.edit(t, draft.ID, patch, &body); status != http.StatusBadRequest || body.Error == "" {
			t.Errorf("%s: got %d with error %q, want 400 with an error", name, status, body.Error)
		}
		if got := api.read(t, draft.ID); !reflect.DeepEqual(got, draft) {
			t.Errorf("%s: the draft changed to %+v, want %+v", name, got, draft)
		}
	}
}

// ONY-2, K-035: the second tab still shows the version before the edit of the first one.
func TestSecondTabCannotOverwriteTheFirst(t *testing.T) {
	api := newAPI(t, llm.Mock{})
	api.insertIstanbulUsersWithCart(t)
	opened := api.prepare(t, exampleRequest)
	first := api.mustEdit(t, opened, change{"salutation": "Birinci sekme"})

	for name, patch := range map[string]change{
		"same field":  {"salutation": "İkinci sekme"},
		"other field": {"channels": []string{"email"}},
		"no change":   {},
	} {
		patch["version"] = opened.Version
		var body struct{ Error string }
		if status := api.edit(t, opened.ID, patch, &body); status != http.StatusConflict || body.Error == "" {
			t.Errorf("%s: got %d with error %q, want 409 with an error", name, status, body.Error)
		}
	}
	api.refuseApproval(t, opened.ID, opened.Version)
	if got := api.read(t, opened.ID); !reflect.DeepEqual(got, first) {
		t.Errorf("got %+v, want still the edit of the first tab %+v", got, first)
	}
	api.mustEdit(t, first, change{"salutation": "İkinci sekme"})
}

// K-035. The first round only opens the database connections, the later ones really overlap.
func TestConcurrentEditsDoNotOverwriteEachOther(t *testing.T) {
	api := newAPI(t, llm.Mock{})
	draft := api.prepare(t, exampleRequest)
	for round := range 10 {
		var mu sync.Mutex
		var saved []string
		var edits sync.WaitGroup
		for i := range 10 {
			edits.Go(func() {
				salutation := fmt.Sprintf("Sekme %d-%d", round, i)
				_, err := api.campaigns.Edit(t.Context(), draft.ID, draft.Version, app.Edit{Salutation: &salutation})
				if err == nil {
					mu.Lock()
					saved = append(saved, salutation)
					mu.Unlock()
				} else if !errors.Is(err, app.ErrStaleVersion) {
					t.Errorf("got error %v, want a stale version", err)
				}
			})
		}
		edits.Wait()
		draft = api.read(t, draft.ID)
		if got := draft.Content.Salutation; len(saved) != 1 || got != saved[0] {
			t.Fatalf("%q were told that they are saved, and %q is; want exactly that one", saved, got)
		}
	}
}

// ONY-2, K-036: what is approved is what the marketer has seen.
func TestEditAndApprovalOfTheSameVersion(t *testing.T) {
	api := newAPI(t, llm.Mock{})
	api.insertIstanbulUsersWithCart(t)
	for range 10 {
		draft := api.prepare(t, exampleRequest)
		salutation := "Sevgili dost"
		var editErr, approveErr error
		var both sync.WaitGroup
		both.Go(func() {
			_, editErr = api.campaigns.Edit(t.Context(), draft.ID, draft.Version, app.Edit{Salutation: &salutation})
		})
		both.Go(func() {
			_, approveErr = api.campaigns.Approve(t.Context(), draft.ID, draft.Version, nil)
		})
		both.Wait()

		got, queued := api.read(t, draft.ID), len(api.messages(t, draft.ID))
		switch {
		case editErr == nil && errors.Is(approveErr, app.ErrStaleVersion):
			if got.Status != "draft" || got.Content.Salutation != salutation || queued != 0 {
				t.Errorf("the edit won: got %+v and %d messages, want the edited draft and none", got, queued)
			}
		case approveErr == nil && errors.Is(editErr, app.ErrNotDraft):
			if got.Status != "approved" || got.Content.Salutation != draft.Content.Salutation || queued != len(permitted) {
				t.Errorf("the approval won: got %+v and %d messages, want the original content and %d", got, queued, len(permitted))
			}
		default:
			t.Errorf("edit: %v, approval: %v, want exactly one to win", editErr, approveErr)
		}
	}
}

// ONY-4, architecture section 5.
func TestOnlyDraftsCanBeEdited(t *testing.T) {
	api := newAPI(t, llm.Mock{})
	api.insertIstanbulUsersWithCart(t)
	draft := api.prepare(t, exampleRequest)
	for status, reason := range map[string]any{"preparing": nil, "stopped": "mock_limit", "failed": "internal", "approved": nil} {
		// Everything else is ready, so only the status can be the reason to refuse.
		api.exec(t, `UPDATE campaigns SET status = $1, reason = $2`, status, reason)
		var body struct{ Error string }
		patch := change{"version": draft.Version, "salutation": "Sevgili dost", "channels": []string{"sms"}}
		if got := api.edit(t, draft.ID, patch, &body); got != http.StatusConflict || body.Error == "" {
			t.Errorf("%s: got %d with error %q, want 409 with an error", status, got, body.Error)
		}
		got := api.read(t, draft.ID)
		if !reflect.DeepEqual(got.Content, draft.Content) || !reflect.DeepEqual(got.Preview, draft.Preview) {
			t.Errorf("%s: the campaign changed to %+v", status, got)
		}
	}
}

// ICR-2, ICR-4, ICR-5, K-038: what the provider gets after an edit, for every kind of name.
func TestEditedContentReachesTheProviderWithinTheLimit(t *testing.T) {
	api := newAPI(t, llm.Mock{})
	api.insertIstanbulUsersWithCart(t)
	longName := strings.Repeat("ş", 70)
	api.exec(t, `UPDATE users SET first_name = $1 WHERE email = '1@example.com'`, longName)
	api.exec(t, `UPDATE users SET first_name = '<b>Ali</b>' WHERE email = '2@example.com'`)
	api.exec(t, `UPDATE users SET first_name = '  ' WHERE email = '3@example.com'`)
	draft := api.prepare(t, exampleRequest)
	end := strings.Repeat("!", 90)
	edited := api.mustEdit(t, draft, change{
		"salutation": "Sevgili dost",
		"messages": []change{
			{"channel": "sms", "body": "{{first_name}} %30" + end},
			{"channel": "email", "subject": "{{first_name}}, %30 indirim", "body": "Merhaba {{first_name}}"},
		},
	})
	if status := api.approve(t, draft.ID, edited.Version, nil); status != http.StatusOK {
		t.Fatalf("approve: got %d, want 200", status)
	}

	server := httptest.NewServer(api.newProvider(t, mockprovider.Faults{}))
	defer server.Close()
	stopWorker := startWorker(postgres.NewStore(api.pool), provider.NewClient(server.URL, prometheus.NewRegistry()))
	api.waitUntilFinished(t, draft.ID)
	stopWorker()

	rows, err := api.pool.Query(t.Context(), `SELECT concat_ws('|', recipient, subject, body) FROM provider_messages`)
	if err != nil {
		t.Fatal(err)
	}
	got, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(got)
	want := []string{
		"+905550000001||Sevgili dost %30" + end,
		"+905550000002||<b>Ali</b> %30" + end,
		"1@example.com|Sevgili dost, %30 indirim|Merhaba Sevgili dost",
		"3@example.com|Sevgili dost, %30 indirim|Merhaba Sevgili dost",
	}
	if !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}

// change is the JSON body of an edit, or a part of it.
type change map[string]any

func (a api) edit(t *testing.T, id string, patch change, body any) int {
	t.Helper()
	payload, err := json.Marshal(patch)
	if err != nil {
		t.Fatal(err)
	}
	request, err := http.NewRequest(http.MethodPatch, a.url+"/api/campaigns/"+id, bytes.NewReader(payload))
	if err != nil {
		t.Fatal(err)
	}
	response, err := http.DefaultClient.Do(request)
	return decode(t, response, err, body)
}

// mustEdit changes the given version of the campaign and returns the new one.
func (a api) mustEdit(t *testing.T, current campaign, patch change) campaign {
	t.Helper()
	patch["version"] = current.Version
	var edited campaign
	if status := a.edit(t, current.ID, patch, &edited); status != http.StatusOK {
		t.Fatalf("edit: got %d, want 200", status)
	}
	edited.expectArrays(t)
	return edited
}

// containsNumber does not find 23 in 230.
func containsNumber(text string, number int) bool {
	return regexp.MustCompile(fmt.Sprintf(`\b%d\b`, number)).MatchString(text)
}
