package enforceclient

import (
	"testing"
	"testing/synctest"
	"time"
)

// slow is an error that says it is ErrNotSent after a wait.
type slow time.Duration

func (slow) Error() string { return "slow" }

func (s slow) Unwrap() error {
	time.Sleep(time.Duration(s))
	return ErrNotSent
}

// The bubble's clock moves only while every goroutine in it waits, so the
// times are exact, and a goroutine left waiting for good fails the test.
func TestAnErrorIsReadForTheClientsTimeoutAndLeavesNoGoroutine(t *testing.T) {
	for _, timeout := range []time.Duration{time.Millisecond, 5 * time.Second, time.Hour} {
		for _, tc := range []struct {
			name    string
			answers time.Duration
			unsent  bool
			took    time.Duration
		}{
			{"just before", timeout - 1, true, timeout - 1},
			{"just after", timeout + 1, false, timeout},
			{"long after", 3 * timeout, false, timeout},
		} {
			t.Run(timeout.String()+" "+tc.name, func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					c := &Client{timeout: timeout}
					asked := time.Now()
					if got := c.notSent(slow(tc.answers)); got != tc.unsent {
						t.Errorf("notSent = %v, want %v", got, tc.unsent)
					}
					if took := time.Since(asked); took != tc.took {
						t.Errorf("gave up after %s, want %s", took, tc.took)
					}
					// Past the late answer; whoever still waits then waits for good.
					time.Sleep(tc.answers)
				})
			})
		}
	}
}
