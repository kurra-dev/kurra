package cache

import (
	"io"
	"sync/atomic"
	"time"

	"github.com/kurra-dev/kurra/internal/registry"
)

const (
	// defaultUpstreamIdleTimeout is how long an upstream may go without sending a
	// byte before the fetch gives up on it.
	defaultUpstreamIdleTimeout = 60 * time.Second
	// defaultUpstreamMinRate and defaultUpstreamMinRateGrace set the slowest
	// rate a body may run at once the grace has passed. It is far below any
	// real link; it exists to end a body that sends just enough to avoid the
	// idle timeout.
	defaultUpstreamMinRate      = 4096 // bytes per second
	defaultUpstreamMinRateGrace = 30 * time.Second
	// upstreamMinRateWindow is how much of the most recent waiting on the
	// upstream the rate is measured over.
	upstreamMinRateWindow = 60 * time.Second
	// defaultUpstreamMaxFetchTime caps one body however well it is going.
	defaultUpstreamMaxFetchTime = 2 * time.Hour
)

// ErrUpstreamStalled is returned when an upstream stopped sending partway
// through a body, or sent it too slowly or for too long to be worth waiting for.
var ErrUpstreamStalled = registry.ErrUpstreamStalled

// WithUpstreamIdleTimeout sets how long an upstream may go without sending a
// byte of a body. Zero uses defaultUpstreamIdleTimeout; negative disables it.
func WithUpstreamIdleTimeout(d time.Duration) Option {
	return func(g *Gateway) { g.upstreamIdleTimeout = d }
}

// WithUpstreamMinRate sets the slowest rate a body may run at, in bytes per
// second, once grace has been spent waiting on it. Zero rate uses the
// default; negative disables the floor.
func WithUpstreamMinRate(bytesPerSecond int64, grace time.Duration) Option {
	return func(g *Gateway) { g.upstreamMinRate, g.upstreamMinRateGrace = bytesPerSecond, grace }
}

// WithUpstreamMaxFetchTime caps how long one body may take. Zero uses
// defaultUpstreamMaxFetchTime; negative disables the cap.
func WithUpstreamMaxFetchTime(d time.Duration) Option {
	return func(g *Gateway) { g.upstreamMaxFetchTime = d }
}

// withIdleTimeout returns rc as it is when no limit applies, and otherwise a
// reader that closes rc, and fails the read with ErrUpstreamStalled, when a
// Read waits longer than the idle timeout for data, when the body's rate
// falls below the floor, or when it runs past the overall cap.
//
// The idle timeout and the rate count only time spent inside rc.Read, waiting
// on the upstream: a reader that is slow to come back for more (a slow client,
// a slow storage write) is not the upstream's fault.
func (g *Gateway) withIdleTimeout(rc io.ReadCloser) io.ReadCloser {
	r := &idleReader{
		rc:       rc,
		idle:     durationOrNegative(g.upstreamIdleTimeout, defaultUpstreamIdleTimeout),
		maxTotal: durationOrNegative(g.upstreamMaxFetchTime, defaultUpstreamMaxFetchTime),
		minRate:  g.upstreamMinRate,
		grace:    g.upstreamMinRateGrace,
		window:   upstreamMinRateWindow,
		start:    time.Now(),
	}
	if r.minRate == 0 {
		r.minRate = defaultUpstreamMinRate
	}
	if r.grace <= 0 {
		r.grace = defaultUpstreamMinRateGrace
	}
	if r.idle <= 0 && r.maxTotal <= 0 && r.minRate < 0 {
		return rc
	}
	if r.idle > 0 {
		r.timer = time.AfterFunc(r.idle, r.expire)
		r.timer.Stop()
	}
	return r
}

// durationOrNegative is d, def when d is zero, and 0 when d is negative (off).
func durationOrNegative(d, def time.Duration) time.Duration {
	switch {
	case d == 0:
		return def
	case d < 0:
		return 0
	}
	return d
}

type idleReader struct {
	rc       io.ReadCloser
	idle     time.Duration
	maxTotal time.Duration
	minRate  int64
	grace    time.Duration
	window   time.Duration
	start    time.Time

	timer    *time.Timer
	timedOut atomic.Bool

	// waited is the time spent inside rc.Read. The rate is measured over the
	// current half of the window and the one before it, in waited time.
	waited             time.Duration
	halfStart, lastLen time.Duration
	cur, last          int64
}

func (r *idleReader) expire() {
	r.timedOut.Store(true)
	_ = r.rc.Close()
}

func (r *idleReader) Read(p []byte) (int, error) {
	began := time.Now()
	if r.timer != nil {
		r.timer.Reset(r.idle)
	}
	n, err := r.rc.Read(p)
	if r.timer != nil {
		r.timer.Stop()
	}
	if err != nil && err != io.EOF && r.timedOut.Load() {
		return n, ErrUpstreamStalled
	}
	if err == nil {
		now := time.Now()
		if r.maxTotal > 0 && now.Sub(r.start) > r.maxTotal {
			_ = r.rc.Close()
			return n, errFetchTooLong
		}
		if r.tooSlow(n, began, now) {
			_ = r.rc.Close()
			return n, ErrUpstreamStalled
		}
	}
	return n, err
}

// errFetchTooLong is a body cut at the overall cap. It is ErrUpstreamStalled
// to every caller but the upstream's health: a slow but healthy body says
// nothing against its host.
var errFetchTooLong error = fetchTooLongError{}

type fetchTooLongError struct{}

func (fetchTooLongError) Error() string { return ErrUpstreamStalled.Error() }
func (fetchTooLongError) Unwrap() error { return ErrUpstreamStalled }

// tooSlow records a Read of n bytes that began at began and ended at now,
// and reports whether the body has run past its grace at a rate below the
// floor over the recent window.
func (r *idleReader) tooSlow(n int, began, now time.Time) bool {
	if r.minRate <= 0 {
		return false
	}
	r.waited += now.Sub(began)
	r.cur += int64(n)
	if r.waited-r.halfStart >= r.window/2 {
		r.last, r.lastLen = r.cur, r.waited-r.halfStart
		r.cur, r.halfStart = 0, r.waited
	}
	if r.waited <= r.grace {
		return false
	}
	span := r.lastLen + r.waited - r.halfStart
	return span > 0 && float64(r.last+r.cur)/span.Seconds() < float64(r.minRate)
}

func (r *idleReader) Close() error {
	if r.timer != nil {
		r.timer.Stop()
	}
	return r.rc.Close()
}
