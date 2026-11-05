package cache

import (
	"bytes"
	"context"
	"crypto/sha1" //nolint:gosec // the catalog records sha1 as clients address it
	"crypto/sha256"
	"crypto/sha512"
	"errors"
	"fmt"
	"hash"
	"io"
	"log/slog"
	"math"
	"sync"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"

	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/storage"
)

const (
	// defaultStorageDirectFills caps the fills on one replica that send a file
	// to storage from memory rather than from the spool.
	defaultStorageDirectFills = 16
	// directBuffers is the parts a storage-direct fill holds in memory at
	// once: the first, which a store may keep until the commit, one being sent
	// and one being filled.
	directBuffers = 3
	// fillReadBytes is how much of the upstream body one read takes.
	fillReadBytes = 32 << 10
	// fillAbortTimeout bounds discarding what a fill that is not committed
	// sent to storage, and fillAbortStopTimeout the same once the fill stop
	// context has ended, inside the shutdown's flush reserve.
	fillAbortTimeout     = 30 * time.Second
	fillAbortStopTimeout = 3 * time.Second
)

// fillReadBuffers holds the upstream read buffers of fills that have read
// their body. What a fill reads is copied out before its next read, so
// nothing refers to a buffer once it is back.
var fillReadBuffers = sync.Pool{New: func() any {
	b := make([]byte, fillReadBytes)
	return &b
}}

// fillWriter is where a cold fill puts the upstream's bytes, each written once
// and hashed as it is: the spool, which the checks and the waiting requests
// read, and parts of the pending object sent to storage as each fills. The
// object appears under its key only at commit, which the fill calls once every
// check has passed; on every other path it is aborted.
//
// When the spool cannot hold the file (its budget is taken, or the file is
// larger than one spool holds), a file judged only by its digests carries on
// as a storage-direct fill: the rest of it goes to storage from a few parts
// held in memory, and the waiting requests read it back from storage once it
// is committed. A file whose checks read its bytes from disk fails instead
// with ErrSpoolFull, unless it is larger than one spool holds, when it is
// stored without being checked on its bytes, as before the spool held the
// whole file.
//
// A fill that requests may tail (see mayTail) is pinned to the spool once it
// is admitted: its cap is the spool's admission limit rather than the per-file
// cap, its file is on disk from the start, and it never goes storage-direct
// part way, failing instead. One that is not admitted is filled as any other.
//
// A store that cannot commit (no storage.Committer) is written from the spool
// to a staging key after the checks, and promoted.
type fillWriter struct {
	g          *Gateway
	ctx        context.Context
	store      storage.Store
	key        string
	tenant     string
	ecosystem  string
	needsBytes bool

	spool    *fillSpool
	pending  storage.PendingObject
	parts    *partUploader
	partSize int64

	// direct is set once the rest of the file goes to storage from memory;
	// pinned while the whole file stays on the spool for its tails.
	direct bool
	pinned bool
	slot   bool
	buf    []byte        // the part being filled in memory
	bufs   chan struct{} // one per part held in memory

	// spoolParts counts the parts sent from the spool that have not
	// returned; once the fill is direct (spoolLeft), the last of them gives
	// the spool back.
	spoolMu    sync.Mutex
	spoolParts int
	spoolLeft  bool
	// first is part 1 copied to memory when the fill went direct after
	// sending it from the spool, sent again from here once nothing reads the
	// spool.
	first []byte

	n         int64 // bytes written
	partStart int64 // where the part being filled starts
	nextPart  int
	h256      hash.Hash
	h1        hash.Hash
	h512      hash.Hash

	committed bool
	handed    bool
}

