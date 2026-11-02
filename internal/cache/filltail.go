package cache

import (
	"context"
	"io"
	"sync"
	"time"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/storage"
)

// A request whose client checks a cold file against a digest it already holds
// may tail the file's fill: read the fill's spool as the bytes arrive rather
// than wait for the commit. The fill itself is unchanged. It runs every check
// before it commits, and a fill that does not commit cuts every tailing stream
// short of the file's length, which the client would refuse anyway.

const (
	// tailOffFor is how long a file whose pinned fill did not commit is filled
	// with no tail, so the next fill can go to storage from memory and still
	// store it.
	tailOffFor      = time.Hour
	tailOffPerShard = 256
	// tailFlushEvery is the longest a pinned fill keeps written bytes from the
	// requests tailing it. Its write buffer passes them on at least every
	// spoolBufferBytes.
	tailFlushEvery = 200 * time.Millisecond
)

// mayTail reports whether a fill of art, size bytes long (-1 when the upstream
// did not say), may be tailed: the size is known and more than a spool holds
// in memory, the client checks the bytes (registry.ClientVerifier), nothing
// reads facts from the file before it is served, no require signature or
// attestation policy judges it, and no pinned fill of key failed within
// tailOffFor. art is the fill's own, with its expected digest looked up.
// Checks of kurra's own that only refuse a file that fails them still run
// before the commit, and cut the tails short when they do. A file small
// enough to stay in memory arrives too soon for a tail to matter.
func (g *Gateway) mayTail(ctx context.Context, principal auth.Principal, key string, art registry.Artifact, adapter registry.Adapter, size int64) bool {
	if size <= spoolBufferBytes || g.tailOff(key) {
		return false
	}
	cv, ok := adapter.(registry.ClientVerifier)
	if !ok || !cv.ClientVerifies(art) {
		return false
	}
	if _, describes := describerFor(adapter, art); describes {
		return false
	}
	return !g.policyJudgesBytes(ctx, principal, art, adapter)
}

// tailOff reports whether a pinned fill of key failed within tailOffFor.
func (g *Gateway) tailOff(key string) bool {
	until, ok := g.tailOffUntil.Load(key)
	return ok && time.Now().Before(until)
}

// turnTailOff fills key with no tail for tailOffFor.
func (g *Gateway) turnTailOff(key string) {
	g.tailOffUntil.StoreBounded(key, time.Now().Add(tailOffFor), tailOffPerShard)
}

// fillTail is a pinned fill's spool file as its bytes become readable, for the
// requests tailing it. Only the fill advances it.
type fillTail struct {
	s     *fillSession
	spool *fillSpool
	size  int64

	mu      sync.Mutex
	flushed int64
	more    chan struct{} // closed, and replaced, each time flushed grows
	// end is closed once the fill has failed (err says why) or the session
	// has ended; the fill closes it on failure before it gives anything back,
	// and finishFill in any case.
	end   chan struct{}
	ended bool
	err   error
}

func newFillTail(s *fillSession, spool *fillSpool, size int64) *fillTail {
	return &fillTail{s: s, spool: spool, size: size, more: make(chan struct{}), end: make(chan struct{})}
}

// stop ends the tail: with err for a fill that will not commit, nil once the
// session has ended.
func (t *fillTail) stop(err error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if !t.ended {
		t.ended, t.err = true, err
		close(t.end)
	}
}

// stopped reports whether the tail has ended, and with what failure.
func (t *fillTail) stopped() (bool, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.ended, t.err
}

// advance makes the first n bytes readable, and offers the tail to the
// session's requests with the first of them.
func (t *fillTail) advance(n int64) {
	t.mu.Lock()
	if n <= t.flushed {
		t.mu.Unlock()
		return
	}
	first := t.flushed == 0
	t.flushed = n
	close(t.more)
	t.more = make(chan struct{})
	t.mu.Unlock()
	if first {
		t.s.offerTail(t)
	}
}

// readable is how many bytes may be read, and a channel closed once there are
// more.
func (t *fillTail) readable() (int64, <-chan struct{}) {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.flushed, t.more
}

// offerTail lets the requests waiting on s tail t.
func (s *fillSession) offerTail(t *fillTail) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.tailDecided {
		s.tail, s.tailDecided = t, true
		close(s.tailCh)
	}
}

// noTail tells the requests waiting on s that it has no tail, so they wait for
// the commit. A fill that loses its tail to a full spool says so before its
// first byte.
func (s *fillSession) noTail() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.tailDecided {
		s.tailDecided = true
		close(s.tailCh)
	}
}

