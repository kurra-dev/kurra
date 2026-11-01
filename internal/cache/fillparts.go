package cache

import (
	"context"
	"errors"
	"fmt"
	"io"
	"sync"
	"sync/atomic"
	"time"

	"github.com/kurra-dev/kurra/internal/storage"
)

// defaultPartWorkers bounds the parts one fill sends at once.
const defaultPartWorkers = 4

// errFillAborted ends the parts of a fill that is not committed.
var errFillAborted = errors.New("cache: fill aborted")

// partUploader sends a fill's parts to its pending object as they are ready,
// on a few goroutines of its own, so the fill reads its upstream at the
// upstream's pace rather than storage's. The first part that fails stops the
// rest.
//
// Storage is held to the write stall timeout: once a call (a part, or the
// commit) has spent that long without reading more of its bytes, or without
// finishing after the last of them, every call is ended with
// storage.ErrWriteStalled.
type partUploader struct {
	p      storage.PendingObject
	ctx    context.Context
	cancel context.CancelCauseFunc

	mu         sync.Mutex
	cond       *sync.Cond
	queue      []partJob
	closed     bool
	err        error
	workers    int
	maxWorkers int
	wg         sync.WaitGroup

	stall   time.Duration
	extra   atomic.Int64 // more time the commit may take, by its parts
	active  atomic.Int32 // calls in progress
	last    atomic.Int64 // when one last made progress, in Unix nanoseconds
	timer   *time.Timer  // guarded by mu
	stopped bool         // guarded by mu
}

type partJob struct {
	n    int
	r    io.ReadSeeker
	size int64
	// sent runs once the part has returned, to give back what held its bytes.
	sent func()
}

func newPartUploader(ctx context.Context, p storage.PendingObject, stall time.Duration, workers int) *partUploader {
	ctx, cancel := context.WithCancelCause(ctx)
	u := &partUploader{p: p, ctx: ctx, cancel: cancel, stall: stall, maxWorkers: max(workers, 1)}
	u.cond = sync.NewCond(&u.mu)
	if stall > 0 {
		u.mu.Lock()
		u.timer = time.AfterFunc(stall, u.watch)
		u.mu.Unlock()
	}
	return u
}

// send queues part n. It never waits on storage.
func (u *partUploader) send(job partJob) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.queue = append(u.queue, job)
	if u.workers < u.maxWorkers {
		u.workers++
		u.wg.Go(u.work)
	}
	u.cond.Signal()
}

func (u *partUploader) work() {
	for {
		u.mu.Lock()
		for len(u.queue) == 0 && !u.closed && u.err == nil {
			u.cond.Wait()
		}
		if u.err != nil || len(u.queue) == 0 {
			u.mu.Unlock()
			return
		}
		job := u.queue[0]
		u.queue = u.queue[1:]
		u.mu.Unlock()

		err := u.call(func() error { return u.p.Part(u.ctx, job.n, &progressReader{ReadSeeker: job.r, u: u}, job.size) })
		if job.sent != nil {
			job.sent()
		}
		if err != nil {
			u.fail(fmt.Errorf("part %d: %w", job.n, err))
		}
	}
}

// call runs one storage call, counted as in progress for the watchdog, and
// names a stall as the reason it failed.
func (u *partUploader) call(fn func() error) error {
	u.progress()
	u.active.Add(1)
	err := fn()
	u.active.Add(-1)
	u.progress()
	if err != nil {
		if cause := context.Cause(u.ctx); errors.Is(cause, storage.ErrWriteStalled) {
			return fmt.Errorf("%w: %w", cause, err)
		}
	}
	return err
}

func (u *partUploader) progress() { u.last.Store(time.Now().UnixNano()) }

// watch ends every call once one has gone the stall timeout without progress.
func (u *partUploader) watch() {
	limit := u.stall + time.Duration(u.extra.Load())
	idle := time.Since(time.Unix(0, u.last.Load()))
	if u.active.Load() > 0 && idle >= limit {
		u.fail(fmt.Errorf("%w after %s without progress", storage.ErrWriteStalled, limit))
		return
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	if !u.stopped {
		u.timer.Reset(min(max(limit-idle, time.Millisecond), limit))
	}
}

func (u *partUploader) fail(err error) {
	u.mu.Lock()
	if u.err == nil {
		u.err = err
	}
	u.cond.Broadcast()
	u.mu.Unlock()
	u.cancel(err)
}

// failed is the first part's failure, if one has failed.
func (u *partUploader) failed() error {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.err
}

// flush waits for every part queued so far and returns the first failure.
func (u *partUploader) flush() error {
	u.mu.Lock()
	u.closed = true
	u.cond.Broadcast()
	u.mu.Unlock()
	u.wg.Wait()
	return u.failed()
}

// commit publishes parts 1 to parts once every one has been sent.
func (u *partUploader) commit(parts int) (storage.ObjectInfo, error) {
	if err := u.flush(); err != nil {
		return storage.ObjectInfo{}, err
	}
	u.extra.Store(int64(time.Duration(parts/100) * time.Second))
	var info storage.ObjectInfo
	err := u.call(func() error {
		var err error
		info, err = u.p.Commit(u.ctx, parts)
		return err
	})
	u.stop()
	return info, err
}

// abort discards every part sent, within ctx.
func (u *partUploader) abort(ctx context.Context) error {
	u.fail(errFillAborted)
	err := u.p.Abort(ctx)
	u.wg.Wait()
	u.stop()
	return err
}

// stop ends the watchdog and the uploader's context.
func (u *partUploader) stop() {
	u.mu.Lock()
	u.stopped = true
	if u.timer != nil {
		u.timer.Stop()
	}
	u.mu.Unlock()
	u.cancel(nil)
}

// progressReader marks progress on every read of a part's bytes.
type progressReader struct {
	io.ReadSeeker
	u *partUploader
}

func (r *progressReader) Read(p []byte) (int, error) {
	n, err := r.ReadSeeker.Read(p)
	r.u.progress()
	return n, err
}
