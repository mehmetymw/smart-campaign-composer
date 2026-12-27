package postgres_test

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"slices"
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

// Architecture section 8: a stopping worker finishes the messages it has taken and takes no others.
func TestConsumeFinishesTakenMessagesBeforeReturning(t *testing.T) {
	pool := postgrestest.New(t)
	store := postgres.NewStore(pool)
	insertUsers(t, pool, 500)
	approveCampaign(t, store)

	ctx, stop := context.WithCancel(t.Context())
	started, release, returned := make(chan struct{}, 1000), make(chan struct{}), make(chan struct{})
	var handled, uninformed atomic.Int64
	go func() {
		defer close(returned)
		store.Consume(ctx, func(ctx context.Context, _ app.QueuedMessage) {
			started <- struct{}{}
			<-release
			if ctx.Err() == nil {
				uninformed.Add(1)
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

	if got := uninformed.Load(); got != 0 {
		t.Errorf("%d messages were handled without learning about the shutdown", got)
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

// Architecture section 8: a shutdown while the queue is being read leaves no message behind in "sending".
func TestShutdownDuringClaimReturnsMessages(t *testing.T) {
	pool := postgrestest.New(t)
	insertUsers(t, pool, 3)
	approveCampaign(t, postgres.NewStore(pool))

	// The shutdown comes when the messages are marked as taken, but the worker does not know which.
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	config := pool.Config()
	config.ConnConfig.DialFunc = func(dialCtx context.Context, network, address string) (net.Conn, error) {
		conn, err := (&net.Dialer{}).DialContext(dialCtx, network, address)
		return &stoppedConn{Conn: conn, interrupted: make(chan struct{}, 10), stopNow: func() bool {
			if ctx.Err() != nil || count(t, pool, `SELECT count(*) FROM messages WHERE status = 'sending'`) == 0 {
				return false
			}
			stop()
			return true
		}}, err
	}
	workerPool, err := pgxpool.NewWithConfig(t.Context(), config)
	if err != nil {
		t.Fatal(err)
	}
	defer workerPool.Close()

	store, provider := postgres.NewStore(workerPool), &fakeProvider{}
	sender := app.NewSender(store, provider)
	store.Consume(ctx, func(ctx context.Context, m app.QueuedMessage) {
		if err := sender.Send(ctx, m); err != nil {
			t.Error(err)
		}
	})

	if len(provider.got) != 0 {
		t.Errorf("sent %+v after the shutdown, want nothing", provider.got)
	}
	if n := count(t, pool, `SELECT count(*) FROM messages
		WHERE status = 'pending' AND available_at <= now() AND attempts = 0`); n != 6 {
		t.Errorf("%d of 6 messages wait for the next worker without an attempt", n)
	}
}

// stoppedConn holds back an answer of the database when stopNow has stopped the worker. If that
// interrupts the query, the answer is lost.
type stoppedConn struct {
	net.Conn
	stopNow     func() bool
	stopped     bool
	interrupted chan struct{}
}

func (c *stoppedConn) Read(b []byte) (int, error) {
	n, err := c.Conn.Read(b)
	if err != nil || c.stopped || !c.stopNow() {
		return n, err
	}
	c.stopped = true
	select {
	case <-c.interrupted:
		return 0, os.ErrDeadlineExceeded
	case <-time.After(300 * time.Millisecond):
		return n, nil
	}
}

// SetDeadline is how pgx interrupts a query whose context has ended.
func (c *stoppedConn) SetDeadline(at time.Time) error {
	if !at.IsZero() && !at.After(time.Now()) {
		select {
		case c.interrupted <- struct{}{}:
		default:
		}
	}
	return c.Conn.SetDeadline(at)
}

// Architecture section 8, K-039.
func TestOnlyDueMessagesAreHandedOut(t *testing.T) {
	pool := postgrestest.New(t)
	store := postgres.NewStore(pool)
	insertUsers(t, pool, 5)
	mustExec(t, pool, `UPDATE users SET email_consent = false`)
	approveCampaign(t, store)
	messages := take(t, store)
	if len(messages) != 5 {
		t.Fatalf("got %d messages, want 5", len(messages))
	}

	// The first one stays claimed and the second one has a running attempt.
	attempt(t, store, messages[1].Claim)
	requeue(t, store, messages[2].Claim, false, time.Minute)
	requeue(t, store, messages[3].Claim, false, 0)
	letTimePass(t, pool, messages[4].ID)

	var got []string
	for _, m := range take(t, store) {
		got = append(got, m.ID)
	}
	slices.Sort(got)
	want := []string{messages[3].ID, messages[4].ID}
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("got %q, want the requeued message and the one whose claim ran out %q", got, want)
	}
}

// Architecture section 8: the claim lasts 60 seconds, again from the start of each attempt.
func TestAttemptRenewsTheClaim(t *testing.T) {
	pool, store, m := takeOne(t)
	const lasts = `SELECT count(*) FROM messages WHERE available_at - now() BETWEEN interval '50 seconds' AND interval '60 seconds'`
	if count(t, pool, lasts) != 1 {
		t.Error("the claim does not last 60 seconds")
	}
	mustExec(t, pool, `UPDATE messages SET available_at = now() + interval '5 seconds'`)
	attempt(t, store, m.Claim)
	if count(t, pool, lasts) != 1 {
		t.Error("the attempt did not renew the claim")
	}
}

// K-039: a worker that comes back after another one took its message cannot change anything.
func TestLateWorkerChangesNothing(t *testing.T) {
	cases := []struct {
		name     string
		newOwner func(*testing.T, *postgres.Store, app.Claim)
	}{
		{"the new worker has not started", func(*testing.T, *postgres.Store, app.Claim) {}},
		{"the new worker is sending", func(t *testing.T, store *postgres.Store, claim app.Claim) {
			attempt(t, store, claim)
		}},
		{"the message waits for a retry", func(t *testing.T, store *postgres.Store, claim app.Claim) {
			attempt(t, store, claim)
			requeue(t, store, claim, false, time.Minute)
		}},
		{"the message is sent", func(t *testing.T, store *postgres.Store, claim app.Claim) {
			attempt(t, store, claim)
			if err := store.FinishMessage(t.Context(), claim, app.Sent, ""); err != nil {
				t.Fatal(err)
			}
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			pool, store, m := takeOne(t)
			late := m.Claim
			attempt(t, store, late)
			letTimePass(t, pool, late.ID)
			c.newOwner(t, store, retake(t, store).Claim)

			before := row(t, pool)
			_, allowed, startErr := store.StartAttempt(t.Context(), late)
			if allowed {
				t.Error("the late worker may send")
			}
			for write, err := range map[string]error{
				"start":   startErr,
				"requeue": store.Requeue(t.Context(), late, true, 0),
				"finish":  store.FinishMessage(t.Context(), late, app.SendFailed, app.ReasonRejected),
			} {
				if !errors.Is(err, app.ErrClaimLost) {
					t.Errorf("%s: got error %v, want %v", write, err, app.ErrClaimLost)
				}
			}
			if after := row(t, pool); after != before {
				t.Errorf("the message changed:\ngot  %s\nwant %s", after, before)
			}
		})
	}
}

// histories are the ways a message can come back to the queue.
var histories = []struct {
	name    string
	happens func(*testing.T, *postgres.Store, app.Claim)
	// What the next worker must know.
	count         int
	maybeAccepted bool
}{
	{"crash before the first request", func(*testing.T, *postgres.Store, app.Claim) {}, 0, false},
	{"crash during a request", func(t *testing.T, store *postgres.Store, claim app.Claim) {
		attempt(t, store, claim)
	}, 1, true},
	{"temporary failure", func(t *testing.T, store *postgres.Store, claim app.Claim) {
		attempt(t, store, claim)
		requeue(t, store, claim, false, 0)
	}, 1, false},
	{"temporary failure after an unknown one", func(t *testing.T, store *postgres.Store, claim app.Claim) {
		attempt(t, store, claim)
		requeue(t, store, claim, true, 0)
		claim = retake(t, store).Claim
		attempt(t, store, claim)
		requeue(t, store, claim, false, 0)
	}, 2, true},
}

// GON-7, K-039, architecture section 8: a cut off attempt counts, and "maybe accepted" is never forgotten.
func TestNextWorkerKnowsEarlierAttempts(t *testing.T) {
	for _, h := range histories {
		t.Run(h.name, func(t *testing.T) {
			pool, store, m := takeOne(t)
			h.happens(t, store, m.Claim)
			letTimePass(t, pool, m.ID)

			next := retake(t, store)
			if next.Attempts.Count != h.count || next.Attempts.MaybeAccepted != h.maybeAccepted {
				t.Errorf("got %+v, want %d attempts and maybe accepted %v", next.Attempts, h.count, h.maybeAccepted)
			}
			// The 23 hours start with the first request, not when the message is queued or taken.
			if next.Attempts.First.IsZero() != (h.count == 0) {
				t.Errorf("got first attempt at %v after %d attempts", next.Attempts.First, h.count)
			}
			got := attempt(t, store, next.Claim)
			if got.Count != h.count+1 || got.MaybeAccepted != h.maybeAccepted || got.First.IsZero() {
				t.Errorf("new attempt: got %+v, want number %d and maybe accepted %v", got, h.count+1, h.maybeAccepted)
			}
			if h.count > 0 && !got.First.Equal(next.Attempts.First) {
				t.Errorf("the first attempt moved from %v to %v", next.Attempts.First, got.First)
			}
		})
	}
}

// KAN-4, TKP-2, TKP-6.
func TestConsentIsCheckedBeforeEveryAttempt(t *testing.T) {
	for _, h := range histories {
		t.Run(h.name, func(t *testing.T) {
			pool, store, m := takeOne(t)
			h.happens(t, store, m.Claim)
			letTimePass(t, pool, m.ID)
			next := retake(t, store)
			mustExec(t, pool, `UPDATE users SET sms_consent = false, email_consent = true`)

			if _, allowed, err := store.StartAttempt(t.Context(), next.Claim); allowed || err != nil {
				t.Errorf("got allowed %v and error %v, want neither", allowed, err)
			}
			want := "skipped no_consent"
			if h.maybeAccepted {
				want = "uncertain no_consent"
			}
			if got := finalStatus(t, pool); got != want {
				t.Errorf("got %q, want %q", got, want)
			}
			if got := count(t, pool, `SELECT attempts FROM messages`); got != h.count {
				t.Errorf("got %d attempts, want still %d", got, h.count)
			}
		})
	}
}

// TKP-1, KAN-5, K-034: the key of a request is the message id.
func TestFinalStatusAfterOneAttempt(t *testing.T) {
	pool := postgrestest.New(t)
	store := postgres.NewStore(pool)
	insertUsers(t, pool, 3)
	mustExec(t, pool, `UPDATE users SET email_consent = false`)
	approveCampaign(t, store)
	mustExec(t, pool, `UPDATE users SET sms_consent = false WHERE phone = '+905550000001'`)

	provider := &fakeProvider{outcomes: map[string][]app.Outcome{
		"+905550000002": {app.OutcomeAccepted},
		"+905550000003": {app.OutcomeRejected},
	}}
	sendAll(t, pool, store, provider)

	want := map[string]string{
		"+905550000001": "skipped no_consent",
		"+905550000002": "sent",
		"+905550000003": "failed rejected",
	}
	rows, err := pool.Query(t.Context(), `SELECT id::text, address, concat_ws(' ', status, reason) FROM messages`)
	if err != nil {
		t.Fatal(err)
	}
	var messageID, address, got string
	_, err = pgx.ForEachRow(rows, []any{&messageID, &address, &got}, func() error {
		if got != want[address] {
			t.Errorf("%s: got %q, want %q", address, got, want[address])
		}
		var wantKeys []string
		if address != "+905550000001" {
			wantKeys = []string{messageID}
		}
		if !slices.Equal(provider.got[address], wantKeys) {
			t.Errorf("%s: got requests with keys %q, want %q", address, provider.got[address], wantKeys)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// GON-7, TKP-2, TKP-6: 8 attempts with the same key, then the message is over.
func TestMessageIsTriedEightTimes(t *testing.T) {
	const temporary = app.OutcomeTemporary
	cases := []struct {
		name     string
		outcomes []app.Outcome
		want     string
	}{
		{"never accepted", slices.Repeat([]app.Outcome{temporary}, 9), "failed attempts_used_up"},
		{"one answer was lost", append([]app.Outcome{temporary, app.OutcomeUnknown}, slices.Repeat([]app.Outcome{temporary}, 7)...),
			"uncertain attempts_used_up"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			pool, store, m := takeOne(t)
			letTimePass(t, pool, m.ID)
			provider := &fakeProvider{outcomes: map[string][]app.Outcome{m.Address: c.outcomes}}
			sendAll(t, pool, store, provider)
			if want := slices.Repeat([]string{m.ID}, 8); !slices.Equal(provider.got[m.Address], want) {
				t.Errorf("got requests with keys %q, want 8 with %q", provider.got[m.Address], m.ID)
			}
			if got := finalStatus(t, pool); got != c.want {
				t.Errorf("got %q, want %q", got, c.want)
			}
		})
	}
}

// fakeProvider gives each address its outcomes in turn and remembers the keys it got.
type fakeProvider struct {
	outcomes map[string][]app.Outcome
	mu       sync.Mutex
	got      map[string][]string
}

func (p *fakeProvider) Send(_ context.Context, d app.Delivery) (app.Outcome, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.got == nil {
		p.got = map[string][]string{}
	}
	p.got[d.Address] = append(p.got[d.Address], d.Key)
	n := len(p.got[d.Address])
	if n > len(p.outcomes[d.Address]) {
		return app.OutcomeRejected, errors.New("unexpected request")
	}
	if outcome := p.outcomes[d.Address][n-1]; outcome != app.OutcomeAccepted {
		return outcome, errors.New("not accepted")
	}
	return app.OutcomeAccepted, nil
}

// sendAll works like the worker until every message is final, but does not wait before a retry.
func sendAll(t *testing.T, pool *pgxpool.Pool, store *postgres.Store, provider app.Provider) {
	t.Helper()
	sender := app.NewSender(store, provider)
	ctx, stop := context.WithTimeout(t.Context(), 30*time.Second)
	defer stop()
	store.Consume(ctx, func(ctx context.Context, m app.QueuedMessage) {
		if err := sender.Send(ctx, m); err != nil {
			t.Error(err)
		}
		letTimePass(t, pool, m.ID)
		if count(t, pool, `SELECT count(*) FROM messages WHERE status IN ('pending', 'sending')`) == 0 {
			stop()
		}
	})
}

// take returns the next messages a worker gets from the queue. They stay claimed.
func take(t *testing.T, store *postgres.Store) []app.QueuedMessage {
	t.Helper()
	ctx, stop := context.WithTimeout(t.Context(), 10*time.Second)
	defer stop()
	var mu sync.Mutex
	var taken []app.QueuedMessage
	store.Consume(ctx, func(_ context.Context, m app.QueuedMessage) {
		mu.Lock()
		defer mu.Unlock()
		taken = append(taken, m)
		stop()
	})
	return taken
}

// takeOne approves a campaign with a single SMS and takes it.
func takeOne(t *testing.T) (*pgxpool.Pool, *postgres.Store, app.QueuedMessage) {
	t.Helper()
	pool := postgrestest.New(t)
	store := postgres.NewStore(pool)
	insertUsers(t, pool, 1)
	mustExec(t, pool, `UPDATE users SET email_consent = false`)
	approveCampaign(t, store)
	return pool, store, retake(t, store)
}

func retake(t *testing.T, store *postgres.Store) app.QueuedMessage {
	t.Helper()
	messages := take(t, store)
	if len(messages) != 1 {
		t.Fatalf("got %d messages from the queue, want 1", len(messages))
	}
	return messages[0]
}

// letTimePass ends the claim or the wait of a message.
func letTimePass(t *testing.T, pool *pgxpool.Pool, id string) {
	t.Helper()
	mustExec(t, pool, `UPDATE messages SET available_at = now() WHERE id = $1`, id)
}

func attempt(t *testing.T, store *postgres.Store, claim app.Claim) domain.Attempts {
	t.Helper()
	attempts, allowed, err := store.StartAttempt(t.Context(), claim)
	if err != nil || !allowed {
		t.Fatalf("start attempt: got allowed %v and error %v, want allowed", allowed, err)
	}
	return attempts
}

func requeue(t *testing.T, store *postgres.Store, claim app.Claim, maybeAccepted bool, wait time.Duration) {
	t.Helper()
	if err := store.Requeue(t.Context(), claim, maybeAccepted, wait); err != nil {
		t.Fatal(err)
	}
}

// row returns everything stored about the only message.
func row(t *testing.T, pool *pgxpool.Pool) (all string) {
	t.Helper()
	if err := pool.QueryRow(t.Context(), `SELECT m::text FROM messages m`).Scan(&all); err != nil {
		t.Fatal(err)
	}
	return all
}

// finalStatus returns the status and reason of the only message and checks the time.
func finalStatus(t *testing.T, pool *pgxpool.Pool) (status string) {
	t.Helper()
	var justNow bool
	err := pool.QueryRow(t.Context(), `SELECT concat_ws(' ', status, reason),
		coalesce(finished_at BETWEEN now() - interval '1 minute' AND now(), false) FROM messages`).Scan(&status, &justNow)
	if err != nil {
		t.Fatal(err)
	}
	if !justNow {
		t.Errorf("the time of status %q is missing or wrong", status)
	}
	return status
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
