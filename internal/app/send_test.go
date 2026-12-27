package app_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"smart-campaign-composer/internal/app"
	"smart-campaign-composer/internal/domain"
)

var queued = app.QueuedMessage{
	Claim: app.Claim{ID: "m1", Number: 1}, Address: "1@example.com", FirstName: "Ayşe", Salutation: "Değerli müşterimiz",
	Template: domain.Message{Channel: domain.Email, Subject: "{{first_name}}, %30 indirim", Body: "Merhaba {{first_name}}"},
}

// K-034, K-039: the text is made while sending, and the key is the message id.
func TestSenderSendsPersonalizedMessage(t *testing.T) {
	provider := &fakeProvider{outcome: app.OutcomeAccepted}
	if err := app.NewSender(&fakeOutbox{allowed: true}, provider).Send(t.Context(), queued); err != nil {
		t.Fatal(err)
	}
	want := app.Delivery{
		Key: "m1", Address: "1@example.com",
		Message: domain.Message{Channel: domain.Email, Subject: "Ayşe, %30 indirim", Body: "Merhaba Ayşe"},
	}
	if len(provider.got) != 1 || provider.got[0] != want {
		t.Errorf("got %+v, want exactly %+v", provider.got, want)
	}
}

// KAN-5, K-039: nothing is sent without a confirmed consent or by a worker that has lost the message.
func TestSenderAsksBeforeSending(t *testing.T) {
	for name, outbox := range map[string]*fakeOutbox{
		"no consent":           {allowed: false},
		"claim lost":           {err: app.ErrClaimLost},
		"database unavailable": {err: errors.New("connection refused")},
	} {
		t.Run(name, func(t *testing.T) {
			provider := &fakeProvider{}
			err := app.NewSender(outbox, provider).Send(t.Context(), queued)
			if len(provider.got) != 0 {
				t.Errorf("sent %+v, want nothing", provider.got)
			}
			if !errors.Is(err, outbox.err) {
				t.Errorf("got error %v, want %v", err, outbox.err)
			}
		})
	}
}

// GON-7, TKP-2, TKP-6.
func TestResultOfAttempt(t *testing.T) {
	longAgo := time.Now().Add(-23 * time.Hour)
	cases := []struct {
		name     string
		attempts domain.Attempts // including this one
		outcome  app.Outcome
		want     result
	}{
		{"accepted", domain.Attempts{Count: 1}, app.OutcomeAccepted, result{status: app.Sent}},
		{"accepted at the last attempt", domain.Attempts{Count: 8, MaybeAccepted: true}, app.OutcomeAccepted,
			result{status: app.Sent}},
		{"rejected", domain.Attempts{Count: 1}, app.OutcomeRejected,
			result{status: app.SendFailed, reason: app.ReasonRejected}},

		{"temporary", domain.Attempts{Count: 1}, app.OutcomeTemporary,
			result{status: app.Pending, wait: time.Second}},
		{"unknown", domain.Attempts{Count: 3}, app.OutcomeUnknown,
			result{status: app.Pending, wait: 4 * time.Second, maybeAccepted: true}},
		{"seventh attempt", domain.Attempts{Count: 7}, app.OutcomeTemporary,
			result{status: app.Pending, wait: time.Minute}},

		{"last attempt temporary", domain.Attempts{Count: 8}, app.OutcomeTemporary,
			result{status: app.SendFailed, reason: app.ReasonAttemptsUsedUp}},
		{"last attempt unknown", domain.Attempts{Count: 8}, app.OutcomeUnknown,
			result{status: app.Uncertain, reason: app.ReasonAttemptsUsedUp}},
		{"last attempt temporary, an earlier one unknown", domain.Attempts{Count: 8, MaybeAccepted: true}, app.OutcomeTemporary,
			result{status: app.Uncertain, reason: app.ReasonAttemptsUsedUp}},

		{"23 hours over, temporary", domain.Attempts{Count: 2, First: longAgo}, app.OutcomeTemporary,
			result{status: app.SendFailed, reason: app.ReasonExpired}},
		{"23 hours over, unknown", domain.Attempts{Count: 2, First: longAgo}, app.OutcomeUnknown,
			result{status: app.Uncertain, reason: app.ReasonExpired}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if c.attempts.First.IsZero() {
				c.attempts.First = time.Now()
			}
			outbox := &fakeOutbox{allowed: true, attempts: c.attempts}
			if err := app.NewSender(outbox, &fakeProvider{outcome: c.outcome}).Send(t.Context(), queued); err != nil {
				t.Fatal(err)
			}
			got := outbox.result
			if got.wait < c.want.wait || got.wait > c.want.wait*3/2 {
				t.Errorf("got a wait of %v, want %v or a little more", got.wait, c.want.wait)
			}
			got.wait = c.want.wait
			if got != c.want {
				t.Errorf("got %+v, want %+v", got, c.want)
			}
		})
	}
}

