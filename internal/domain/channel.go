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

func (c Channel) valid() bool {
	return slices.Contains(Channels(), c)
}
