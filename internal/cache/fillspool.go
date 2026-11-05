package cache

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"sync"
	"sync/atomic"
	"time"

	"go.opentelemetry.io/otel/metric"
)

// ErrSpoolFull is returned when a cold file cannot be held on local disk for
// the checks that read it: the spool budget is taken by other fills, or the
// disk refused the write. It says nothing about the file or its upstream, so it
// is never a refusal, and a retry may succeed.
var ErrSpoolFull error = spoolFull{}

type spoolFull struct{}

func (spoolFull) Error() string { return "cache: no room on local disk to check the file" }

// TransferTerminator names a limit of kurra's own as what ended the transfer.
func (spoolFull) TransferTerminator() string { return "limit" }

// spoolError is a write to the spool that the disk refused. It matches
// ErrSpoolFull: the fill fails for this attempt only.
type spoolError struct{ err error }

func (e *spoolError) Error() string { return "cache: spool: " + e.err.Error() }

func (e *spoolError) Unwrap() error { return e.err }

func (e *spoolError) Is(target error) bool { return target == ErrSpoolFull }

func (e *spoolError) TransferTerminator() string { return "limit" }

// errSpoolNeverFits is ErrSpoolFull for a file whose checks read its bytes and
// that is larger than the spool admits at all.
var errSpoolNeverFits error = &spoolError{err: errors.New("the file is larger than the spool admits")}

// Why the spool took none of a write.
var (
	errSpoolOverBudget = errors.New("cache: the spool budget is in use")
	errSpoolOverCap    = errors.New("cache: the file is larger than one spool holds")
	errSpoolClosed     = errors.New("cache: the spool takes no more writes")
)

// spoolSmallBytes is the memory a spool starts with for a file that may be
// small: most package files fit, and a file that outgrows it moves to
// spoolBufferBytes, then to disk.
const spoolSmallBytes = 32 << 10

// fillSpool is the one local copy of a cold file's bytes. A fill writes it
// once, as they arrive from the upstream; the checks read it by its path; the
// parts sent to storage are sections of it; and once the file is committed,
// every request that waited on the fill reads it from here. The writes and
// the sections come from the fill alone.
//
// A file that fits in spoolBufferBytes stays in memory, and the spool file is
// created only when the bytes outgrow it or a check asks for a path: most
// package files never touch the disk. A pinned fill's file, which requests
// tail (see fillTail), is created before its first byte. Everything the spool holds counts
// against the spool budget until the last reader closes: the capacity of its
// memory and write buffers, not just the bytes in them, and the bytes on disk.
type fillSpool struct {
	dir string
	// size is the file's length when the upstream said, else -1.
	size int64
	// mem holds the bytes until the file exists. A part sent from it
	// (memShared) keeps it until the spool is released; otherwise it is given
	// back once the file holds its bytes.
	mem       *[]byte
	memShared bool
	f         *os.File
	w         *bufio.Writer // in front of f
	n         int64         // bytes written
	max       int64
	budget    *spoolBudget
	// tenant is whose file it is, and share that tenant's count in budget,
	// taken at the first charge.
	tenant string
	share  *atomic.Int64
	// writeTime records each write to the file, when set.
	writeTime metric.Float64Histogram
	// ctx and wait bound how long a write waits for room in budget.
	ctx  context.Context
	wait time.Duration
	// reserved is the part of held taken at admission and not yet used.
	reserved int64
	done     bool // the fill writes no more
	// partial is set once the fill stops copying to the spool, which then no
	// longer holds the whole file.
	partial bool
	// serving counts the bytes of the spools being read after their commit.
	serving *atomic.Int64
	// tail, set for a pinned fill, is told what each flush makes readable;
	// flushedAt is when the last flush was.
	tail      *fillTail
	flushedAt time.Time

	mu sync.Mutex
	// held is what is taken from budget. The fill alone changes it while it
	// writes; after that, only under mu.
	held      int64
	refs      int // the fill's own hold, then each reader's
	served    bool
	unlinked  bool
	discarded bool
}

// spoolMemory and spoolMemorySmall hold the memory buffers of spools that are
// done with them, and spoolWriters their write buffers.
var (
	spoolMemory = sync.Pool{New: func() any {
		b := make([]byte, 0, spoolBufferBytes)
		return &b
	}}
	spoolMemorySmall = sync.Pool{New: func() any {
		b := make([]byte, 0, spoolSmallBytes)
		return &b
	}}
	spoolWriters = sync.Pool{New: func() any { return bufio.NewWriterSize(nil, spoolBufferBytes) }}
)

