package cache

import (
	"context"
	"sync"
	"sync/atomic"
	"time"
)

// defaultSpoolBudgetBytes bounds the temp disk all concurrent fetches may use
// at once to hold files while they are checked. The per-file cap alone allows
// as much disk as there are concurrent fetches of large files.
const defaultSpoolBudgetBytes = 4 << 30

// defaultSpoolWait is how long a fill waits for room in the spool budget
// before it is sent to storage from memory or refused.
const defaultSpoolWait = 5 * time.Second

// spoolBudget is a count of bytes spools may hold between them. A fill
// already running that needs more waits for room ahead of a new fill, and a
// new fill is admitted only while a tenth of the budget is left for those, so
// the fills under way finish rather than every one stalling at once. A
// tenant holding half the budget takes more only while a quarter of it is
// free, if another tenant holds some or waits for room: one tenant's fills
// cannot hold it all while others want it, and have it all when they do not.
type spoolBudget struct {
	limit int64
	used  atomic.Int64

	// running and admitting count the reservations waiting for room; a
	// release wakes them through freed. waiters counts them by tenant share.
	running, admitting atomic.Int32
	mu                 sync.Mutex
	freed              chan struct{}
	waiters            map[*atomic.Int64]int

	sharesMu sync.Mutex
	shares   map[string]*atomic.Int64 // what each tenant holds
}

func newSpoolBudget(limit int64) *spoolBudget { return &spoolBudget{limit: limit} }

// admitLimit is the use under which a new fill is admitted.
func (b *spoolBudget) admitLimit() int64 { return b.limit - b.limit/10 }

// shareOf is the count of what tenant holds of b, nil for no budget.
func (b *spoolBudget) shareOf(tenant string) *atomic.Int64 {
	if b == nil {
		return nil
	}
	b.sharesMu.Lock()
	defer b.sharesMu.Unlock()
	if b.shares == nil {
		b.shares = make(map[string]*atomic.Int64)
	}
	s := b.shares[tenant]
	if s == nil {
		s = new(atomic.Int64)
		b.shares[tenant] = s
	}
	return s
}

// reserve takes n bytes if they fit, and reports whether it did. It never
// blocks.
func (b *spoolBudget) reserve(n int64) bool { return b.reserveAs(n, nil) }

// reserveAs is reserve for the tenant whose share is share (nil for none).
func (b *spoolBudget) reserveAs(n int64, share *atomic.Int64) bool {
	if b == nil {
		return true
	}
	return b.take(n, b.limit, share)
}

func (b *spoolBudget) take(n, limit int64, share *atomic.Int64) bool {
	for {
		cur := b.used.Load()
		if cur+n > limit {
			return false
		}
		if share != nil && share.Load()+n > b.limit/2 && cur+n > b.limit/4*3 && b.othersWant(share, cur) {
			return false
		}
		if b.used.CompareAndSwap(cur, cur+n) {
			if share != nil {
				share.Add(n)
			}
			return true
		}
	}
}

