package catalog

import (
	"context"
	"log/slog"
	"sync/atomic"
	"time"

	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/shardmap"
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

	// pending is sharded: every cache hit lands here, and a single lock would
	// make the hits of unrelated objects wait on each other.
	pending     *shardmap.Map[AccessCount]
	pendingSize atomic.Int64

	started atomic.Bool
	stop    chan struct{}
	done    chan struct{}
}

// NewAccessBatcher wraps inner, flushing every interval once Start is called.
func NewAccessBatcher(inner BatchRecorder, interval time.Duration) *AccessBatcher {
	return &AccessBatcher{
		BatchRecorder: inner,
		interval:      interval,
		pending:       shardmap.New[AccessCount](shardmap.DefaultShards),
		stop:          make(chan struct{}),
		done:          make(chan struct{}),
	}
}

// RecordAccess implements Recorder. It never fails and does no I/O.
func (b *AccessBatcher) RecordAccess(_ context.Context, storageKey string) error {
	b.add(AccessCount{StorageKey: storageKey, Count: 1, At: time.Now()})
	return nil
}

// add folds c into the pending count of its object. An object not yet pending
// is dropped once maxPendingAccesses objects are: a count is a statistic, and
// a database that stays down must not grow memory without limit.
func (b *AccessBatcher) add(c AccessCount) {
	b.pending.Update(c.StorageKey, func(cur AccessCount, ok bool) (AccessCount, bool) {
		if !ok {
			if b.pendingSize.Load() >= maxPendingAccesses {
				return cur, false
			}
			b.pendingSize.Add(1)
			cur.StorageKey = c.StorageKey
		}
		cur.Count += c.Count
		if c.At.After(cur.At) {
			cur.At = c.At
		}
		return cur, true
	})
}

// accessFlushChunk bounds the rows of one statement. One statement for every
// object pending would hold their rows locked for as long as it takes to
// update them all.
const accessFlushChunk = 5000

// Flush writes the pending counts in chunks. Counts that could not be written,
// because a chunk failed, are kept, merged with any recorded since, for the next
// flush; counts that were written are not written again.
func (b *AccessBatcher) Flush(ctx context.Context) error {
	var batch []AccessCount
	b.pending.Drain(func(_ string, c AccessCount) { batch = append(batch, c) })
	b.pendingSize.Add(-int64(len(batch)))
	if len(batch) == 0 {
		return nil
	}

	for start := 0; start < len(batch); start += accessFlushChunk {
		chunk := batch[start:min(start+accessFlushChunk, len(batch))]
		if err := b.RecordAccessBatch(ctx, chunk); err != nil {
			for _, c := range batch[start:] {
				b.add(c)
			}
			return err
		}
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

// ForgetFile and ForgetFilesExcept implement FileForgetter by asking the
// wrapped recorder, which embedding hides from a type assertion.
func (b *AccessBatcher) ForgetFile(ctx context.Context, tenantID, keyPrefix string, art registry.Artifact) error {
	if f, ok := b.BatchRecorder.(FileForgetter); ok {
		return f.ForgetFile(ctx, tenantID, keyPrefix, art)
	}
	return nil
}

func (b *AccessBatcher) ForgetFilesExcept(ctx context.Context, tenantID, keyPrefix, ecosystem, name string, keepVersions []string) error {
	if f, ok := b.BatchRecorder.(FileForgetter); ok {
		return f.ForgetFilesExcept(ctx, tenantID, keyPrefix, ecosystem, name, keepVersions)
	}
	return nil
}

func (b *AccessBatcher) ForgetKey(ctx context.Context, tenantID, storageKey string) error {
	if f, ok := b.BatchRecorder.(FileForgetter); ok {
		return f.ForgetKey(ctx, tenantID, storageKey)
	}
	return nil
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

// Close stops the background flushing and writes what is left, giving up when
// ctx ends.
func (b *AccessBatcher) Close(ctx context.Context) {
	select {
	case <-b.stop:
		return
	default:
		close(b.stop)
	}
	if b.started.Load() {
		select {
		case <-b.done:
		case <-ctx.Done():
			slog.Warn("could not record cache hits at shutdown", "err", ctx.Err())
			return
		}
	}
	if err := b.Flush(ctx); err != nil {
		slog.Warn("could not record cache hits at shutdown", "err", err)
	}
}

var _ Recorder = (*AccessBatcher)(nil)
