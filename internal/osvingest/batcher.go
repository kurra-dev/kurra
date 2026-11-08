package osvingest

import (
	"context"

	"github.com/kurra-dev/kurra/internal/osv"
)

const (
	// batchRecords and batchBytes match the limits osv.Store.UpsertBatch
	// splits an oversized call at, so a flush is normally one transaction.
	batchRecords = 500
	batchBytes   = 4 << 20
)

// batcher buffers records for one goroutine and writes them with
// Store.UpsertBatch, telling changes (when set) what each written batch
// touched. Not safe for concurrent use: give each worker its own.
type batcher struct {
	store   osv.Store
	changes ChangeListener
	buf     []osv.Vulnerability
	bytes   int
}

func (b *batcher) add(ctx context.Context, v osv.Vulnerability) error {
	b.buf = append(b.buf, v)
	b.bytes += len(v.Raw)
	if len(b.buf) >= batchRecords || b.bytes >= batchBytes {
		return b.flush(ctx)
	}
	return nil
}

func (b *batcher) flush(ctx context.Context) error {
	if len(b.buf) == 0 {
		return nil
	}
	err := b.store.UpsertBatch(ctx, b.buf)
	if err == nil && b.changes != nil {
		if keys := osv.KeysOf(b.buf); len(keys) > 0 {
			b.changes.OSVChanged(ctx, keys)
		}
	}
	b.buf = b.buf[:0]
	b.bytes = 0
	return err
}
