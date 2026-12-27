package domain

import "slices"

// Channel is a way to reach a user.
type Channel string

const (
	SMS   Channel = "sms"
	Email Channel = "email"
)

// Channels returns every supported channel in display order.
func Channels() []Channel {
	return []Channel{SMS, Email}
}

// Valid reports whether the channel is supported.
func (c Channel) Valid() bool {
	return slices.Contains(Channels(), c)
}
