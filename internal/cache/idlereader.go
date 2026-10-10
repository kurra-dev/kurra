package cache

import (
	"errors"
	"io"
	"sync/atomic"
	"time"
)

const (
	// defaultUpstreamIdleTimeout is how long an upstream may go without sending a
	// byte before the fetch gives up on it.
	defaultUpstreamIdleTimeout = 60 * time.Second
	// defaultUpstreamMinRate and defaultUpstreamMinRateGrace set the slowest
	// average a body may run at once the grace has passed. It is far below any
	// real link; it exists to end a body that sends just enough to avoid the
	// idle timeout.
	defaultUpstreamMinRate      = 4096 // bytes per second
	defaultUpstreamMinRateGrace = 30 * time.Second
	// defaultUpstreamMaxFetchTime caps one body however well it is going.
	defaultUpstreamMaxFetchTime = 2 * time.Hour
)

// ErrUpstreamStalled is returned when an upstream stopped sending partway
// through a body, or sent it too slowly or for too long to be worth waiting for.
var ErrUpstreamStalled = errors.New("cache: upstream stopped sending")

// WithUpstreamIdleTimeout sets how long an upstream may go without sending a
// byte of a body. Zero uses defaultUpstreamIdleTimeout; negative disables it.
func WithUpstreamIdleTimeout(d time.Duration) Option {
	return func(g *Gateway) { g.upstreamIdleTimeout = d }
}

// WithUpstreamMinRate sets the slowest average a body may run at, in bytes per
// second, once grace has passed since it began. Zero rate uses the default;
// negative disables the floor.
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
// Read waits longer than the idle timeout for data, when the body's average
// rate falls below the floor, or when it runs past the overall cap.
func (g *Gateway) withIdleTimeout(rc io.ReadCloser) io.ReadCloser {
	r := &idleReader{
		rc:       rc,
		idle:     durationOrNegative(g.upstreamIdleTimeout, defaultUpstreamIdleTimeout),
		maxTotal: durationOrNegative(g.upstreamMaxFetchTime, defaultUpstreamMaxFetchTime),
		minRate:  g.upstreamMinRate,
		grace:    g.upstreamMinRateGrace,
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
	start    time.Time

	timer    *time.Timer
	timedOut atomic.Bool
	n        int64
}

func (r *idleReader) expire() {
	r.timedOut.Store(true)
	_ = r.rc.Close()
}

func (r *idleReader) Read(p []byte) (int, error) {
	if r.timer != nil {
		r.timer.Reset(r.idle)
	}
	n, err := r.rc.Read(p)
	if r.timer != nil {
		r.timer.Stop()
	}
	r.n += int64(n)
	if err != nil && err != io.EOF && r.timedOut.Load() {
		return n, ErrUpstreamStalled
	}
	if err == nil && r.tooSlowOrLong() {
		_ = r.rc.Close()
		return n, ErrUpstreamStalled
	}
	return n, err
}

// tooSlowOrLong reports whether the body has run past its cap, or past its
// grace at an average below the floor.
func (r *idleReader) tooSlowOrLong() bool {
	elapsed := time.Since(r.start)
	if r.maxTotal > 0 && elapsed > r.maxTotal {
		return true
	}
	return r.minRate > 0 && elapsed > r.grace && float64(r.n)/elapsed.Seconds() < float64(r.minRate)
}

func (r *idleReader) Close() error {
	if r.timer != nil {
		r.timer.Stop()
	}
	return r.rc.Close()
}
