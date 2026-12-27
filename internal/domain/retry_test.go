package domain_test

import (
	"testing"
	"time"

	"smart-campaign-composer/internal/domain"
)

// K-041: the randomness only makes a wait longer.
func TestRetryWaits(t *testing.T) {
	for i, seconds := range []int{1, 2, 4, 8, 16, 32, 60} {
		attempts, want := domain.Attempts{Count: i + 1}, time.Duration(seconds)*time.Second
		if got := attempts.RetryWait(0); got != want {
			t.Errorf("after attempt %d: got %v, want %v", attempts.Count, got, want)
		}
		if got := attempts.RetryWait(0.999); got <= want || got > want*3/2 {
			t.Errorf("after attempt %d with randomness: got %v, want a little more than %v", attempts.Count, got, want)
		}
	}
}

// GON-7.
func TestEighthAttemptIsTheLast(t *testing.T) {
	for count, want := range map[int]bool{0: false, 7: false, 8: true, 9: true} {
		if got := (domain.Attempts{Count: count}).UsedUp(); got != want {
			t.Errorf("after %d attempts: got used up %v, want %v", count, got, want)
		}
	}
}

// GON-7, K-039.
func TestAttemptsExpire23HoursAfterTheFirst(t *testing.T) {
	first := time.Date(2026, 3, 10, 12, 0, 0, 0, time.UTC)
	cases := []struct {
		name  string
		first time.Time
		at    time.Time
		want  bool
	}{
		{"just before", first, first.Add(23*time.Hour - time.Nanosecond), false},
		{"after 23 hours", first, first.Add(23 * time.Hour), true},
		{"no request yet", time.Time{}, first, false},
	}
	for _, c := range cases {
		if got := (domain.Attempts{First: c.first}).Expired(c.at); got != c.want {
			t.Errorf("%s: got expired %v, want %v", c.name, got, c.want)
		}
	}
}
