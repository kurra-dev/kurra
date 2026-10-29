package cache

import (
	"context"
	"fmt"
	"io"
	"sync/atomic"
	"time"

	"github.com/kurra-dev/kurra/internal/storage"
)

const (
	// defaultStorageWriteStallTimeout is how long a write to storage may go
	// without taking more of what it is writing, or finishing once it has
	// all of it.
	defaultStorageWriteStallTimeout = 2 * time.Minute
	// stagedCleanupTimeout bounds removing a staged object a fill left
	// behind, so storage that has stalled does not hold the fill open.
	stagedCleanupTimeout = 30 * time.Second
)

// WithStorageWriteStallTimeout sets how long a write of a fetched file to
// storage may go without progress before it is abandoned. Zero uses
// defaultStorageWriteStallTimeout; negative disables it.
func WithStorageWriteStallTimeout(d time.Duration) Option {
	return func(g *Gateway) { g.storageWriteStall = d }
}

// watchedPut is store.Put of r under key, abandoned with
// storage.ErrWriteStalled when the write spends longer than the stall timeout
// away from r: sending what it read to storage, or finishing after the end
// of r. Time spent inside r.Read, waiting on whatever feeds r, does not count.
func (g *Gateway) watchedPut(ctx context.Context, store storage.Store, key string, r io.Reader) (int64, error) {
	d := durationOrNegative(g.storageWriteStall, defaultStorageWriteStallTimeout)
	if d <= 0 {
		return store.Put(ctx, key, r)
	}
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	w := &putWatch{r: r, d: d}
	w.timer = time.AfterFunc(d, func() {
		w.stalled.Store(true)
		cancel(storage.ErrWriteStalled)
	})
	n, err := store.Put(ctx, key, w)
	w.timer.Stop()
	if w.stalled.Load() {
		return n, fmt.Errorf("%w after %s without progress: %w", storage.ErrWriteStalled, d, err)
	}
	return n, err
}

// putWatch runs its timer only while the writer is away from r.
type putWatch struct {
	r       io.Reader
	d       time.Duration
	timer   *time.Timer
	stalled atomic.Bool
}

func (w *putWatch) Read(p []byte) (int, error) {
	w.timer.Stop()
	n, err := w.r.Read(p)
	w.timer.Reset(w.d)
	return n, err
}
