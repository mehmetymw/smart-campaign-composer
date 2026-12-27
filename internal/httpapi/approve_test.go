package httpapi_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"smart-campaign-composer/internal/app"
	"smart-campaign-composer/internal/llm"
)

// permitted lists the messages insertIstanbulUsersWithCart allows: both, only SMS, only e-mail, none.
var permitted = []string{
	"email 1@example.com", "email 3@example.com",
	"sms +905550000001", "sms +905550000002",
}

// ONY-1, KAN-3, KAN-5, K-034.
func TestApprovalQueuesEveryPermittedMessage(t *testing.T) {
	api := newAPI(t, llm.Mock{})
	api.insertIstanbulUsersWithCart(t)
	api.exec(t, `UPDATE users SET first_name = 'Ayşe' WHERE email = '1@example.com'`)

	draft := api.prepare(t, exampleRequest)
	if got := api.messages(t, draft.ID); len(got) != 0 {
		t.Errorf("queued before approval: %q", got)
	}

	var approved campaign
	if status := api.approve(t, draft.ID, draft.Version, &approved); status != http.StatusOK || approved.Status != "approved" {
		t.Fatalf("got %d with status %q, want 200 and approved", status, approved.Status)
	}
	// Name and address are copies, a later change does not reach them.
	api.exec(t, `UPDATE users SET first_name = 'New', phone = '+905559999999', email = 'new@example.com' WHERE first_name = 'Ayşe'`)
	want := []string{
		"email 1@example.com Ayşe", "email 3@example.com",
		"sms +905550000001 Ayşe", "sms +905550000002",
	}
	if got := api.messages(t, draft.ID); !slices.Equal(got, want) {
		t.Errorf("got messages %q, want %q", got, want)
	}
}

// ONY-4, ONY-5.
func TestRepeatedApprovalStartsOnce(t *testing.T) {
	api := newAPI(t, llm.Mock{})
	api.insertIstanbulUsersWithCart(t)
	draft := api.prepare(t, exampleRequest)

	var approvals sync.WaitGroup
	for range 20 {
		approvals.Go(func() {
			got, err := api.campaigns.Approve(t.Context(), draft.ID, draft.Version, nil)
			if err != nil || got.Status != app.Approved {
				t.Errorf("got status %q and error %v, want the running campaign", got.Status, err)
			}
		})
	}
	approvals.Wait()

	// Nobody would match the rule any more, but the audience is already fixed.
	api.exec(t, `INSERT INTO orders (user_id, amount_kurus, occurred_at) SELECT id, 10000, now() FROM users`)
	var again campaign
	if status := api.approve(t, draft.ID, draft.Version, &again); status != http.StatusOK || again.Status != "approved" {
		t.Errorf("later approval: got %d with status %q, want 200 and approved", status, again.Status)
	}
	if got := api.messages(t, draft.ID); !slices.Equal(got, permitted) {
		t.Errorf("got messages %q, want %q", got, permitted)
	}
}

