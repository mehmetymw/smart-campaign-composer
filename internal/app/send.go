package app

import (
	"context"
	"fmt"
	"log/slog"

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
	ReasonNoConsent MessageReason = "no_consent"
	ReasonRejected  MessageReason = "rejected"
	ReasonNoAnswer  MessageReason = "no_answer"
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

// QueuedMessage is one message to one user, with everything needed to send it.
type QueuedMessage struct {
	ID         string
	Address    string
	FirstName  string
	Salutation string
	Template   domain.Message
}

// Outbox records how a message is doing.
type Outbox interface {
	// StartAttempt checks the consent right before sending. It reports false if the message
	// must not be sent, and has then already recorded that.
	StartAttempt(ctx context.Context, messageID string) (bool, error)
	// FinishMessage stores the final status. The reason is empty for a sent message.
	FinishMessage(ctx context.Context, messageID string, status MessageStatus, reason MessageReason) error
}

// Outcome is what the provider did with a request.
type Outcome int

const (
	// OutcomeUnknown means there was no usable answer: the message may have been accepted.
	OutcomeUnknown Outcome = iota
	OutcomeAccepted
	OutcomeRejected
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

// Send makes one attempt to send the message and records the result.
func (s *Sender) Send(ctx context.Context, m QueuedMessage) error {
	allowed, err := s.outbox.StartAttempt(ctx, m.ID)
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
		slog.Warn("message was not accepted", "message", m.ID, "error", err)
	}
	status, reason := Uncertain, ReasonNoAnswer
	switch outcome {
	case OutcomeAccepted:
		status, reason = Sent, ""
	case OutcomeRejected:
		status, reason = SendFailed, ReasonRejected
	}
	if err := s.outbox.FinishMessage(ctx, m.ID, status, reason); err != nil {
		return fmt.Errorf("save result: %w", err)
	}
	return nil
}