func takeSpoolMemory(capacity int) *[]byte {
	if capacity <= spoolSmallBytes {
		return spoolMemorySmall.Get().(*[]byte)
	}
	return spoolMemory.Get().(*[]byte)
}

func putSpoolMemory(b *[]byte) {
	*b = (*b)[:0]
	switch cap(*b) {
	case spoolSmallBytes:
		spoolMemorySmall.Put(b)
	case spoolBufferBytes:
		spoolMemory.Put(b)
	}
}

// newFillSpool returns a spool for a file of size bytes (-1 when unknown)
// whose file, if it needs one, is created in dir ("" for the system's temp
// directory). Its fill holds it once.
func newFillSpool(dir string, budget *spoolBudget, maxBytes, size int64, serving *atomic.Int64) *fillSpool {
	return &fillSpool{dir: dir, size: size, max: maxBytes, budget: budget, ctx: context.Background(), serving: serving, refs: 1}
}

// spoolNeed is what a spool holds for a file of size bytes (-1 when unknown,
// when it starts small).
func spoolNeed(size int64) int64 {
	switch {
	case size <= spoolSmallBytes:
		return spoolSmallBytes
	case size <= spoolBufferBytes:
		return spoolBufferBytes
	}
	return size + spoolBufferBytes
}

// admit reserves what the file needs before its first byte, waiting up to
// wait until ctx ends. Its later writes wait as long for more.
func (s *fillSpool) admit(ctx context.Context, wait time.Duration) bool {
	s.ctx, s.wait = ctx, wait
	need := spoolNeed(s.size)
	if !s.budget.admit(ctx, need, wait, s.shareIn()) {
		return false
	}
	s.held, s.reserved = need, need
	return true
}

// charge takes n more bytes for what the spool holds: from what admission
// reserved, then from the budget, waiting for room.
func (s *fillSpool) charge(n int64) bool {
	if s.reserved >= n {
		s.reserved -= n
		return true
	}
	extra := n - s.reserved
	wait := s.wait
	if s.budget != nil && s.held+extra > s.budget.limit {
		// Only other fills' bytes can make room, and they could not make enough.
		wait = 0
	}
	if !s.budget.reserveWait(s.ctx, extra, wait, s.shareIn()) {
		return false
	}
	s.held += extra
	s.reserved = 0
	return true
}

// shareIn is the spool's tenant's count in its budget.
func (s *fillSpool) shareIn() *atomic.Int64 {
	if s.share == nil {
		s.share = s.budget.shareOf(s.tenant)
	}
	return s.share
}

// uncharge gives n of the held bytes back. s.mu must be held once the spool
// may have readers.
func (s *fillSpool) uncharge(n int64) {
	s.held -= n
	s.budget.releaseAs(n, s.share)
}

// open creates the spool file and writes the bytes held in memory to it. The
// memory is given back unless a part was sent from it.
func (s *fillSpool) open() error {
	var inMem int64
	if s.mem != nil {
		inMem = int64(len(*s.mem))
	}
	if !s.charge(inMem + spoolBufferBytes) {
		return errSpoolOverBudget
	}
	f, err := os.CreateTemp(s.dir, "kurra-fill-*")
	if err != nil {
		return &spoolError{err}
	}
	w := spoolWriters.Get().(*bufio.Writer)
	if s.writeTime != nil {
		w.Reset(timedWriter{w: f, h: s.writeTime, attrs: metric.WithAttributes(tenantAttr(s.tenant))})
	} else {
		w.Reset(f)
	}
	s.f, s.w = f, w
	if s.mem == nil {
		return nil
	}
	if _, err := w.Write(*s.mem); err != nil {
		return &spoolError{err}
	}
	if !s.memShared {
		s.uncharge(int64(cap(*s.mem)))
		putSpoolMemory(s.mem)
		s.mem = nil
	}
	return nil
}

