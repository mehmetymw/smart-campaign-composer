package domain

import "time"

const (
	MaxAttempts = 8
	// RetryWindow is shorter than the 24 hours the provider remembers an idempotency key.
	RetryWindow = 23 * time.Hour
)

// Attempts is what is known about the requests made for a message.
type Attempts struct {
	// Count includes the running attempt and those cut off by a crash.
	Count int
	// First is when the first attempt started. It is zero before that.
	First time.Time
	// MaybeAccepted means that the provider may have accepted an earlier attempt.
	MaybeAccepted bool
}

// UsedUp reports whether the message has had its last attempt.
func (a Attempts) UsedUp() bool { return a.Count >= MaxAttempts }

// Expired reports whether it is too late for another attempt at the given time.
func (a Attempts) Expired(at time.Time) bool {
	return !a.First.IsZero() && at.Sub(a.First) >= RetryWindow
}

// RetryWait is the pause after the latest attempt: 1, 2, 4, 8, 16, 32 and then 60 seconds.
// random is in [0, 1) and adds up to a fifth, so that messages failing together spread out.
func (a Attempts) RetryWait(random float64) time.Duration {
	wait := time.Minute
	if a.Count <= 6 {
		wait = time.Second << max(a.Count-1, 0)
	}
	return wait + time.Duration(random*float64(wait)/5)
}