// newFillWriter starts the fill of a file of size bytes, -1 when the
// upstream did not say. A file known to be larger than one spool holds goes
// to storage from memory from its first byte, unless pin asks for the spool
// and it admits the file.
func (g *Gateway) newFillWriter(ctx context.Context, store storage.Store, key, tenant string, adapter registry.Adapter, art registry.Artifact, size int64, pin bool) (*fillWriter, error) {
	spool := newFillSpool(g.spoolDir, g.spoolBudget, g.spoolMaxFile, size, &g.spoolServing)
	spool.tenant, spool.writeTime = tenant, g.spoolWriteDuration
	w := &fillWriter{
		g: g, ctx: ctx, store: store, key: key, tenant: tenant, ecosystem: art.Ecosystem, needsBytes: g.judgesBytes(adapter, art),
		spool: spool, partSize: math.MaxInt64, nextPart: 1,
		h256: sha256.New(), h1: sha1.New(), h512: sha512.New(), //nolint:gosec // see the crypto/sha1 import comment // nosemgrep: go.lang.security.audit.crypto.use_of_weak_crypto.use-of-sha1
	}
	if c, ok := storage.CommitterOf(store); ok {
		p, err := c.Begin(ctx, key, size)
		if err != nil {
			spool.doneWriting()
			spool.release()
			return nil, storageFailure("write", err)
		}
		w.pending, w.partSize = p, p.PartSize()
		w.parts = newPartUploader(ctx, p, durationOrNegative(g.storageWriteStall, defaultStorageWriteStallTimeout), g.partWorkers)
	}
	// A file with no room on the spool is sent to storage from memory, or
	// refused, before its first byte.
	wait := durationOrNegative(g.spoolWait, defaultSpoolWait)
	admitted := pin && spool.admit(ctx, wait)
	var err error
	switch {
	case admitted:
		w.pinned = true
		spool.max = math.MaxInt64
		if g.spoolBudget != nil {
			spool.max = g.spoolBudget.admitLimit()
		}
		if err = spool.toDisk(); errors.Is(err, errSpoolOverBudget) {
			err = ErrSpoolFull
		}
	case size > g.spoolMaxFile:
		err = w.goDirect(true)
	case pin || !spool.admit(ctx, wait):
		err = w.goDirect(false)
		if w.needsBytes && errors.Is(err, ErrSpoolFull) && g.spoolBudget != nil && spoolNeed(size) > g.spoolBudget.admitLimit() {
			err = errSpoolNeverFits
		}
	}
	switch {
	case errors.Is(err, errSpoolNeverFits):
		g.countRefusal(ctx, tenant, art.Ecosystem, "spool_never_fits")
	case errors.Is(err, ErrSpoolFull):
		g.countRefusal(ctx, tenant, art.Ecosystem, "spool_full")
	}
	if err != nil {
		w.close()
		return nil, err
	}
	return w, nil
}

// copyFrom writes body to its end. A failure is the upstream's when reading
// body failed, else the spool's or storage's.
func (w *fillWriter) copyFrom(body io.Reader) error {
	bp := fillReadBuffers.Get().(*[]byte)
	defer fillReadBuffers.Put(bp)
	buf := *bp
	for {
		if w.parts != nil {
			if err := w.parts.failed(); err != nil {
				return storageFailure("write", err)
			}
		}
		n, err := body.Read(buf)
		if n > 0 {
			if werr := w.write(buf[:n]); werr != nil {
				return werr
			}
		}
		if err == io.EOF {
			return w.finish()
		}
		if err != nil {
			return fmt.Errorf("cache: fetch upstream: %w", err)
		}
	}
}

func (w *fillWriter) write(p []byte) error {
	for len(p) > 0 {
		chunk := p[:min(int64(len(p)), w.partSize-(w.n-w.partStart))]
		if err := w.put(chunk); err != nil {
			return err
		}
		if w.pinned {
			if err := w.spool.flushForTail(); err != nil {
				return err
			}
		}
		_, _ = w.h256.Write(chunk)
		_, _ = w.h1.Write(chunk)
		_, _ = w.h512.Write(chunk)
		w.n += int64(len(chunk))
		p = p[len(chunk):]
		if w.n-w.partStart == w.partSize {
			if err := w.endPart(); err != nil {
				return err
			}
		}
	}
	return nil
}

// put stores chunk, which fits in the part being filled.
func (w *fillWriter) put(chunk []byte) error {
	if !w.direct {
		err := w.spool.write(chunk)
		if err == nil {
			return nil
		}
		overCap := errors.Is(err, errSpoolOverCap)
		if !overCap && !errors.Is(err, errSpoolOverBudget) {
			return err
		}
		if w.pinned {
			w.g.countRefusal(w.ctx, w.tenant, w.ecosystem, "spool_full")
			return ErrSpoolFull
		}
		if err := w.goDirect(overCap); err != nil {
			if errors.Is(err, ErrSpoolFull) {
				w.g.countRefusal(w.ctx, w.tenant, w.ecosystem, "spool_full")
			}
			return err
		}
	}
	if w.buf == nil {
		if err := w.takeBuffer(); err != nil {
			return err
		}
	}
	copy(w.buf[w.n-w.partStart:], chunk)
	return nil
}