// toMemory makes room in memory for k more bytes, moving them to a larger
// buffer when the first is full. It reports false when the file belongs on
// disk instead, and errSpoolOverBudget when the budget has no room.
func (s *fillSpool) toMemory(k int) (bool, error) {
	have := 0
	if s.mem != nil {
		have = len(*s.mem)
		if have+k <= cap(*s.mem) {
			return true, nil
		}
	}
	need := have + k
	if need > spoolBufferBytes || s.size > spoolBufferBytes {
		return false, nil
	}
	capacity := spoolBufferBytes
	if need <= spoolSmallBytes && s.size <= spoolSmallBytes {
		capacity = spoolSmallBytes
	}
	if !s.charge(int64(capacity)) {
		return false, errSpoolOverBudget
	}
	b := takeSpoolMemory(capacity)
	if s.mem != nil {
		*b = append(*b, *s.mem...)
		s.uncharge(int64(cap(*s.mem)))
		putSpoolMemory(s.mem)
	}
	s.mem = b
	return true, nil
}

// doneWriting gives the write buffer back once the fill will write and check
// no more. The spool's readers never use it.
func (s *fillSpool) doneWriting() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.done = true
	if s.w != nil {
		s.w.Reset(nil)
		spoolWriters.Put(s.w)
		s.w = nil
		s.uncharge(spoolBufferBytes)
	}
	if s.reserved > 0 {
		s.uncharge(s.reserved)
		s.reserved = 0
	}
}

// write appends p, or takes none of it: errSpoolOverCap past the per-file
// cap, errSpoolOverBudget when the budget has no room for it, and a spoolError
// when the disk refuses it.
func (s *fillSpool) write(p []byte) error {
	n := int64(len(p))
	if s.done {
		return errSpoolClosed
	}
	if s.n+n > s.max {
		return errSpoolOverCap
	}
	if s.f == nil {
		ok, err := s.toMemory(len(p))
		if err != nil {
			return err
		}
		if ok {
			*s.mem = append(*s.mem, p...)
			s.n += n
			return nil
		}
		if err := s.open(); err != nil {
			return err
		}
	}
	if !s.charge(n) {
		return errSpoolOverBudget
	}
	if _, err := s.w.Write(p); err != nil {
		return &spoolError{err}
	}
	s.n += n
	return nil
}

// flush makes every byte written readable from the spool. The file is only
// read by this process (or one it starts), through the page cache, so it is
// not synced to disk.
func (s *fillSpool) flush() error {
	switch {
	case s.done:
		return errSpoolClosed
	case s.f == nil:
		return nil
	}
	if err := s.w.Flush(); err != nil {
		return &spoolError{err}
	}
	if s.tail != nil {
		s.flushedAt = time.Now()
		s.tail.advance(s.n)
	}
	return nil
}

// flushForTail makes what a pinned fill wrote readable by its tails: what the
// write buffer has passed to the file at once, and the rest once
// tailFlushEvery has passed since the last flush.
func (s *fillSpool) flushForTail() error {
	if s.tail == nil || s.w == nil {
		return nil
	}
	if time.Since(s.flushedAt) >= tailFlushEvery {
		return s.flush()
	}
	s.tail.advance(s.n - int64(s.w.Buffered()))
	return nil
}

// toDisk makes sure the bytes are in a file, for a check that reads one.
func (s *fillSpool) toDisk() error {
	if s.f == nil {
		if err := s.open(); err != nil {
			return err
		}
	}
	return s.flush()
}

// section is n flushed bytes of the spool from off.
func (s *fillSpool) section(off, n int64) *io.SectionReader {
	if s.f == nil {
		var b []byte
		if s.mem != nil {
			b = (*s.mem)[:s.n]
		}
		return io.NewSectionReader(bytes.NewReader(b), off, n)
	}
	return io.NewSectionReader(s.f, off, n)
}

// partSection is section for a part sent to storage, which may read it after
// the fill has moved on.
func (s *fillSpool) partSection(off, n int64) *io.SectionReader {
	if s.f == nil {
		s.memShared = true
	}
	return s.section(off, n)
}

// readAt fills p with flushed bytes of the spool from off.
func (s *fillSpool) readAt(p []byte, off int64) error {
	if _, err := s.section(off, int64(len(p))).ReadAt(p, 0); err != nil {
		return &spoolError{err}
	}
	return nil
}

// ready implements spooledFile.
func (s *fillSpool) ready() (string, bool) {
	if s == nil || s.partial || s.toDisk() != nil {
		return "", false
	}
	return s.f.Name(), true
}

// serve moves the spool's bytes from the fill's budget to to, the budget of
// committed files being read, and reports false, moving nothing, when to has
// no room for them.
func (s *fillSpool) serve(to *spoolBudget) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.served {
		return true
	}
	share := to.shareOf(s.tenant)
	if !to.reserveAs(s.held, share) {
		return false
	}
	s.budget.releaseAs(s.held, s.share)
	s.budget, s.share, s.served = to, share, true
	s.serving.Add(s.held)
	return true
}

