package domain

import (
	"slices"
	"strings"
	"unicode/utf8"
)

// Message is the text for one channel. SMS has no subject.
type Message struct {
	Channel Channel
	Subject string
	Body    string
	// Edited means the marketer has changed what the LLM wrote.
	Edited bool
}

// Content is what the LLM writes for a campaign and the marketer may edit.
type Content struct {
	// Salutation replaces {{first_name}} for users whose name cannot be used.
	Salutation string
	Messages   []Message
}

// Problem is a reason why the content cannot be sent.
type Problem struct {
	Kind ProblemKind
	// Channel is empty for a problem of the salutation.
	Channel Channel
	// Excess is by how many characters the text is too long.
	Excess int
	// Percentages is set for ProblemWrongPercentage.
	Percentages PercentageMismatch
}

type ProblemKind string

const (
	ProblemEmptySalutation    ProblemKind = "empty_salutation"
	ProblemSalutationVariable ProblemKind = "salutation_variable"
	ProblemEmptySubject       ProblemKind = "empty_subject"
	ProblemEmptyBody          ProblemKind = "empty_body"
	ProblemUnknownVariable    ProblemKind = "unknown_variable"
	ProblemTooLong            ProblemKind = "too_long"
	// ProblemWrongPercentage is only for texts of the LLM, see WarningChangedPercentage.
	ProblemWrongPercentage ProblemKind = "wrong_percentage"
)

// Warning is something the marketer has to accept before the content is sent.
type Warning struct {
	Kind WarningKind
	// Channel is empty for a warning about the whole campaign.
	Channel Channel
	// Percentages is set for WarningChangedPercentage.
	Percentages PercentageMismatch
}

type WarningKind string

const (
	// WarningNoPercentage means the request has no percentage to compare the content with.
	WarningNoPercentage WarningKind = "no_percentage"
	// WarningChangedPercentage means the marketer wrote other percentages than the request has.
	WarningChangedPercentage WarningKind = "changed_percentage"
)

// PercentageMismatch holds the percentages of a request and of a message that should be equal.
type PercentageMismatch struct {
	Requested, Written []Percentage
}

// ID tells the warnings of one content apart.
func (w Warning) ID() string {
	if w.Channel == "" {
		return string(w.Kind)
	}
	return string(w.Kind) + ":" + string(w.Channel)
}

// Message returns the text for a channel, if there is one.
func (c Content) Message(channel Channel) (Message, bool) {
	i := slices.IndexFunc(c.Messages, func(m Message) bool { return m.Channel == channel })
	if i < 0 {
		return Message{}, false
	}
	return c.Messages[i], true
}

// Problems checks the salutation and the messages for the given channels.
func (c Content) Problems(request string, channels []Channel) []Problem {
	var problems []Problem
	if strings.TrimSpace(c.Salutation) == "" {
		problems = append(problems, Problem{Kind: ProblemEmptySalutation})
	}
	if hasBraces(c.Salutation) {
		problems = append(problems, Problem{Kind: ProblemSalutationVariable})
	}
	requested := Percentages(request)
	for _, channel := range channels {
		m, ok := c.Message(channel)
		if !ok {
			continue
		}
		if channel == Email && strings.TrimSpace(m.Subject) == "" {
			problems = append(problems, Problem{Kind: ProblemEmptySubject, Channel: channel})
		}
		if strings.TrimSpace(m.Body) == "" {
			problems = append(problems, Problem{Kind: ProblemEmptyBody, Channel: channel})
		}
		if hasUnknownVariable(m.Subject) || hasUnknownVariable(m.Body) {
			problems = append(problems, Problem{Kind: ProblemUnknownVariable, Channel: channel})
		}
		// Every recipient can get the salutation instead of the name, so the text has to fit with it.
		if excess := m.replaceName(c.Salutation).excess(); excess > 0 {
			problems = append(problems, Problem{Kind: ProblemTooLong, Channel: channel, Excess: excess})
		}
		written := m.percentages()
		if !m.Edited && len(requested) > 0 && !slices.Equal(written, requested) {
			problems = append(problems, Problem{
				Kind: ProblemWrongPercentage, Channel: channel, Percentages: PercentageMismatch{requested, written},
			})
		}
	}
	return problems
}

// Warnings checks the messages for the given channels. A message with ProblemWrongPercentage has
// no warning until it is edited.
func (c Content) Warnings(request string, channels []Channel) []Warning {
	if len(channels) == 0 {
		return nil
	}
	requested := Percentages(request)
	if len(requested) == 0 {
		return []Warning{{Kind: WarningNoPercentage}}
	}
	var warnings []Warning
	for _, channel := range channels {
		m, ok := c.Message(channel)
		if !ok || !m.Edited && !slices.Equal(m.percentages(), requested) {
			continue
		}
		// The salutation may bring a percentage of its own.
		if written := m.replaceName(c.Salutation).percentages(); !slices.Equal(written, requested) {
			warnings = append(warnings, Warning{
				Kind: WarningChangedPercentage, Channel: channel, Percentages: PercentageMismatch{requested, written},
			})
		}
	}
	return warnings
}

// percentages returns those of the subject and the body together.
func (m Message) percentages() []Percentage {
	return Percentages(m.Subject + "\n" + m.Body)
}

// excess is by how many characters the message is over the limit of its channel.
func (m Message) excess() int {
	limited := m.Body
	if m.Channel == Email {
		limited = m.Subject
	}
	return max(0, utf8.RuneCountInString(limited)-m.Channel.MaxLength())
}
