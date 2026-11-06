package health

import (
	"context"
	"sync"
	"time"

	"github.com/kurra-dev/kurra/internal/cache"
)

// MemTracker is an in-memory cache.HealthTracker — process-local, for
// tests, a single-replica deployment, or the default fallback every build
// gets regardless of license (see enterprise/quota's identical framing
// for Quota's own MemStore). Safe for concurrent use.
//
// Each tracked key gets a fixed-size ring of numBuckets counters, one per
// bucketWidth-wide time slice of window. Recording and reading both
// "rotate" the ring first — advance past however many whole bucketWidths
// have elapsed since it was last touched, zeroing each newly-entered slot
// as it's passed over — which is what makes stale data fall out of the
// window with no background goroutine: expiry is entirely lazy, driven by
// wall-clock delta at the next access.
type MemTracker struct {
	window      time.Duration
	bucketWidth time.Duration
	numBuckets  int

	mu          sync.Mutex
	entries     map[string]*ring
	lastSweptAt time.Time
}

type ring struct {
	buckets     []bucket
	cursor      int
	lastRotated time.Time
	// reason is the last failure reason recorded, at reasonAt.
	reason   string
	reasonAt time.Time
}

type bucket struct {
	successes int
	failures  int
}

// NewMemTracker returns an empty MemTracker summarizing over window,
// divided into buckets of width bucketWidth (window must be an exact
// multiple of bucketWidth).
func NewMemTracker(window, bucketWidth time.Duration) *MemTracker {
	return &MemTracker{
		window:      window,
		bucketWidth: bucketWidth,
		numBuckets:  int(window / bucketWidth),
		entries:     make(map[string]*ring),
	}
}

func (m *MemTracker) RecordSuccess(_ context.Context, key string) {
	m.record(key, true)
}

func (m *MemTracker) RecordFailure(_ context.Context, key string) {
	m.record(key, false)
}

// RecordFailureReason implements cache.HealthReasonRecorder: a failure, and
// why.
func (m *MemTracker) RecordFailureReason(_ context.Context, key, reason string) {
	m.recordReason(key, false, reason)
}

func (m *MemTracker) record(key string, success bool) {
	m.recordReason(key, success, "")
}

func (m *MemTracker) recordReason(key string, success bool, reason string) {
	now := time.Now()
	m.mu.Lock()
	defer m.mu.Unlock()

	r := m.entries[key]
	if r == nil {
		r = &ring{buckets: make([]bucket, m.numBuckets), lastRotated: now}
		m.entries[key] = r
	}
	m.rotate(r, now)
	if success {
		r.buckets[r.cursor].successes++
	} else {
		r.buckets[r.cursor].failures++
	}
	if reason != "" {
		r.reason, r.reasonAt = reason, now
	}

	m.sweepLocked(now)
}

func (m *MemTracker) Status(_ context.Context, key string) (cache.HealthSummary, error) {
	now := time.Now()
	m.mu.Lock()
	defer m.mu.Unlock()

	r := m.entries[key]
	if r == nil {
		return cache.HealthSummary{Window: m.window}, nil
	}
	m.rotate(r, now)

	summary := cache.HealthSummary{Window: m.window}
	for _, b := range r.buckets {
		summary.Successes += b.successes
		summary.Failures += b.failures
	}
	if r.reason != "" && now.Sub(r.reasonAt) < m.window {
		summary.Reason = r.reason
	}
	return summary, nil
}

// rotate advances r's cursor to now's bucket, zeroing every slot it
// passes over along the way — including the destination slot itself, so
// a fresh observation always lands in an empty bucket. Must be called
// with m.mu held.
func (m *MemTracker) rotate(r *ring, now time.Time) {
	elapsed := now.Sub(r.lastRotated)
	if elapsed < m.bucketWidth {
		return
	}
	ticks := int(elapsed / m.bucketWidth)
	if ticks >= m.numBuckets {
		// Every slot is stale — reset the whole ring instead of spinning
		// numBuckets times to the same effect.
		for i := range r.buckets {
			r.buckets[i] = bucket{}
		}
		r.cursor = 0
	} else {
		for range ticks {
			r.cursor = (r.cursor + 1) % m.numBuckets
			r.buckets[r.cursor] = bucket{}
		}
	}
	r.lastRotated = r.lastRotated.Add(time.Duration(ticks) * m.bucketWidth)
}

// sweepLocked drops any ring untouched for 2*window, once per window at
// most, so a deleted upstream's key doesn't live in entries forever. Must
// be called with m.mu held.
func (m *MemTracker) sweepLocked(now time.Time) {
	if now.Sub(m.lastSweptAt) < m.window {
		return
	}
	m.lastSweptAt = now
	staleBefore := now.Add(-2 * m.window)
	for key, r := range m.entries {
		if r.lastRotated.Before(staleBefore) {
			delete(m.entries, key)
		}
	}
}

var (
	_ cache.HealthTracker        = (*MemTracker)(nil)
	_ cache.HealthReasonRecorder = (*MemTracker)(nil)
)