// reader returns a reader of the first size bytes that holds the spool open
// until it is closed, or until it moves to storage (see spoolReader). Only a
// stored fill session asks for one.
func (s *fillSpool) reader(size int64, leave spoolLeave) *spoolReader {
	s.mu.Lock()
	s.refs++
	s.mu.Unlock()
	return &spoolReader{sr: s.section(0, size), s: s, leave: leave, opened: time.Now()}
}

// hold takes one more hold on the spool for a request tailing it, unless the
// spool has been let go.
func (s *fillSpool) hold() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.discarded || s.refs == 0 {
		return false
	}
	s.refs++
	return true
}

// unlink removes the file's name, if there is a file. Readers already holding
// it keep reading.
func (s *fillSpool) unlink() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.unlinkLocked()
}

func (s *fillSpool) unlinkLocked() {
	if !s.unlinked && s.f != nil {
		s.unlinked = true
		_ = os.Remove(s.f.Name())
	}
}

// discard gives back the file, the memory and their budget while the fill
// still holds the spool, for a fill that no longer needs its bytes: nothing
// may read them after. The spool's own release then has nothing left to free.
func (s *fillSpool) discard() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.discardLocked()
}

func (s *fillSpool) discardLocked() {
	if s.discarded {
		return
	}
	s.discarded, s.done = true, true
	if s.w != nil {
		s.w.Reset(nil)
		spoolWriters.Put(s.w)
		s.w = nil
	}
	if s.f != nil {
		_ = s.f.Close()
		s.unlinkLocked()
	}
	if s.mem != nil {
		putSpoolMemory(s.mem)
		s.mem = nil
	}
	if s.served {
		s.serving.Add(-s.held)
	}
	s.uncharge(s.held)
}

// release drops one hold. The last closes the file and gives its bytes back
// to the budget.
func (s *fillSpool) release() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.refs--
	if s.refs == 0 {
		s.discardLocked()
	}
}

// timedWriter records how long each write to w takes.
type timedWriter struct {
	w     io.Writer
	h     metric.Float64Histogram
	attrs metric.RecordOption
}

func (t timedWriter) Write(p []byte) (int, error) {
	start := time.Now()
	n, err := t.w.Write(p)
	t.h.Record(context.Background(), time.Since(start).Seconds(), t.attrs)
	return n, err
}

// spoolServeFor is how long a reader keeps a committed file's spool before it
// reads the rest from storage, so a slow client does not hold local disk.
const spoolServeFor = 30 * time.Second

// spoolLeave is how a reader of a committed file moves to storage: open
// reopens the stored object from an offset, if the store reads from one, and
// says it is still the object committed; it moves once it has read for after,
// or while pressed reports that the spool is short of room. A nil open never
// moves.
type spoolLeave struct {
	open    func(off int64) (io.ReadCloser, bool)
	after   time.Duration
	pressed func() bool
}

// spoolReader is a committed file read back from its fill's spool. Once it
// has held the spool for spoolServeFor, or while the spool is short of room,
// it reads the rest from storage and gives the spool back.
type spoolReader struct {
	sr     *io.SectionReader
	s      *fillSpool
	off    int64
	leave  spoolLeave
	opened time.Time
	rc     io.ReadCloser // the rest from storage, once moved
	once   sync.Once
}

func (r *spoolReader) Read(p []byte) (int, error) {
	if r.rc == nil && r.leave.open != nil && (time.Since(r.opened) >= r.leave.after || r.leave.pressed()) {
		r.moveToStorage()
	}
	var n int
	var err error
	if r.rc != nil {
		n, err = r.rc.Read(p)
	} else {
		n, err = r.sr.Read(p)
	}
	r.off += int64(n)
	return n, err
}

// moveToStorage reads the rest from storage and gives the spool back, or
// stays on the spool for good when storage cannot be read from here.
func (r *spoolReader) moveToStorage() {
	rc, ok := r.leave.open(r.off)
	if !ok {
		r.leave.open = nil
		return
	}
	r.rc = rc
	r.once.Do(r.s.release)
}

func (r *spoolReader) Close() error {
	if r.rc != nil {
		_ = r.rc.Close()
	}
	r.once.Do(r.s.release)
	return nil
}