// othersWant reports whether a tenant other than share's holds some of the
// budget, whose use is cur, or waits for room.
func (b *spoolBudget) othersWant(share *atomic.Int64, cur int64) bool {
	if cur-share.Load() > 0 {
		return true
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	for s, n := range b.waiters {
		if s != share && n > 0 {
			return true
		}
	}
	return false
}

// reserveWait is reserveAs for a fill already running, waiting up to wait for
// room until ctx ends.
func (b *spoolBudget) reserveWait(ctx context.Context, n int64, wait time.Duration, share *atomic.Int64) bool {
	if b == nil || b.reserveAs(n, share) {
		return true
	}
	return b.wait(ctx, wait, &b.running, share, func() bool { return b.take(n, b.limit, share) })
}

// admit takes n bytes for a new fill of the tenant whose share is share,
// waiting up to wait until they fit under the admission limit with no running
// fill waiting. It refuses at once n that could never fit.
func (b *spoolBudget) admit(ctx context.Context, n int64, wait time.Duration, share *atomic.Int64) bool {
	if b == nil {
		return true
	}
	limit := b.admitLimit()
	if n > limit {
		return false
	}
	try := func() bool { return b.running.Load() == 0 && b.take(n, limit, share) }
	if try() {
		return true
	}
	return b.wait(ctx, wait, &b.admitting, share, try)
}

// wait retries try each time bytes are released, until it succeeds, wait
// passes or ctx ends. waiters counts it while it waits, and so does share's
// count of waiters.
func (b *spoolBudget) wait(ctx context.Context, wait time.Duration, waiters *atomic.Int32, share *atomic.Int64, try func() bool) bool {
	if wait <= 0 {
		return false
	}
	waiters.Add(1)
	b.countWaiter(share, 1)
	defer func() {
		waiters.Add(-1)
		b.countWaiter(share, -1)
		// A running fill done waiting may be what held an admission back.
		b.wake()
	}()
	t := time.NewTimer(wait)
	defer t.Stop()
	for {
		b.mu.Lock()
		if b.freed == nil {
			b.freed = make(chan struct{})
		}
		freed := b.freed
		b.mu.Unlock()
		// Tried after taking the channel, so a release in between is not missed.
		if try() {
			return true
		}
		select {
		case <-freed:
		case <-t.C:
			return false
		case <-ctx.Done():
			return false
		}
	}
}

func (b *spoolBudget) countWaiter(share *atomic.Int64, d int) {
	if share == nil {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.waiters == nil {
		b.waiters = make(map[*atomic.Int64]int)
	}
	if b.waiters[share] += d; b.waiters[share] <= 0 {
		delete(b.waiters, share)
	}
}

// release gives n bytes back and wakes whoever waits for room.
func (b *spoolBudget) release(n int64) { b.releaseAs(n, nil) }

// releaseAs is release of bytes reserveAs took for share.
func (b *spoolBudget) releaseAs(n int64, share *atomic.Int64) {
	if b == nil || n <= 0 {
		return
	}
	if share != nil {
		share.Add(-n)
	}
	b.used.Add(-n)
	b.wake()
}

// wake lets whoever waits for room try again.
func (b *spoolBudget) wake() {
	if b.running.Load() == 0 && b.admitting.Load() == 0 {
		return
	}
	b.mu.Lock()
	if b.freed != nil {
		close(b.freed)
		b.freed = nil
	}
	b.mu.Unlock()
}

// inUse is the bytes currently held.
func (b *spoolBudget) inUse() int64 {
	if b == nil {
		return 0
	}
	return b.used.Load()
}

// WithSpoolDir sets the directory cold files are spooled in while they are
// fetched, checked and served. "" uses the system's temp directory.
func WithSpoolDir(dir string) Option {
	return func(g *Gateway) { g.spoolDir = dir }
}

// WithSpoolMaxFileBytes sets the largest file, in bytes, that is spooled
// whole. A larger file is stored without a local copy, so it is not checked
// on its bytes. Zero or negative uses the default, 1 GiB.
func WithSpoolMaxFileBytes(bytes int64) Option {
	return func(g *Gateway) {
		if bytes <= 0 {
			bytes = defaultSpoolMaxFileBytes
		}
		g.spoolMaxFile = bytes
	}
}

// WithSpoolBudget sets the disk, in bytes, that concurrent fetches may use
// between them to hold files while they are checked and served. Zero uses the
// default; negative removes the limit.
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

// defaultSpoolServeBudgetBytes bounds the local disk committed files hold
// while the requests that waited on their fills read them.
const defaultSpoolServeBudgetBytes = 1 << 30

// WithSpoolServeBudget sets the disk, in bytes, committed files may hold
// between them while they are read from the spool. A file with no room is
// read from storage instead, and readers move to storage once it is past
// four fifths full. Zero uses the default, 1 GiB; negative removes the limit.
func WithSpoolServeBudget(bytes int64) Option {
	return func(g *Gateway) {
		switch {
		case bytes < 0:
			g.serveBudget = nil
		case bytes == 0:
			g.serveBudget = newSpoolBudget(defaultSpoolServeBudgetBytes)
		default:
			g.serveBudget = newSpoolBudget(bytes)
		}
	}
}

// WithSpoolWait sets how long a fill waits for room in the spool budget, when
// it starts and while it runs, before it is sent to storage from memory or
// refused with ErrSpoolFull. Zero uses the default, 5s; negative does not wait.
func WithSpoolWait(d time.Duration) Option {
	return func(g *Gateway) { g.spoolWait = d }
}
