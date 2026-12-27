package app_test

import (
	"context"
	"errors"
	"testing"

	"smart-campaign-composer/internal/app"
	"smart-campaign-composer/internal/domain"
)

var queued = app.QueuedMessage{
	ID: "m1", Address: "1@example.com", FirstName: "Ayşe", Salutation: "Değerli müşterimiz",
	Template: domain.Message{Channel: domain.Email, Subject: "{{first_name}}, %30 indirim", Body: "Merhaba {{first_name}}"},
}

// K-034, K-039: the text is made while sending, and the key is the message id.
func TestSenderSendsPersonalizedMessage(t *testing.T) {
	provider := &fakeProvider{}
	if err := app.NewSender(fakeOutbox{allowed: true}, provider).Send(t.Context(), queued); err != nil {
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

// KAN-5: without a confirmed consent nothing is sent.
func TestSenderAsksBeforeSending(t *testing.T) {
	for name, outbox := range map[string]fakeOutbox{
		"no consent":           {allowed: false},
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

type fakeOutbox struct {
	allowed bool
	err     error
}

func (o fakeOutbox) StartAttempt(context.Context, string) (bool, error) { return o.allowed, o.err }

func (fakeOutbox) FinishMessage(context.Context, string, app.MessageStatus, app.MessageReason) error {
	return nil
}

type fakeProvider struct{ got []app.Delivery }

func (p *fakeProvider) Send(_ context.Context, d app.Delivery) (app.Outcome, error) {
	p.got = append(p.got, d)
	return app.OutcomeAccepted, nil
}