// ONY-2, ONY-3. The preview shows 3 people, 2 SMS and 2 e-mails.
func TestChangedCountsNeedNewApproval(t *testing.T) {
	cases := []struct {
		name  string
		sql   string
		later time.Duration
		want  audience
	}{
		{"someone bought", `INSERT INTO orders (user_id, amount_kurus, occurred_at)
			SELECT id, 10000, now() FROM users WHERE email = '1@example.com'`, 0, audience{Total: 2, SMS: 1, Email: 1}},
		{"only the SMS count changed", `UPDATE users SET sms_consent = false WHERE email = '1@example.com'`, 0, audience{Total: 3, SMS: 1, Email: 2}},
		{"only the e-mail count changed", `UPDATE users SET email_consent = false WHERE email = '1@example.com'`, 0, audience{Total: 3, SMS: 2, Email: 1}},
		{"only time passed", ``, 2 * day, audience{Total: 2, SMS: 1, Email: 2}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var passed atomic.Int64
			api := newAPIWithClock(t, llm.Mock{}, func() time.Time { return time.Now().Add(time.Duration(passed.Load())) })
			api.insertIstanbulUsersWithCart(t)
			// In two days this cart is older than the 30 days of the request.
			api.exec(t, `UPDATE cart_events SET occurred_at = now() - interval '29 days'
				WHERE user_id = (SELECT id FROM users WHERE email = '2@example.com')`)
			draft := api.prepare(t, exampleRequest)

			api.exec(t, c.sql)
			passed.Store(int64(c.later))
			api.refuseApproval(t, draft.ID, draft.Version)

			updated := api.read(t, draft.ID)
			if updated.Status != "draft" || updated.Version <= draft.Version || updated.Preview.Audience != c.want {
				t.Fatalf("got status %q, version %d and audience %+v, want a draft newer than version %d with %+v",
					updated.Status, updated.Version, updated.Preview.Audience, draft.Version, c.want)
			}
			api.refuseApproval(t, draft.ID, draft.Version)

			if status := api.approve(t, draft.ID, updated.Version, nil); status != http.StatusOK {
				t.Fatalf("approving the new version: got %d, want 200", status)
			}
			if got := api.messages(t, draft.ID); len(got) != c.want.SMS+c.want.Email {
				t.Errorf("got messages %q, want %d SMS and %d e-mails", got, c.want.SMS, c.want.Email)
			}
			if status := api.approve(t, draft.ID, draft.Version, nil); status != http.StatusConflict {
				t.Errorf("old version of a running campaign: got %d, want 409", status)
			}
		})
	}
}

// K-028.
func TestOtherPeopleWithTheSameCountsAreApproved(t *testing.T) {
	api := newAPI(t, llm.Mock{})
	api.insertIstanbulUsersWithCart(t)
	draft := api.prepare(t, exampleRequest)

	// The first user takes the place of the fourth.
	api.exec(t, `UPDATE users SET sms_consent = NOT sms_consent, email_consent = NOT email_consent
		WHERE email IN ('1@example.com', '4@example.com')`)
	if status := api.approve(t, draft.ID, draft.Version, nil); status != http.StatusOK {
		t.Fatalf("got %d, want 200", status)
	}
	want := []string{
		"email 3@example.com", "email 4@example.com",
		"sms +905550000002", "sms +905550000004",
	}
	if got := api.messages(t, draft.ID); !slices.Equal(got, want) {
		t.Errorf("got messages %q, want the people at approval time %q", got, want)
	}
}

// ONY-6 and architecture section 7.
func TestBlockedDraftCannotBeApproved(t *testing.T) {
	cases := []struct{ name, beforePreview, afterPreview string }{
		{"nobody to send to", `DELETE FROM cart_events`, ``},
		{"no channel selected", ``, `UPDATE campaigns SET channels = '{}'`},
		{"content of a channel is missing", ``, `DELETE FROM campaign_contents WHERE channel = 'sms'`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			api := newAPI(t, llm.Mock{})
			api.insertIstanbulUsersWithCart(t)
			api.exec(t, c.beforePreview)
			id := api.prepare(t, exampleRequest).ID
			api.exec(t, c.afterPreview)

			draft := api.read(t, id)
			if draft.Status != "draft" || len(draft.Blockers) == 0 {
				t.Errorf("got status %q and blockers %q, want a draft with a blocker", draft.Status, draft.Blockers)
			}
			api.refuseApproval(t, id, draft.Version)
			if got := api.read(t, id).Version; got != draft.Version {
				t.Errorf("got version %d, want still %d because nothing changed", got, draft.Version)
			}
		})
	}
}