// takeTail returns s's tail with a hold on its spool for one more request,
// and whether another request reports the upstream's health; nil once the fill
// has failed or ended, or let its spool go.
func (s *fillSession) takeTail() (*fillTail, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ended || s.tail == nil {
		return nil, false
	}
	if ended, _ := s.tail.stopped(); ended || !s.tail.spool.hold() {
		return nil, false
	}
	reported := s.reported
	s.reported = true
	return s.tail, reported
}

// offersTail reports whether s has a tail a request may take now.
func (s *fillSession) offersTail() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ended || s.tail == nil {
		return false
	}
	ended, _ := s.tail.stopped()
	return !ended
}

// stopTail ends s's tail, if it offered one, once s has ended.
func (s *fillSession) stopTail() {
	s.mu.Lock()
	t := s.tail
	s.mu.Unlock()
	if t != nil {
		t.stop(nil)
	}
}

// tailEnd is how the ended fill a tail reads went: committed here, with how
// and from when a reader moves to storage, or else the fill's failure.
func (s *fillSession) tailEnd() (spoolLeave, time.Time, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.ended || s.outcome != fillStored {
		if s.err != nil {
			return spoolLeave{}, time.Time{}, s.err
		}
		return spoolLeave{}, time.Time{}, errNotCommitted
	}
	return s.leave, s.storedAt, nil
}

// serveTail answers a request with t once the controls on art's name pass for
// its own principal, as they run for a request served after the commit. The
// signature and attestation policies have nothing to judge: a fill under
// either is never tailed.
func (g *Gateway) serveTail(ctx context.Context, t *fillTail, principal auth.Principal, art registry.Artifact, adapter registry.Adapter, reported bool) (Delivery, error) {
	r := &tailReader{ctx: ctx, t: t}
	if err := g.checkNameGates(ctx, principal, art, adapter); err != nil {
		_ = r.Close()
		return Delivery{}, err
	}
	return Delivery{Body: r, Tail: true, Info: storage.ObjectInfo{Size: t.size}, HealthReported: reported}, nil
}

// tailReader reads a pinned fill's spool while the fill runs, never past what
// it has flushed, and keeps the file's last byte back until the commit. Once
// the tail ends with the fill's failure, or with a session that ended with
// nothing stored, every read fails, short of the file's length. Once the file
// is committed it reads on to the end, and moves to storage as a committed
// file's spool reader does.
type tailReader struct {
	ctx context.Context
	t   *fillTail
	off int64
	// committed is set once the fill has committed the file; leave and
	// storedAt are how and from when the reader moves to storage.
	committed bool
	leave     spoolLeave
	storedAt  time.Time
	rc        io.ReadCloser // the rest from storage, once moved
	once      sync.Once
}

func (r *tailReader) Read(p []byte) (int, error) {
	for r.rc == nil {
		limit, more, err := r.limit()
		if err != nil {
			return 0, err
		}
		if r.off < limit {
			if r.committed && r.leave.open != nil && (time.Since(r.storedAt) >= r.leave.after || r.leave.pressed()) {
				r.moveToStorage()
				continue
			}
			n, err := r.t.spool.f.ReadAt(p[:min(int64(len(p)), limit-r.off)], r.off)
			r.off += int64(n)
			if n == 0 && err != nil {
				return 0, &spoolError{err}
			}
			return n, nil
		}
		if r.committed {
			return 0, io.EOF
		}
		select {
		case <-more:
		case <-r.t.end:
		case <-r.ctx.Done():
			return 0, r.ctx.Err()
		}
	}
	return r.rc.Read(p)
}

// limit is where the reader may read to, and a channel closed once that may
// have moved.
func (r *tailReader) limit() (int64, <-chan struct{}, error) {
	if !r.committed {
		select {
		case <-r.t.end:
			if _, err := r.t.stopped(); err != nil {
				return 0, nil, err
			}
			leave, at, err := r.t.s.tailEnd()
			if err != nil {
				return 0, nil, err
			}
			r.committed, r.leave, r.storedAt = true, leave, at
		default:
		}
	}
	flushed, more := r.t.readable()
	if !r.committed {
		flushed = min(flushed, r.t.size-1)
	}
	return flushed, more, nil
}

// moveToStorage reads the rest from storage and lets the spool go, or stays
// on the spool for good when storage cannot be read from here.
func (r *tailReader) moveToStorage() {
	rc, ok := r.leave.open(r.off)
	if !ok {
		r.leave.open = nil
		return
	}
	r.rc = rc
	r.letGo()
}

// letGo gives back the reader's hold on the spool and its place among the
// session's requests.
func (r *tailReader) letGo() {
	r.once.Do(func() {
		r.t.spool.release()
		r.t.s.unsubscribe()
	})
}

func (r *tailReader) Close() error {
	if r.rc != nil {
		_ = r.rc.Close()
	}
	r.letGo()
	return nil
}
