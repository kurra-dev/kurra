package cache

import "sync/atomic"

// defaultSpoolBudgetBytes bounds the temp disk all concurrent fetches may use
// at once to hold files while they are checked. The per-file cap alone allows
// as much disk as there are concurrent fetches of large files.
const defaultSpoolBudgetBytes = 4 << 30

// spoolBudget is a count of bytes spools may hold between them.
type spoolBudget struct {
	limit int64
	used  atomic.Int64
}

func newSpoolBudget(limit int64) *spoolBudget { return &spoolBudget{limit: limit} }

// reserve takes n bytes if they fit, and reports whether it did. It never
// blocks: a spool that does not fit degrades instead of waiting on others.
func (b *spoolBudget) reserve(n int64) bool {
	if b == nil {
		return true
	}
	for {
		cur := b.used.Load()
		if cur+n > b.limit {
			return false
		}
		if b.used.CompareAndSwap(cur, cur+n) {
			return true
		}
	}
}

// release gives n bytes back.
func (b *spoolBudget) release(n int64) {
	if b != nil && n > 0 {
		b.used.Add(-n)
	}
}

// inUse is the bytes currently held.
func (b *spoolBudget) inUse() int64 {
	if b == nil {
		return 0
	}
	return b.used.Load()
}

// WithSpoolBudget sets the temp disk, in bytes, that concurrent fetches may use
// between them to hold files while they are checked. Zero uses the default;
// negative removes the limit.
func WithSpoolBudget(bytes int64) Option {
	return func(g *Gateway) {
		switch {
		case bytes < 0:
			g.spoolBudget = nil
		case bytes == 0:
			g.spoolBudget = newSpoolBudget(defaultSpoolBudgetBytes)
		default:
			g.spoolBudget = newSpoolBudget(bytes)
		}
	}
}