// goDirect sends the rest of the file to storage from memory, or refuses with
// ErrSpoolFull.
func (w *fillWriter) goDirect(overCap bool) error {
	if (w.needsBytes && !overCap) || w.pending == nil || !w.g.directSlots.tryTake(w.tenant) {
		w.g.spoolRefused.Add(w.ctx, 1, metric.WithAttributes(tenantAttr(w.tenant), attribute.String("ecosystem", w.ecosystem), attribute.String("kind", "refused")))
		return ErrSpoolFull
	}
	w.g.spoolRefused.Add(w.ctx, 1, metric.WithAttributes(tenantAttr(w.tenant), attribute.String("ecosystem", w.ecosystem), attribute.String("kind", "storage_direct")))
	w.slot, w.direct, w.spool.partial = true, true, true
	w.bufs = make(chan struct{}, directBuffers)
	if err := w.spool.flush(); err != nil && !errors.Is(err, errSpoolClosed) {
		return err
	}
	// Part 1, which a store may read again until the commit, is copied to
	// memory to be sent again once the parts reading the spool have returned,
	// and the part being filled moves to memory.
	if w.partStart > 0 {
		if err := w.takeBuffer(); err != nil {
			return err
		}
		w.first, w.buf = w.buf[:w.partSize], nil
		if err := w.spool.readAt(w.first, 0); err != nil {
			return err
		}
	}
	if have := w.n - w.partStart; have > 0 {
		if err := w.takeBuffer(); err != nil {
			return err
		}
		if err := w.spool.readAt(w.buf[:have], w.partStart); err != nil {
			return err
		}
	}
	w.spool.doneWriting()
	w.spoolMu.Lock()
	w.spoolLeft = true
	last := w.spoolParts == 0
	w.spoolMu.Unlock()
	if last {
		w.leaveSpool()
	}
	return nil
}

// spoolPartSent is a part read from the spool returning. The last one after
// the fill went direct gives the spool back.
func (w *fillWriter) spoolPartSent() {
	w.spoolMu.Lock()
	w.spoolParts--
	last := w.spoolLeft && w.spoolParts == 0
	w.spoolMu.Unlock()
	if last {
		w.leaveSpool()
	}
}

// leaveSpool gives the spool's memory, disk and budget back once nothing
// reads it, sending part 1 again from memory where it was sent from the
// spool.
func (w *fillWriter) leaveSpool() {
	if w.first != nil {
		w.parts.send(partJob{n: 1, r: bytes.NewReader(w.first), size: int64(len(w.first))})
	}
	w.spool.discard()
}

// takeBuffer waits for room to hold another part in memory.
func (w *fillWriter) takeBuffer() error {
	select {
	case w.bufs <- struct{}{}:
	case <-w.parts.ctx.Done():
		if err := w.parts.failed(); err != nil {
			return storageFailure("write", err)
		}
		return w.ctx.Err()
	}
	w.buf = make([]byte, w.partSize)
	return nil
}

// endPart sends the part being filled.
func (w *fillWriter) endPart() error {
	size := w.n - w.partStart
	switch {
	case w.pending == nil:
	case w.direct:
		var sent func()
		if w.nextPart > 1 {
			sent = func() { <-w.bufs }
		}
		w.parts.send(partJob{n: w.nextPart, r: bytes.NewReader(w.buf[:size]), size: size, sent: sent})
		w.buf = nil
	default:
		if err := w.spool.flush(); err != nil {
			return err
		}
		w.spoolMu.Lock()
		w.spoolParts++
		w.spoolMu.Unlock()
		w.parts.send(partJob{n: w.nextPart, r: w.spool.partSection(w.partStart, size), size: size, sent: w.spoolPartSent})
	}
	w.partStart += size
	w.nextPart++
	return nil
}

// finish sends the last part and leaves the spool readable for the checks: on
// disk when they read a file, so a disk that refuses it fails the fill rather
// than the check.
func (w *fillWriter) finish() error {
	if w.pending != nil && w.n > w.partStart {
		if err := w.endPart(); err != nil {
			return err
		}
	}
	switch {
	case w.direct:
		return nil
	case w.needsBytes:
		err := w.spool.toDisk()
		if errors.Is(err, errSpoolOverBudget) {
			w.g.spoolRefused.Add(w.ctx, 1, metric.WithAttributes(tenantAttr(w.tenant), attribute.String("ecosystem", w.ecosystem), attribute.String("kind", "refused")))
			w.g.countRefusal(w.ctx, w.tenant, w.ecosystem, "spool_full")
			return ErrSpoolFull
		}
		return err
	}
	return w.spool.flush()
}