// GON-7, K-039: a message may be over when it is taken, after a long wait or a crash during its last attempt.
func TestNoAttemptAfterTheLimits(t *testing.T) {
	now := time.Now()
	cases := []struct {
		name     string
		attempts domain.Attempts
		want     result
	}{
		{"8 attempts", domain.Attempts{Count: 8, First: now},
			result{status: app.SendFailed, reason: app.ReasonAttemptsUsedUp}},
		{"8 attempts, the last cut off", domain.Attempts{Count: 8, First: now, MaybeAccepted: true},
			result{status: app.Uncertain, reason: app.ReasonAttemptsUsedUp}},
		{"23 hours", domain.Attempts{Count: 1, First: now.Add(-23 * time.Hour)},
			result{status: app.SendFailed, reason: app.ReasonExpired}},
		{"23 hours, maybe accepted", domain.Attempts{Count: 1, First: now.Add(-23 * time.Hour), MaybeAccepted: true},
			result{status: app.Uncertain, reason: app.ReasonExpired}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			message := queued
			message.Attempts = c.attempts
			outbox, provider := &fakeOutbox{allowed: true}, &fakeProvider{}
			if err := app.NewSender(outbox, provider).Send(t.Context(), message); err != nil {
				t.Fatal(err)
			}
			if len(provider.got) != 0 {
				t.Errorf("sent %+v, want nothing", provider.got)
			}
			if outbox.result != c.want {
				t.Errorf("got %+v, want %+v", outbox.result, c.want)
			}
		})
	}
}

// Architecture section 8: a stopping worker returns messages it has not sent and finishes the others.
func TestShutdown(t *testing.T) {
	t.Run("before the request", func(t *testing.T) {
		ctx, stop := context.WithCancel(t.Context())
		stop()
		outbox, provider := &fakeOutbox{allowed: true}, &fakeProvider{}
		if err := app.NewSender(outbox, provider).Send(ctx, queued); err != nil {
			t.Fatal(err)
		}
		if outbox.started || len(provider.got) != 0 {
			t.Errorf("got attempt started %v and requests %+v, want neither", outbox.started, provider.got)
		}
		if want := (result{status: app.Pending}); outbox.result != want {
			t.Errorf("got %+v, want %+v so that another worker takes it at once", outbox.result, want)
		}
	})
	t.Run("during the request", func(t *testing.T) {
		ctx, stop := context.WithCancel(t.Context())
		outbox, provider := &fakeOutbox{allowed: true}, &fakeProvider{outcome: app.OutcomeAccepted, during: stop}
		if err := app.NewSender(outbox, provider).Send(ctx, queued); err != nil {
			t.Fatal(err)
		}
		if want := (result{status: app.Sent}); outbox.result != want {
			t.Errorf("got %+v, want %+v", outbox.result, want)
		}
	})
}

// TKP-1.
func TestFinishedNeedsFinalStatusForEveryMessage(t *testing.T) {
	final := map[app.MessageStatus]int{app.Sent: 1, app.SendFailed: 1, app.Skipped: 1, app.Uncertain: 1}
	if !(app.Stats{domain.SMS: final, domain.Email: final}).Finished() {
		t.Error("not finished although every status is final")
	}
	for _, status := range []app.MessageStatus{app.Pending, app.Sending} {
		if (app.Stats{domain.SMS: final, domain.Email: {status: 1}}).Finished() {
			t.Errorf("finished although a message is %s", status)
		}
	}
}

// result is the last thing recorded about the message. A message back in the queue is pending.
type result struct {
	status        app.MessageStatus
	reason        app.MessageReason
	wait          time.Duration
	maybeAccepted bool
}

// fakeOutbox fails like a database when it gets an ended context.
type fakeOutbox struct {
	attempts domain.Attempts
	allowed  bool
	err      error
	started  bool
	result   result
}

func (o *fakeOutbox) StartAttempt(ctx context.Context, _ app.Claim) (domain.Attempts, bool, error) {
	o.started = true
	return o.attempts, o.allowed, errors.Join(o.err, ctx.Err())
}

func (o *fakeOutbox) Requeue(ctx context.Context, _ app.Claim, maybeAccepted bool, wait time.Duration) error {
	o.result = result{status: app.Pending, wait: wait, maybeAccepted: maybeAccepted}
	return ctx.Err()
}

func (o *fakeOutbox) FinishMessage(ctx context.Context, _ app.Claim, status app.MessageStatus, reason app.MessageReason) error {
	o.result = result{status: status, reason: reason}
	return ctx.Err()
}

// fakeProvider answers every request with the outcome, after calling during.
type fakeProvider struct {
	outcome app.Outcome
	during  func()
	got     []app.Delivery
}

func (p *fakeProvider) Send(ctx context.Context, d app.Delivery) (app.Outcome, error) {
	p.got = append(p.got, d)
	if p.during != nil {
		p.during()
	}
	if err := ctx.Err(); err != nil {
		return app.OutcomeUnknown, err
	}
	if p.outcome != app.OutcomeAccepted {
		return p.outcome, errors.New("not accepted")
	}
	return p.outcome, nil
}
