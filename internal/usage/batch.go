package usage

import (
	"context"
	"log/slog"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/kurra-dev/kurra/internal/shardmap"
)

// Period is how finely pending usage is kept apart in time. Every UTC offset
// in use is a whole number of quarter hours, so a period never spans two
// calendar days in any time zone and the store can file it under its own day.
const Period = 15 * time.Minute

// Count is the usage one tenant and ecosystem accrued in one Period.
type Count struct {
	TenantID  string
	Ecosystem string
	// At is the start of the period. The store files it under the day it
	// falls on in the store's own time zone.
	At              time.Time
	Requests        int64
	CacheHits       int64
	BytesServed     int64
	BytesRedirected int64
}

// BatchRecorder writes many counts at once, adding each to what is stored.
type BatchRecorder interface {
	RecordBatch(ctx context.Context, batch []Count) error
}

// BatchStore is a Reader that can write counts in batches.
type BatchStore interface {
	Reader
	BatchRecorder
}

const (
	// maxPendingCounts bounds the counts held between flushes. A count is one
	// tenant, ecosystem and period, so it takes a long outage for many tenants
	// to reach it; records that would add a count past it are dropped and
	// logged.
	maxPendingCounts = 100_000
	// batchChunk bounds the rows of one statement.
	batchChunk = 5000
	// maxFlushBackoff is the longest a failing flush waits before the next try.
	maxFlushBackoff = time.Minute
	// minFlushTimeout is the shortest a background flush may take.
	minFlushTimeout = 5 * time.Second
)

// Batcher keeps usage metering off the request path. A record only adds to an
// in-memory count, which no client can cancel; the counts are written together
// every interval, one statement for all of them. A per-response upsert would
// put a database round trip in every download and serialize a busy tenant's
// downloads on its one row lock.
//
// Stored usage is therefore up to one interval behind, and a process that dies
// loses at most that interval's records. TenantUsage adds the counts still in
// memory, so this process reads back what it recorded.
type Batcher struct {
	inner    BatchStore
	interval time.Duration
	now      func() time.Time

	// flushMu keeps TenantUsage from reading between a flush taking the
	// pending counts and storing them, when they are in neither place.
	flushMu     sync.RWMutex
	pending     *shardmap.Map[Count]
	pendingSize atomic.Int64
	dropped     atomic.Int64

	started atomic.Bool
	stop    chan struct{}
	done    chan struct{}
}

// DefaultFlushInterval is how often a Batcher writes when given no interval.
const DefaultFlushInterval = 5 * time.Second

// NewBatcher wraps inner, flushing every interval (DefaultFlushInterval when
// not positive) once Start is called.
func NewBatcher(inner BatchStore, interval time.Duration) *Batcher {
	if interval <= 0 {
		interval = DefaultFlushInterval
	}
	return &Batcher{
		inner:    inner,
		interval: interval,
		now:      time.Now,
		pending:  shardmap.New[Count](shardmap.DefaultShards),
		stop:     make(chan struct{}),
		done:     make(chan struct{}),
	}
}

// RecordRequest implements Recorder. It never fails and does no I/O.
func (b *Batcher) RecordRequest(_ context.Context, tenantID, ecosystem string, bytes int64, hit bool) error {
	b.record(tenantID, ecosystem, bytes, 0, hit)
	return nil
}

// RecordRedirect implements RedirectRecorder. It never fails and does no I/O.
func (b *Batcher) RecordRedirect(_ context.Context, tenantID, ecosystem string, bytes int64, hit bool) error {
	b.record(tenantID, ecosystem, 0, bytes, hit)
	return nil
}

func (b *Batcher) record(tenantID, ecosystem string, served, redirected int64, hit bool) {
	c := Count{
		TenantID:        tenantID,
		Ecosystem:       ecosystem,
		At:              b.now().UTC().Truncate(Period),
		Requests:        1,
		BytesServed:     served,
		BytesRedirected: redirected,
	}
	if hit {
		c.CacheHits = 1
	}
	b.add(c)
}

func countKey(c Count) string {
	var sb strings.Builder
	sb.Grow(len(c.TenantID) + len(c.Ecosystem) + 22)
	sb.WriteString(c.TenantID)
	sb.WriteByte(0)
	sb.WriteString(c.Ecosystem)
	sb.WriteByte(0)
	sb.WriteString(strconv.FormatInt(c.At.Unix(), 10))
	return sb.String()
}