// spooled is the file for the checks that read it from disk.
func (w *fillWriter) spooled() spooledFile { return w.spool }

// digests are the hashes of every byte written.
func (w *fillWriter) digests() *fileDigests {
	return &fileDigests{sha1: w.h1.Sum(nil), sha256: w.h256.Sum(nil), sha512: w.h512.Sum(nil)}
}

// commit publishes the file under its key. The fill calls it only once every
// check has passed.
func (w *fillWriter) commit() (storage.ObjectInfo, error) {
	if w.pending == nil {
		return w.stageAndPromote()
	}
	parts := w.nextPart - 1
	kind := "put"
	if parts > 1 {
		kind = "multipart"
	}
	start := time.Now()
	info, err := w.parts.commit(parts)
	w.g.commitDuration.Record(w.ctx, time.Since(start).Seconds(), metric.WithAttributes(tenantAttr(w.tenant), attribute.String("ecosystem", w.ecosystem), attribute.String("kind", kind)))
	if err != nil {
		return storage.ObjectInfo{}, storageFailure("write", err)
	}
	w.committed = true
	info.Size = w.n
	return info, nil
}

// stageAndPromote writes the spool to a staging key and promotes it to the
// file's key, for a store that cannot commit.
func (w *fillWriter) stageAndPromote() (storage.ObjectInfo, error) {
	staged := pendingKey(w.key)
	_, err := w.g.watchedPut(w.ctx, w.store, staged, w.spool.section(0, w.n))
	if err == nil {
		err = w.g.promote(w.ctx, w.store, staged, w.key, w.tenant, w.ecosystem)
	}
	if err != nil {
		cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(w.ctx), stagedCleanupTimeout)
		defer cancel()
		if derr := w.store.Delete(cleanupCtx, staged); derr != nil {
			slog.ErrorContext(w.ctx, "could not remove a staged file", "ecosystem", w.ecosystem, "key", staged, "err", derr)
		}
		return storage.ObjectInfo{}, storageFailure("write", err)
	}
	w.committed = true
	return storage.ObjectInfo{Size: w.n}, nil
}

// handOff gives the committed file's spool to the requests waiting on the
// fill, or nil when they read the file from storage.
func (w *fillWriter) handOff() *fillSpool {
	if w.direct {
		return nil
	}
	w.spool.doneWriting()
	if !w.spool.serve(w.g.serveBudget) {
		// No room to serve it from here: the requests read it from storage.
		return nil
	}
	w.handed = true
	return w.spool
}

// close aborts what a fill that is not committed sent, and releases the
// fill's hold on its spool unless the spool was handed off.
func (w *fillWriter) close() {
	if !w.committed && w.parts != nil {
		d := fillAbortTimeout
		if w.ctx.Err() != nil {
			d = fillAbortStopTimeout
		}
		ctx, cancel := context.WithTimeout(context.WithoutCancel(w.ctx), d)
		if err := w.parts.abort(ctx); err != nil {
			slog.WarnContext(w.ctx, "could not abort a fill's upload; the upload sweep removes it", "ecosystem", w.ecosystem, "key", w.key, "err", err)
		}
		cancel()
	}
	if !w.committed && w.n > 0 {
		w.g.fillDiscarded.Add(w.ctx, w.n, metric.WithAttributes(tenantAttr(w.tenant), attribute.String("ecosystem", w.ecosystem)))
	}
	if w.slot {
		w.g.directSlots.release(w.tenant)
	}
	w.spool.doneWriting()
	w.spool.unlink()
	if !w.handed {
		w.spool.release()
	}
}

// WithFillParts sets how a cold fill sends its file to storage: at most
// direct fills on this replica at once from memory rather than from the spool
// (each holding three parts), and at most workers parts of one fill at once.
// A tenant running half the storage-direct fills starts another only while a
// quarter or more are free. A storage-direct fill is still checked before it
// commits; it is not a fetch mode. Zero or negative keeps a value's default: direct
// from StorageDirectFillsFor the Go memory limit New finds, workers 4.
func WithFillParts(direct, workers int) Option {
	return func(g *Gateway) {
		if direct > 0 {
			g.directSlots = newTenantSlots(direct)
		}
		if workers > 0 {
			g.partWorkers = workers
		}
	}
}
