package catalog

import (
	"context"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"
)

// AccessCount is the hits one stored object has had since the last flush.
type AccessCount struct {
	StorageKey string
	Count      int64
	// At is when the object was last hit.
	At time.Time
}

// BatchRecorder is a Recorder that can write many access counts at once.
type BatchRecorder interface {
	Recorder
	RecordAccessBatch(ctx context.Context, batch []AccessCount) error
}

// maxPendingAccesses bounds the distinct objects held between flushes, so a
// database that stays down cannot grow memory without limit. Counts for
// objects past it are dropped: an access count is a statistic, not a record.
const maxPendingAccesses = 100_000

// AccessBatcher keeps cache hits off the request path. A hit only bumps an
// in-memory counter; the counters are written together every interval. A
// per-hit UPDATE would put a database round trip in every cached download and
// serialize the hits on a popular artifact on one row lock.
//
// last_accessed_at, which cache pruning selects by, is therefore as old as one
// interval at worst, and download_count loses at most one interval of counts if
// the process dies.
type AccessBatcher struct {
	BatchRecorder
	interval time.Duration

	mu      sync.Mutex
	pending map[string]AccessCount

	started atomic.Bool
	stop    chan struct{}
	done    chan struct{}
}

// NewAccessBatcher wraps inner, flushing every interval once Start is called.
func NewAccessBatcher(inner BatchRecorder, interval time.Duration) *AccessBatcher {
	return &AccessBatcher{
		BatchRecorder: inner,
		interval:      interval,
		pending:       make(map[string]AccessCount),
		stop:          make(chan struct{}),
		done:          make(chan struct{}),
	}
}

// RecordAccess implements Recorder. It never fails and does no I/O.
func (b *AccessBatcher) RecordAccess(_ context.Context, storageKey string) error {
	now := time.Now()
	b.mu.Lock()
	defer b.mu.Unlock()
	c, ok := b.pending[storageKey]
	if !ok && len(b.pending) >= maxPendingAccesses {
		return nil
	}
	c.StorageKey = storageKey
	c.Count++
	c.At = now
	b.pending[storageKey] = c
	return nil
}

// Flush writes the pending counts. On failure they are kept, merged with any
// recorded since, for the next flush.
func (b *AccessBatcher) Flush(ctx context.Context) error {
	b.mu.Lock()
	if len(b.pending) == 0 {
		b.mu.Unlock()
		return nil
	}
	taken := b.pending
	b.pending = make(map[string]AccessCount, len(taken))
	b.mu.Unlock()

	batch := make([]AccessCount, 0, len(taken))
	for _, c := range taken {
		batch = append(batch, c)
	}
	if err := b.RecordAccessBatch(ctx, batch); err != nil {
		b.mu.Lock()
		for _, c := range batch {
			cur, ok := b.pending[c.StorageKey]
			if !ok && len(b.pending) >= maxPendingAccesses {
				continue
			}
			cur.StorageKey = c.StorageKey
			cur.Count += c.Count
			if c.At.After(cur.At) {
				cur.At = c.At
			}
			b.pending[c.StorageKey] = cur
		}
		b.mu.Unlock()
		return err
	}
	return nil
}

// StoredDigest implements DigestReader by asking the wrapped recorder, which
// embedding hides from a type assertion.
func (b *AccessBatcher) StoredDigest(ctx context.Context, storageKey string) (string, bool, error) {
	if r, ok := b.BatchRecorder.(DigestReader); ok {
		return r.StoredDigest(ctx, storageKey)
	}
	return "", false, nil
}

// Start begins flushing every interval in the background.
func (b *AccessBatcher) Start() {
	b.started.Store(true)
	go func() {
		defer close(b.done)
		t := time.NewTicker(b.interval)
		defer t.Stop()
		for {
			select {
			case <-b.stop:
				return
			case <-t.C:
				ctx, cancel := context.WithTimeout(context.Background(), b.interval)
				if err := b.Flush(ctx); err != nil {
					slog.Warn("could not record cache hits, will retry", "err", err)
				}
				cancel()
			}
		}
	}()
}

// Close stops the background flushing and writes what is left.
func (b *AccessBatcher) Close() {
	select {
	case <-b.stop:
		return
	default:
		close(b.stop)
	}
	if b.started.Load() {
		<-b.done
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := b.Flush(ctx); err != nil {
		slog.Warn("could not record cache hits at shutdown", "err", err)
	}
}

var _ Recorder = (*AccessBatcher)(nil)
