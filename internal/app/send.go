package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"time"

	"smart-campaign-composer/internal/domain"
)

type MessageStatus string

const (
	Pending    MessageStatus = "pending"
	Sending    MessageStatus = "sending"
	Sent       MessageStatus = "sent"
	SendFailed MessageStatus = "failed"
	Skipped    MessageStatus = "skipped"
	Uncertain  MessageStatus = "uncertain"
)

// MessageReason says why a message was not sent.
type MessageReason string

const (
	ReasonNoConsent      MessageReason = "no_consent"
	ReasonRejected       MessageReason = "rejected"
	ReasonAttemptsUsedUp MessageReason = "attempts_used_up"
	ReasonExpired        MessageReason = "expired"
)

// Stats counts the messages of a campaign by channel and status.
type Stats map[domain.Channel]map[MessageStatus]int

// Finished reports whether every message has reached its final status.
func (s Stats) Finished() bool {
	total := 0
	for _, counts := range s {
		if counts[Pending]+counts[Sending] > 0 {
			return false
		}
		for _, n := range counts {
			total += n
		}
	}
	return total > 0
}

// ErrClaimLost means that another worker has taken over the message.
var ErrClaimLost = errors.New("message was taken over by another worker")

// Claim is the temporary right to work on a message. Every time the message is taken it gets a
// new number, so a worker that comes back too late cannot change it any more.
type Claim struct {
	ID     string
	Number int
}

// QueuedMessage is one message to one user, with everything needed to send it.
type QueuedMessage struct {
	Claim
	Attempts   domain.Attempts
	Address    string
	FirstName  string
	Salutation string
	Template   domain.Message
}

// Outbox records how a message is doing. Every method returns ErrClaimLost if the claim is over.
type Outbox interface {
	// StartAttempt checks the consent right before sending, renews the claim and counts the attempt.
	// It reports false if the message must not be sent, and has then already recorded that.
	StartAttempt(ctx context.Context, claim Claim) (domain.Attempts, bool, error)
	// Requeue lets any worker take the message again after the wait.
	Requeue(ctx context.Context, claim Claim, maybeAccepted bool, wait time.Duration) error
	// FinishMessage stores the final status. The reason is empty for a sent message.
	FinishMessage(ctx context.Context, claim Claim, status MessageStatus, reason MessageReason) error
}

// Outcome is what the provider did with a request.
type Outcome int

const (
	// OutcomeUnknown means there was no usable answer: the message may have been accepted.
	OutcomeUnknown Outcome = iota
	OutcomeAccepted
	OutcomeRejected
	// OutcomeTemporary means the message was not accepted this time, but may be later.
	OutcomeTemporary
)

// Delivery is a request to the message provider.
type Delivery struct {
	// Key is the same for every attempt to send the message.
	Key     string
	Address string
	Message domain.Message
}

// Provider sends SMS and e-mail. The error only explains an outcome other than accepted.
type Provider interface {
	Send(ctx context.Context, delivery Delivery) (Outcome, error)
}

// Sender sends single messages. It does not know which queue they come from.
type Sender struct {
	outbox   Outbox
	provider Provider
}

func NewSender(outbox Outbox, provider Provider) *Sender {
	return &Sender{outbox: outbox, provider: provider}
}

// Send makes at most one attempt to send the message and records the result.
// When ctx ends, a message whose request is not out yet goes back to the queue, any other is finished.
func (s *Sender) Send(ctx context.Context, m QueuedMessage) error {
	stopping := ctx.Err() != nil
	ctx = context.WithoutCancel(ctx)
	if stopping {
		return s.outbox.Requeue(ctx, m.Claim, false, 0)
	}
	// A crash may have cut off the last allowed attempt.
	if m.Attempts.UsedUp() || m.Attempts.Expired(time.Now()) {
		return s.giveUp(ctx, m.Claim, m.Attempts)
	}

	attempts, allowed, err := s.outbox.StartAttempt(ctx, m.Claim)
	if err != nil {
		return fmt.Errorf("start attempt: %w", err)
	}
	if !allowed {
		return nil
	}
	outcome, err := s.provider.Send(ctx, Delivery{
		Key:     m.ID,
		Address: m.Address,
		Message: m.Template.Personalize(m.FirstName, m.Salutation),
	})
	if err != nil {
		slog.Warn("message was not accepted", "message", m.ID, "attempt", attempts.Count, "error", err)
	}
	if err := s.record(ctx, m.Claim, attempts, outcome); err != nil {
		return fmt.Errorf("save result: %w", err)
	}
	return nil
}

func (s *Sender) record(ctx context.Context, claim Claim, attempts domain.Attempts, outcome Outcome) error {
	switch outcome {
	case OutcomeAccepted:
		return s.outbox.FinishMessage(ctx, claim, Sent, "")
	case OutcomeRejected:
		return s.outbox.FinishMessage(ctx, claim, SendFailed, ReasonRejected)
	case OutcomeUnknown:
		attempts.MaybeAccepted = true
	}
	wait := attempts.RetryWait(rand.Float64())
	if attempts.UsedUp() || attempts.Expired(time.Now().Add(wait)) {
		return s.giveUp(ctx, claim, attempts)
	}
	return s.outbox.Requeue(ctx, claim, attempts.MaybeAccepted, wait)
}

// giveUp ends a message that must not be tried again.
func (s *Sender) giveUp(ctx context.Context, claim Claim, attempts domain.Attempts) error {
	status, reason := SendFailed, ReasonExpired
	if attempts.MaybeAccepted {
		status = Uncertain
	}
	if attempts.UsedUp() {
		reason = ReasonAttemptsUsedUp
	}
	return s.outbox.FinishMessage(ctx, claim, status, reason)
}