// add folds c into its pending count, or drops it when it would be a new count
// past maxPendingCounts.
func (b *Batcher) add(c Count) {
	kept := true
	b.pending.Update(countKey(c), func(cur Count, ok bool) (Count, bool) {
		if !ok {
			if b.pendingSize.Load() >= maxPendingCounts {
				kept = false
				return cur, false
			}
			b.pendingSize.Add(1)
			cur = Count{TenantID: c.TenantID, Ecosystem: c.Ecosystem, At: c.At}
		}
		cur.Requests += c.Requests
		cur.CacheHits += c.CacheHits
		cur.BytesServed += c.BytesServed
		cur.BytesRedirected += c.BytesRedirected
		return cur, true
	})
	if !kept {
		b.dropped.Add(c.Requests)
	}
}

// Flush writes the pending counts. Counts it could not write are kept, merged
// with any recorded since, for the next flush; counts it wrote are not written
// again.
func (b *Batcher) Flush(ctx context.Context) error {
	b.flushMu.Lock()
	defer b.flushMu.Unlock()

	var batch []Count
	b.pending.Drain(func(_ string, c Count) { batch = append(batch, c) })
	b.pendingSize.Add(-int64(len(batch)))
	if n := b.dropped.Swap(0); n > 0 {
		slog.Error("usage records dropped: too many counts waiting to be written", "records", n, "limit", maxPendingCounts)
	}

	for start := 0; start < len(batch); start += batchChunk {
		chunk := batch[start:min(start+batchChunk, len(batch))]
		if err := b.inner.RecordBatch(ctx, chunk); err != nil {
			for _, c := range batch[start:] {
				b.add(c)
			}
			return err
		}
	}
	return nil
}

// TenantUsage implements Reader: what is stored plus what is still pending.
func (b *Batcher) TenantUsage(ctx context.Context, tenantID string) ([]Counters, error) {
	b.flushMu.RLock()
	defer b.flushMu.RUnlock()

	out, err := b.inner.TenantUsage(ctx, tenantID)
	if err != nil {
		return nil, err
	}
	added := false
	b.pending.Range(func(_ string, c Count) {
		if c.TenantID != tenantID {
			return
		}
		i := slices.IndexFunc(out, func(o Counters) bool { return o.Ecosystem == c.Ecosystem })
		if i < 0 {
			out = append(out, Counters{Ecosystem: c.Ecosystem})
			i, added = len(out)-1, true
		}
		out[i].RequestCount += c.Requests
		out[i].CacheHitCount += c.CacheHits
		out[i].BytesServed += c.BytesServed
		out[i].BytesRedirected += c.BytesRedirected
	})
	if added {
		slices.SortFunc(out, func(x, y Counters) int { return strings.Compare(x.Ecosystem, y.Ecosystem) })
	}
	return out, nil
}

// Start begins flushing every interval in the background. After a failed
// flush it waits twice as long as before, up to maxFlushBackoff, and keeps the
// counts for the next try.
func (b *Batcher) Start() {
	b.started.Store(true)
	go func() {
		defer close(b.done)
		t := time.NewTimer(b.interval)
		defer t.Stop()
		failures := 0
		for {
			select {
			case <-b.stop:
				return
			case <-t.C:
			}
			ctx, cancel := context.WithTimeout(context.Background(), max(b.interval, minFlushTimeout))
			err := b.Flush(ctx)
			cancel()
			wait := b.interval
			if err != nil {
				failures++
				wait = flushBackoff(b.interval, failures)
				slog.Warn("could not record usage, will retry", "err", err, "retry_in", wait, "pending", b.pendingSize.Load())
			} else {
				failures = 0
			}
			t.Reset(wait)
		}
	}()
}

// flushBackoff is the wait after failures consecutive failed flushes.
func flushBackoff(interval time.Duration, failures int) time.Duration {
	d := interval
	for range failures {
		if d >= maxFlushBackoff {
			return max(maxFlushBackoff, interval)
		}
		d *= 2
	}
	return min(d, max(maxFlushBackoff, interval))
}

// Close stops the background flushing and writes what is left, giving up when
// ctx ends.
func (b *Batcher) Close(ctx context.Context) {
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
			slog.Error("could not record usage at shutdown", "err", ctx.Err(), "pending", b.pendingSize.Load())
			return
		}
	}
	if err := b.Flush(ctx); err != nil {
		slog.Error("could not record usage at shutdown", "err", err, "pending", b.pendingSize.Load())
	}
}

var (
	_ Store            = (*Batcher)(nil)
	_ RedirectRecorder = (*Batcher)(nil)
)