// ONY-3 applies in both directions: a preview without recipients is not final.
func TestAudienceMayAppearAfterEmptyPreview(t *testing.T) {
	api := newAPI(t, llm.Mock{})
	draft := api.prepare(t, exampleRequest)
	api.insertIstanbulUsersWithCart(t)
	api.refuseApproval(t, draft.ID, draft.Version)

	updated := api.read(t, draft.ID)
	if want := (audience{Total: 3, SMS: 2, Email: 2}); updated.Preview.Audience != want || len(updated.Blockers) != 0 {
		t.Fatalf("got audience %+v and blockers %q, want %+v and no blocker", updated.Preview.Audience, updated.Blockers, want)
	}
	if status := api.approve(t, draft.ID, updated.Version, nil); status != http.StatusOK {
		t.Errorf("approving the new version: got %d, want 200", status)
	}
}

func TestOnlyDraftsCanBeApproved(t *testing.T) {
	api := newAPI(t, llm.Mock{})
	api.insertIstanbulUsersWithCart(t)
	draft := api.prepare(t, exampleRequest)
	for status, reason := range map[string]any{"preparing": nil, "stopped": "mock_limit", "failed": "internal"} {
		// Everything else is ready, so only the status can be the reason to refuse.
		api.exec(t, `UPDATE campaigns SET status = $1, reason = $2`, status, reason)
		t.Run(status, func(t *testing.T) { api.refuseApproval(t, draft.ID, draft.Version) })
	}
}

// GON-4.
func TestCampaignsWithTheSameContentBothSend(t *testing.T) {
	api := newAPI(t, llm.Mock{})
	api.insertIstanbulUsersWithCart(t)
	for _, name := range []string{"first", "second"} {
		draft := api.prepare(t, exampleRequest)
		if status := api.approve(t, draft.ID, draft.Version, nil); status != http.StatusOK {
			t.Errorf("%s campaign: got %d, want 200", name, status)
		}
		if got := api.messages(t, draft.ID); !slices.Equal(got, permitted) {
			t.Errorf("%s campaign: got messages %q, want %q", name, got, permitted)
		}
	}
}

const day = 24 * time.Hour

func (a api) approve(t *testing.T, id string, version int, body any) int {
	t.Helper()
	return a.approveAccepting(t, id, version, nil, body)
}

// approveAccepting approves with the ids of the accepted warnings.
func (a api) approveAccepting(t *testing.T, id string, version int, accepted []string, body any) int {
	t.Helper()
	payload, err := json.Marshal(map[string]any{"version": version, "accepted_warnings": accepted})
	if err != nil {
		t.Fatal(err)
	}
	response, err := http.Post(a.url+"/api/campaigns/"+id+"/approve", "application/json", bytes.NewReader(payload))
	return decode(t, response, err, body)
}

// refuseApproval expects a 409 with an explanation, and an empty queue.
func (a api) refuseApproval(t *testing.T, id string, version int, accepted ...string) {
	t.Helper()
	var body struct{ Error string }
	if status := a.approveAccepting(t, id, version, accepted, &body); status != http.StatusConflict || body.Error == "" {
		t.Errorf("approve: got %d with error %q, want 409 with an error", status, body.Error)
	}
	if got := a.messages(t, id); len(got) != 0 {
		t.Errorf("the refused approval left messages: %q", got)
	}
}

func (a api) read(t *testing.T, id string) campaign {
	t.Helper()
	var got campaign
	if status := a.get(t, "/api/campaigns/"+id, &got); status != http.StatusOK {
		t.Fatalf("read: got %d, want 200", status)
	}
	return got
}

// messages returns "channel address name" for each message of the campaign, sorted.
func (a api) messages(t *testing.T, campaignID string) []string {
	t.Helper()
	rows, err := a.pool.Query(t.Context(),
		`SELECT concat_ws(' ', channel, address, first_name) FROM messages WHERE campaign_id = $1`, campaignID)
	if err != nil {
		t.Fatal(err)
	}
	messages, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(messages)
	return messages
}

func (a api) exec(t *testing.T, sql string, args ...any) {
	t.Helper()
	if _, err := a.pool.Exec(t.Context(), sql, args...); err != nil {
		t.Fatal(err)
	}
}
