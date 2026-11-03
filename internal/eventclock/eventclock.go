// Package eventclock is the time source of code whose waits, deadlines and
// windows are tested on a simulated clock. Real reads the system clock. Fake
// moves from one scheduled event to the next once every goroutine it counts
// is blocked, so a test of minutes of waiting runs in milliseconds and fires
// its events in a fixed order.
package eventclock

import "time"

// Clock tells the time and schedules events after a delay.
type Clock interface {
	Now() time.Time
	Since(t time.Time) time.Duration
	// NewTimer returns a timer that sends the time on its channel once d has
	// passed.
	NewTimer(d time.Duration) Timer
	// AfterFunc calls f on a goroutine of its own once d has passed, unless
	// the timer is stopped first. The timer's channel is nil.
	AfterFunc(d time.Duration, f func()) Timer
}

// Timer is one pending event, as a time.Timer is.
type Timer interface {
	// C is the channel a NewTimer timer sends on; nil for AfterFunc.
	C() <-chan time.Time
	// Stop cancels the event and reports whether it was still pending. No
	// time is received from C after Stop returns.
	Stop() bool
	// Reset schedules the event d from now and reports whether it was still
	// pending. No time from before the Reset is received from C after it.
	Reset(d time.Duration) bool
}

// Counter counts the goroutines a Fake waits for before it moves time on. A
// goroutine that is about to block until another wakes it calls Add(-1); the
// goroutine that wakes it calls Add(1) first, so the count never reads zero
// while a wake-up is on its way. Real counts nothing.
type Counter interface {
	Add(delta int)
}

// Real is the system clock.
type Real struct{}

var (
	_ Clock   = Real{}
	_ Counter = Real{}
)

func (Real) Now() time.Time                  { return time.Now() }
func (Real) Since(t time.Time) time.Duration { return time.Since(t) }
func (Real) NewTimer(d time.Duration) Timer  { return realTimer{time.NewTimer(d)} }

func (Real) AfterFunc(d time.Duration, f func()) Timer { return realTimer{time.AfterFunc(d, f)} }

// Add does nothing: the system clock waits for no one.
func (Real) Add(int) {}

type realTimer struct{ t *time.Timer }

func (r realTimer) C() <-chan time.Time        { return r.t.C }
func (r realTimer) Stop() bool                 { return r.t.Stop() }
func (r realTimer) Reset(d time.Duration) bool { return r.t.Reset(d) }
