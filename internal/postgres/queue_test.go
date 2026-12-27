package postgres_test

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"smart-campaign-composer/internal/app"
	"smart-campaign-composer/internal/domain"
	"smart-campaign-composer/internal/postgres"
	"smart-campaign-composer/internal/postgres/postgrestest"
)

// GON-1, GON-2, ONY-1.
func TestEachApprovedMessageIsHandedOutOnce(t *testing.T) {
	pool := postgrestest.New(t)
	store := postgres.NewStore(pool)
	// The preview of this draft shows nobody, so its approval is refused once there are users.
	draft := createDraft(t, store)
	insertUsers(t, pool, 100)
	if _, err := store.Approve(t.Context(), draft.ID, draft.Version, calculatedAt, noCheck); !errors.Is(err, app.ErrAudienceChanged) {
		t.Fatalf("got error %v, want %v", err, app.ErrAudienceChanged)
	}
	approved := approveCampaign(t, store)

	ctx, stop := context.WithTimeout(t.Context(), 30*time.Second)
	defer stop()
	var mu sync.Mutex
	handedOut := map[string]int{}
	var consumers sync.WaitGroup
	for range 4 {
		consumers.Go(func() {
			store.Consume(ctx, func(_ context.Context, m app.QueuedMessage) {
				mu.Lock()
				defer mu.Unlock()
				handedOut[m.ID]++
				if len(handedOut) == 200 {
					stop()
				}
			})
		})
	}
	consumers.Wait()

	rows, err := pool.Query(t.Context(), `SELECT id::text FROM messages WHERE campaign_id = $1`, approved)
	if err != nil {
		t.Fatal(err)
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	if len(ids) != 200 || len(handedOut) != 200 {
		t.Errorf("got %d messages and %d of them handed out, want 200 and only the approved ones", len(ids), len(handedOut))
	}
	for _, id := range ids {
		if handedOut[id] != 1 {
			t.Errorf("message %s was handed out %d times, want 1", id, handedOut[id])
		}
	}
}

// Architecture section 8: a stopping worker finishes the messages it has taken.
func TestConsumeFinishesTakenMessagesBeforeReturning(t *testing.T) {
	pool := postgrestest.New(t)
	store := postgres.NewStore(pool)
	insertUsers(t, pool, 500)
	approveCampaign(t, store)

	ctx, stop := context.WithCancel(t.Context())
	started, release, returned := make(chan struct{}, 1000), make(chan struct{}), make(chan struct{})
	var handled, interrupted atomic.Int64
	go func() {
		defer close(returned)
		store.Consume(ctx, func(ctx context.Context, _ app.QueuedMessage) {
			started <- struct{}{}
			<-release
			if ctx.Err() != nil {
				interrupted.Add(1)
			}
			handled.Add(1)
		})
	}()

	<-started
	stop()
	select {
	case <-returned:
		t.Error("returned while a message was being handled")
	case <-time.After(200 * time.Millisecond):
	}
	close(release)
	<-returned

	if got := interrupted.Load(); got != 0 {
		t.Errorf("%d messages were handled with an ended context, their requests would break", got)
	}
	var pending, sending int64
	err := pool.QueryRow(t.Context(), `SELECT count(*) FILTER (WHERE status = 'pending'),
		count(*) FILTER (WHERE status = 'sending') FROM messages`).Scan(&pending, &sending)
	if err != nil {
		t.Fatal(err)
	}
	if sending != handled.Load() || pending == 0 {
		t.Errorf("handled %d messages, %d are taken and %d still wait; want every taken one handled and the rest waiting",
			handled.Load(), sending, pending)
	}
}

// TKP-1, KAN-5, K-034: one attempt per message, with the message id as the idempotency key.
func TestFinalStatusOfEachMessage(t *testing.T) {
	pool := postgrestest.New(t)
	store := postgres.NewStore(pool)
	insertUsers(t, pool, 4)
	mustExec(t, pool, `UPDATE users SET email_consent = false`)
	id := approveCampaign(t, store)
	mustExec(t, pool, `UPDATE users SET sms_consent = false WHERE phone = '+905550000001'`)

	provider := fakeProvider{
		answers: map[string]app.Outcome{
			"+905550000002": app.OutcomeAccepted,
			"+905550000003": app.OutcomeRejected,
			"+905550000004": app.OutcomeUnknown,
		},
		keys: map[string]string{},
	}
	sender := app.NewSender(store, &provider)
	ctx, stop := context.WithTimeout(t.Context(), 30*time.Second)
	defer stop()
	var handled atomic.Int64
	store.Consume(ctx, func(ctx context.Context, m app.QueuedMessage) {
		_ = sender.Send(ctx, m)
		if handled.Add(1) == 4 {
			stop()
		}
	})

	want := map[string]string{
		"+905550000001": "skipped no_consent",
		"+905550000002": "sent",
		"+905550000003": "failed rejected",
		"+905550000004": "uncertain no_answer",
	}
	rows, err := pool.Query(t.Context(),
		`SELECT id::text, address, concat_ws(' ', status, reason) FROM messages WHERE campaign_id = $1`, id)
	if err != nil {
		t.Fatal(err)
	}
	var messageID, address, got string
	_, err = pgx.ForEachRow(rows, []any{&messageID, &address, &got}, func() error {
		if got != want[address] {
			t.Errorf("%s: got %q, want %q", address, got, want[address])
		}
		if _, permitted := provider.answers[address]; !permitted {
			messageID = "" // nothing may be sent
		}
		if provider.keys[address] != messageID {
			t.Errorf("%s: got requests with key %q, want %q", address, provider.keys[address], messageID)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// fakeProvider answers by address and remembers the keys it got.
type fakeProvider struct {
	answers map[string]app.Outcome
	mu      sync.Mutex
	keys    map[string]string
}

func (p *fakeProvider) Send(_ context.Context, d app.Delivery) (app.Outcome, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.keys[d.Address] += d.Key // a second request would show
	outcome := p.answers[d.Address]
	if outcome == app.OutcomeAccepted {
		return outcome, nil
	}
	return outcome, errors.New("not accepted")
}

// insertUsers adds users in İzmir with both consents and the phones +905550000001 and up.
func insertUsers(t *testing.T, pool *pgxpool.Pool, count int) {
	t.Helper()
	for n := 1; n <= count; n++ {
		if err := insertUser(t, pool, pgx.NamedArgs{
			"phone": fmt.Sprintf("+90555%07d", n), "email": fmt.Sprintf("%d@example.com", n),
		}); err != nil {
			t.Fatal(err)
		}
	}
}

func noCheck(app.Campaign) error { return nil }

func approveCampaign(t *testing.T, store *postgres.Store) (id string) {
	t.Helper()
	draft := createDraft(t, store)
	if _, err := store.Approve(t.Context(), draft.ID, draft.Version, calculatedAt, noCheck); err != nil {
		t.Fatal(err)
	}
	return draft.ID
}

// createDraft prepares a campaign for everyone in İzmir on both channels.
func createDraft(t *testing.T, store *postgres.Store) app.Campaign {
	t.Helper()
	rule, err := domain.ParseRule([]byte(`{
		"audience": "filtered",
		"criteria": [{"type": "city", "op": "in", "values": ["İzmir"]}],
		"channels": null,
		"unsupported": []
	}`))
	if err != nil {
		t.Fatal(err)
	}
	campaign, err := store.CreateCampaign(t.Context(), "request", "test")
	if err != nil {
		t.Fatal(err)
	}
	if err := store.SavePreview(t.Context(), campaign.ID, rule, calculatedAt); err != nil {
		t.Fatal(err)
	}
	if err := store.SaveContent(t.Context(), campaign.ID, domain.Content{
		Salutation: "Değerli müşterimiz",
		Messages: []domain.Message{
			{Channel: domain.SMS, Body: "Merhaba"},
			{Channel: domain.Email, Subject: "Merhaba", Body: "Merhaba"},
		},
	}); err != nil {
		t.Fatal(err)
	}
	if campaign, err = store.Campaign(t.Context(), campaign.ID); err != nil {
		t.Fatal(err)
	}
	return campaign
}
