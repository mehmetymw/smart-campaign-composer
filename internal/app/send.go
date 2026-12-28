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

// Stats shows how the sending of a campaign is going on each of its channels.
type Stats map[domain.Channel]*ChannelStats

type ChannelStats struct {
	Messages map[MessageStatus]int
	// Reasons splits the messages that were not sent by status and reason.
	Reasons []ReasonCount
	// Pause is how long the channel still has to wait after a 429. It holds for all campaigns.
	Pause time.Duration
}

type ReasonCount struct {
	Status MessageStatus
	Reason MessageReason
	Count  int
}

// Finished reports whether every message has reached its final status.
func (s Stats) Finished() bool {
	total := 0
	for _, channel := range s {
		if channel.Messages[Pending]+channel.Messages[Sending] > 0 {
			return false
		}
		for _, n := range channel.Messages {
			total += n
		}
	}
	return total > 0
}

// Queue is the state of the sending queue over all campaigns.
type Queue map[domain.Channel]ChannelQueue

type ChannelQueue struct {
	Messages map[MessageStatus]int
	// OldestWaiting is how long the first message in line could have been taken by a worker.
	OldestWaiting time.Duration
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

// Slot is the time in which one request may leave. All workers together keep to the rate limit
// because each request has a slot of its own.
type Slot struct {
	Start time.Time
	End   time.Time
	// OutboxStart is the start by the clock of the outbox, which all workers share. If that clock
	// jumps while a worker waits, the slot is no longer the time that the others keep free.
	OutboxStart time.Time
}

// Outbox records how a message is doing and when the next request may leave.
// Every method that gets a claim returns ErrClaimLost if the claim is over.
type Outbox interface {
	// ReserveSlot returns the next free slot of the channel. It reports false if the channel is paused.
	ReserveSlot(ctx context.Context, channel domain.Channel) (Slot, bool, error)
	// PauseChannel keeps all workers from sending on the channel for the given time.
	PauseChannel(ctx context.Context, channel domain.Channel, wait time.Duration) error
	// StartAttempt checks the consent, the pause and whether the slot is still current right before
	// sending, renews the claim and counts the attempt. It reports false if the message must not be
	// sent now, and has then already ended it or put it back in the queue.
	StartAttempt(ctx context.Context, claim Claim, slot Slot) (domain.Attempts, bool, error)
	// CancelAttempt takes the started attempt back, the claim goes on. first is the time of the
	// first request that has really left, or zero.
	CancelAttempt(ctx context.Context, claim Claim, first time.Time) error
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
	// OutcomeThrottled means that the provider wants no requests on this channel for a while.
	OutcomeThrottled
)

// Answer is the outcome of a request.
type Answer struct {
	Outcome Outcome
	// RetryAfter is how long the channel must wait. It is only set for a throttled request.
	RetryAfter time.Duration
}

// Delivery is a request to the message provider.
type Delivery struct {
	// Key is the same for every attempt to send the message.
	Key string
	// Attempt is 1 for the first one. The provider does not get to see it.
	Attempt int
	Address string
	Message domain.Message
}

// Provider sends SMS and e-mail. The error only explains an outcome other than accepted.
type Provider interface {
	Send(ctx context.Context, delivery Delivery) (Answer, error)
}

// Sender sends single messages. It does not know which queue they come from.
type Sender struct {
	outbox   Outbox
	provider Provider
}

func NewSender(outbox Outbox, provider Provider) *Sender {
	return &Sender{outbox: outbox, provider: provider}
}

// Send waits for a slot, makes at most one attempt to send the message and records the result.
// When ctx ends, a message whose request is not out yet goes back to the queue, any other is finished.
func (s *Sender) Send(ctx context.Context, m QueuedMessage) error {
	stopping := ctx
	ctx = context.WithoutCancel(ctx)
	for stopping.Err() == nil {
		slot, open, err := s.outbox.ReserveSlot(ctx, m.Template.Channel)
		if err != nil {
			return fmt.Errorf("reserve slot: %w", err)
		}
		if !open || !waitUntil(stopping, slot.Start) {
			break
		}
		// A crash may have cut off the last allowed attempt, and the time may run out while waiting.
		if m.Attempts.UsedUp() || m.Attempts.Expired(time.Now()) {
			return s.giveUp(ctx, m.Claim, m.Attempts)
		}
		attempts, allowed, err := s.outbox.StartAttempt(ctx, m.Claim, slot)
		if err != nil {
			return fmt.Errorf("start attempt: %w", err)
		}
		if !allowed {
			return nil
		}
		if time.Now().Before(slot.End) {
			return s.attempt(ctx, m, attempts)
		}
		// Leaving late could break the rate limit, so the message needs a new slot.
		if err := s.outbox.CancelAttempt(ctx, m.Claim, m.Attempts.First); err != nil {
			return fmt.Errorf("cancel attempt: %w", err)
		}
	}
	return s.outbox.Requeue(ctx, m.Claim, false, 0)
}

// waitUntil reports false if ctx ends first.
func waitUntil(ctx context.Context, at time.Time) bool {
	select {
	case <-ctx.Done():
		return false
	case <-time.After(time.Until(at)):
		return true
	}
}

func (s *Sender) attempt(ctx context.Context, m QueuedMessage, attempts domain.Attempts) error {
	answer, err := s.provider.Send(ctx, Delivery{
		Key:     m.ID,
		Attempt: attempts.Count,
		Address: m.Address,
		Message: m.Template.Personalize(m.FirstName, m.Salutation),
	})
	if err != nil {
		slog.Warn("message was not accepted", "message", m.ID, "attempt", attempts.Count, "error", err)
	}
	if err := s.record(ctx, m, attempts, answer); err != nil {
		return fmt.Errorf("save result: %w", err)
	}
	return nil
}

func (s *Sender) record(ctx context.Context, m QueuedMessage, attempts domain.Attempts, answer Answer) error {
	switch answer.Outcome {
	case OutcomeAccepted:
		return s.outbox.FinishMessage(ctx, m.Claim, Sent, "")
	case OutcomeRejected:
		return s.outbox.FinishMessage(ctx, m.Claim, SendFailed, ReasonRejected)
	case OutcomeThrottled:
		if err := s.outbox.PauseChannel(ctx, m.Template.Channel, answer.RetryAfter); err != nil {
			return err
		}
		if err := s.outbox.CancelAttempt(ctx, m.Claim, attempts.First); err != nil {
			return err
		}
		return s.outbox.Requeue(ctx, m.Claim, false, 0)
	case OutcomeUnknown:
		attempts.MaybeAccepted = true
	}
	wait := attempts.RetryWait(rand.Float64())
	if attempts.UsedUp() || attempts.Expired(time.Now().Add(wait)) {
		return s.giveUp(ctx, m.Claim, attempts)
	}
	return s.outbox.Requeue(ctx, m.Claim, attempts.MaybeAccepted, wait)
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
