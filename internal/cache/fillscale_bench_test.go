package cache

import (
	"context"
	"errors"
	"fmt"
	"hash/maphash"
	"io"
	"log/slog"
	"math/rand/v2"
	"os"
	"runtime"
	"runtime/debug"
	"runtime/metrics"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/loadtest"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/storage"
	"github.com/kurra-dev/kurra/internal/storage/storagetest"
)

// The fill scale harness: keys distinct cold files, each asked for by waiters
// requests at once, spread over replicas gateways that share one object store
// (and, in the lease arms, one lease store). The upstream, each replica's
// network link and the store's requests are paced in real time, so a run
// shows how the wait and the cost of a cold burst grow with the number of
// files, requests and replicas. Each sub-benchmark is one run; use
// BENCHTIME=1x:
//
//	make bench PKG=./internal/cache BENCH='BenchmarkFillScale_' BENCHTIME=1x

const (
	// scaleChunk is the most one upstream read returns, as a fill's read
	// buffer asks for.
	scaleChunk = 32 << 10
	// scalePartSize is the S3 store's part size for a write held back until
	// commit.
	scalePartSize = 5 << 20
	// scaleRetryAfter is the Retry-After a client is given for a full spool or
	// a failed storage write.
	scaleRetryAfter = 5 * time.Second
	scaleStoreRTT   = 5 * time.Millisecond
	scalePartRate   = 100 << 20
	scaleLeaseRTT   = 200 * time.Microsecond
)

// scalePodCap and scalePodDirect are the replica-wide artifact cap and the
// storage-direct cap of a 2 GiB pod, whose Go memory limit is 85% of it.
var (
	scalePodCap    = UpstreamInflightTotalFor(2<<30*85/100, DefaultFillPartBytes)
	scalePodDirect = StorageDirectFillsFor(2<<30*85/100, DefaultFillPartBytes)
)

// How a run's requests reach its replicas.
const (
	// scaleRandom sends each request to any replica, as a round-robin load
	// balancer does.
	scaleRandom = "random"
	// scaleHash sends every request for a file to one replica, by a hash of
	// its key.
	scaleHash = "hash"
	// scaleEvery spreads each file's requests over the replicas in turn, so
	// every replica asks for every file.
	scaleEvery = "every"
)

// scaleShape is one run.
type scaleShape struct {
	keys, waiters, replicas, tenants int
	size                             int64
	lb                               string
	lease                            bool
	// limits keeps the default upstream caps (the rate, the in-flight caps per
	// tenant and host) with scalePodCap as the replica's. Without it there are
	// none, unless total sets a replica cap whose queue waits as long as the
	// run.
	limits bool
	total  int
	// The upstream answers after upstreamRTT and sends each response at
	// connRate; each replica's link carries nicRate. A zero rate is unlimited.
	upstreamRTT       time.Duration
	connRate, nicRate float64
	spoolBudget       int64
	redirect          bool
	// sized has each response state its length; verifies has the client check
	// each file against a digest it already holds; badDigest gives every
	// request a digest the bytes do not match.
	sized, verifies, badDigest bool
	// A client tries attempts times, each for at most timeout, waiting as its
	// answer's Retry-After says between them, until the run ends at runFor.
	attempts int
	timeout  time.Duration
	runFor   time.Duration
}

func (sh scaleShape) withDefaults() scaleShape {
	if sh.tenants == 0 {
		sh.tenants = 1
	}
	if sh.lb == "" {
		sh.lb = scaleRandom
	}
	if sh.upstreamRTT == 0 {
		sh.upstreamRTT = 100 * time.Millisecond
	}
	if sh.attempts == 0 {
		sh.attempts = 5
	}
	if sh.timeout == 0 {
		sh.timeout = time.Minute
	}
	if sh.runFor == 0 {
		sh.runFor = 3 * time.Minute
	}
	return sh
}

// scaleLink paces bytes through a link of rate bytes per second in the order
// they ask: each transfer books the link from when it is next free.
type scaleLink struct {
	rate float64
	mu   sync.Mutex
	next time.Time
}

// book reserves the link for n bytes and returns when they have crossed it.
func (l *scaleLink) book(n int) time.Time {
	if l == nil || l.rate <= 0 {
		return time.Time{}
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.next = laterOf(l.next, time.Now()).Add(time.Duration(float64(n) / l.rate * float64(time.Second)))
	return l.next
}

func laterOf(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
}

// scaleUpstream answers every artifact with size bytes.
type scaleUpstream struct {
	size     int64
	rtt      time.Duration
	connRate float64
	fetches  loadtest.Counter
	bytes    loadtest.Counter
	open     loadtest.Gauge
	live     atomic.Int64
}

// scaleAdapter is one replica's way to the upstream, through its own link.
type scaleAdapter struct {
	up    *scaleUpstream
	nic   *scaleLink
	sized bool
}

// scaleVerifiedAdapter is scaleAdapter for a client that checks each file
// against a digest it already holds.
type scaleVerifiedAdapter struct{ *scaleAdapter }

func (scaleVerifiedAdapter) ClientVerifies(registry.Artifact) bool { return true }

func (a *scaleAdapter) Name() string { return "npm" }

func (a *scaleAdapter) Fetch(ctx context.Context, _ registry.Artifact) (io.ReadCloser, error) {
	a.up.fetches.Add(1)
	t := time.NewTimer(a.up.rtt)
	defer t.Stop()
	select {
	case <-t.C:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	a.up.open.Inc()
	a.up.live.Add(1)
	body := &scaleBody{left: a.up.size, conn: &scaleLink{rate: a.up.connRate}, nic: a.nic, up: a.up}
	if a.sized {
		return scaleSizedBody{body}, nil
	}
	return body, nil
}

// scaleSizedBody is scaleBody stating its length, as a Content-Length does.
type scaleSizedBody struct{ *scaleBody }

func (b scaleSizedBody) BodySize() int64 { return b.up.size }

// scaleBody is one response, paced by its connection and its replica's link.
type scaleBody struct {
	left  int64
	conn  *scaleLink
	nic   *scaleLink
	up    *scaleUpstream
	ended bool
}

func (b *scaleBody) Read(p []byte) (int, error) {
	if b.left == 0 {
		b.end()
		return 0, io.EOF
	}
	n := int(min(int64(len(p)), b.left, scaleChunk))
	if d := time.Until(laterOf(b.conn.book(n), b.nic.book(n))); d > 0 {
		time.Sleep(d)
	}
	b.left -= int64(n)
	b.up.bytes.Add(int64(n))
	return n, nil
}

func (b *scaleBody) Close() error {
	b.end()
	return nil
}

func (b *scaleBody) end() {
	if !b.ended {
		b.ended = true
		b.up.open.Dec()
		b.up.live.Add(-1)
	}
}

// scaleZeros reads as an endless run of zero bytes.
type scaleZeros struct{}

func (scaleZeros) Read(p []byte) (int, error) {
	clear(p)
	return len(p), nil
}

func scaleETag(n int64) string { return `"` + strconv.FormatInt(n, 16) + `"` }

// scaleStore is an object store that keeps only each object's size, so a run
// can commit more than memory holds. Every request takes scaleStoreRTT, and
// every part its transfer at scalePartRate too.
type scaleStore struct {
	ops   storageOps
	mu    sync.Mutex
	sizes map[string]int64
}

func newScaleStore() *scaleStore { return &scaleStore{sizes: map[string]int64{}} }

func (s *scaleStore) request(c *loadtest.Counter, bytes int64) {
	c.Add(1)
	time.Sleep(scaleStoreRTT + time.Duration(float64(bytes)/scalePartRate*float64(time.Second)))
}

func (s *scaleStore) size(key string) (int64, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	n, ok := s.sizes[key]
	return n, ok
}

func (s *scaleStore) set(key string, n int64) {
	s.mu.Lock()
	s.sizes[key] = n
	s.mu.Unlock()
}

func (s *scaleStore) Put(_ context.Context, key string, r io.Reader) (int64, error) {
	n, err := io.Copy(io.Discard, r)
	if err != nil {
		return n, err
	}
	s.request(&s.ops.put, n)
	s.set(key, n)
	return n, nil
}

func (s *scaleStore) Get(_ context.Context, key string) (io.ReadCloser, error) {
	s.request(&s.ops.get, 0)
	n, ok := s.size(key)
	if !ok {
		return nil, storage.ErrNotFound
	}
	return io.NopCloser(io.LimitReader(scaleZeros{}, n)), nil
}

func (s *scaleStore) Exists(_ context.Context, key string) (bool, error) {
	s.request(&s.ops.exists, 0)
	_, ok := s.size(key)
	return ok, nil
}

func (s *scaleStore) Stat(_ context.Context, key string) (storage.ObjectInfo, error) {
	s.request(&s.ops.stat, 0)
	n, ok := s.size(key)
	if !ok {
		return storage.ObjectInfo{}, storage.ErrNotFound
	}
	return storage.ObjectInfo{Size: n, ETag: scaleETag(n)}, nil
}

func (s *scaleStore) Delete(_ context.Context, key string) error {
	s.request(&s.ops.del, 0)
	s.mu.Lock()
	delete(s.sizes, key)
	s.mu.Unlock()
	return nil
}

// PresignGet signs nothing: a redirected client counts as served once it has
// its URL.
func (s *scaleStore) PresignGet(_ context.Context, key string, _ storage.PresignOptions) (storage.Presigned, error) {
	return storage.Presigned{URL: "https://store.invalid/" + key, ExpiresAt: time.Now().Add(time.Hour)}, nil
}

func (s *scaleStore) Begin(_ context.Context, key string, size int64) (storage.PendingObject, error) {
	return &scalePending{s: s, key: key, partSize: storage.PartSizeFor(size, scalePartSize), parts: map[int]int64{}}, nil
}

// scalePending counts a write's requests as the S3 store sends them: part 1 is
// held back until a second part arrives, so a one-part object is a single PUT
// at Commit.
type scalePending struct {
	s        *scaleStore
	key      string
	partSize int64

	mu        sync.Mutex
	parts     map[int]int64
	multipart bool
	held      bool
}

func (p *scalePending) PartSize() int64 { return p.partSize }

func (p *scalePending) Part(_ context.Context, n int, r io.ReadSeeker, size int64) error {
	if _, err := io.Copy(io.Discard, r); err != nil {
		return err
	}
	p.mu.Lock()
	p.parts[n] = size
	if n == 1 && !p.multipart {
		p.held = true
		p.mu.Unlock()
		return nil
	}
	create, held := !p.multipart, p.held
	p.multipart, p.held = true, false
	p.mu.Unlock()
	if create {
		p.s.request(&p.s.ops.create, 0)
	}
	if held {
		p.s.request(&p.s.ops.uploadPart, p.partSize)
	}
	p.s.request(&p.s.ops.uploadPart, size)
	return nil
}

func (p *scalePending) Commit(_ context.Context, parts int) (storage.ObjectInfo, error) {
	p.mu.Lock()
	var n int64
	for i := 1; i <= parts; i++ {
		n += p.parts[i]
	}
	multipart := p.multipart
	p.mu.Unlock()
	if multipart {
		p.s.request(&p.s.ops.complete, 0)
	} else {
		p.s.request(&p.s.ops.put, n)
	}
	p.s.set(p.key, n)
	return storage.ObjectInfo{Size: n, ETag: scaleETag(n)}, nil
}

func (p *scalePending) Abort(context.Context) error {
	p.mu.Lock()
	multipart := p.multipart
	p.mu.Unlock()
	if multipart {
		p.s.request(&p.s.ops.abort, 0)
	}
	return nil
}

// scaleLeaser is a FetchLeaser every replica of a run shares, as they share
// one Valkey: each call takes scaleLeaseRTT and is counted. It tells waiters
// of outcomes as a published notice does, which costs no call.
type scaleLeaser struct {
	ops      loadtest.Counter
	mu       sync.Mutex
	held     map[string]string
	outcomes map[string]Outcome
	watchers map[string][]chan struct{}
	seq      int64
}

func newScaleLeaser() *scaleLeaser {
	return &scaleLeaser{held: map[string]string{}, outcomes: map[string]Outcome{}, watchers: map[string][]chan struct{}{}}
}

func (l *scaleLeaser) WatchOutcome(holder string) (<-chan struct{}, func()) {
	c := make(chan struct{})
	l.mu.Lock()
	defer l.mu.Unlock()
	if _, done := l.outcomes[holder]; done {
		close(c)
		return c, func() {}
	}
	l.watchers[holder] = append(l.watchers[holder], c)
	return c, func() {}
}

func (l *scaleLeaser) call() {
	l.ops.Add(1)
	time.Sleep(scaleLeaseRTT)
}

func (l *scaleLeaser) Acquire(_ context.Context, key string, _ time.Duration) (FetchLease, bool, string, error) {
	l.call()
	l.mu.Lock()
	defer l.mu.Unlock()
	if holder, taken := l.held[key]; taken {
		return nil, false, holder, nil
	}
	l.seq++
	holder := strconv.FormatInt(l.seq, 10)
	l.held[key] = holder
	return &scaleLease{l: l, key: key, holder: holder}, true, holder, nil
}

func (l *scaleLeaser) Outcome(_ context.Context, holder string) (Outcome, bool, error) {
	l.call()
	l.mu.Lock()
	defer l.mu.Unlock()
	o, ok := l.outcomes[holder]
	return o, ok, nil
}

type scaleLease struct {
	l           *scaleLeaser
	key, holder string
}

func (m *scaleLease) Extend(context.Context, time.Duration) bool {
	m.l.call()
	m.l.mu.Lock()
	defer m.l.mu.Unlock()
	return m.l.held[m.key] == m.holder
}

func (m *scaleLease) Release(_ context.Context, o Outcome) {
	m.l.call()
	m.l.mu.Lock()
	defer m.l.mu.Unlock()
	if m.l.held[m.key] == m.holder {
		delete(m.l.held, m.key)
	}
	m.l.outcomes[m.holder] = o
	for _, c := range m.l.watchers[m.holder] {
		close(c)
	}
	delete(m.l.watchers, m.holder)
}

// scaleSample is what the process holds at one moment.
type scaleSample struct {
	liveHeap, runtimeTotal, goroutines, spool int64
}

func sampleScale(gws []*Gateway) scaleSample {
	samples := []metrics.Sample{
		{Name: "/gc/heap/live:bytes"},
		{Name: "/memory/classes/total:bytes"},
		{Name: "/sched/goroutines:goroutines"},
	}
	metrics.Read(samples)
	var spool int64
	for _, gw := range gws {
		spool += gw.spoolBudget.inUse()
	}
	return scaleSample{
		liveHeap:     int64(samples[0].Value.Uint64()),
		runtimeTotal: int64(samples[1].Value.Uint64()),
		goroutines:   int64(samples[2].Value.Uint64()),
		spool:        spool,
	}
}

func (s *scaleSample) maxOf(o scaleSample) {
	s.liveHeap = max(s.liveHeap, o.liveHeap)
	s.runtimeTotal = max(s.runtimeTotal, o.runtimeTotal)
	s.goroutines = max(s.goroutines, o.goroutines)
	s.spool = max(s.spool, o.spool)
}

// scaleRun is what one run measured.
type scaleRun struct {
	makespan, cpu time.Duration
	ttfb, done    loadtest.Latencies

	ok, failed, attempts                       loadtest.Counter
	busy, spoolFull, storageWrite, timeouts    loadtest.Counter
	cut, cutBytes                              loadtest.Counter
	other                                      loadtest.Counter
	otherOnce                                  sync.Once
	firstOther                                 string
	idle, peak                                 scaleSample
	fetches, upstreamBytes, openPeak, leaseOps int64
	storage                                    *storageOps
}

var scaleBuffers = sync.Pool{New: func() any {
	b := make([]byte, 32<<10)
	return &b
}}

func runScale(b *testing.B, sh scaleShape) {
	sh = sh.withDefaults()
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.DiscardHandler))
	b.Cleanup(func() { slog.SetDefault(prev) })
	var last *scaleRun
	for b.Loop() {
		last = runScaleOnce(b, sh)
	}
	last.report(b, sh)
}

func runScaleOnce(b *testing.B, sh scaleShape) *scaleRun {
	store := newScaleStore()
	up := &scaleUpstream{size: sh.size, rtt: sh.upstreamRTT, connRate: sh.connRate}
	var leaser *scaleLeaser
	if sh.lease {
		leaser = newScaleLeaser()
	}
	gws := make([]*Gateway, sh.replicas)
	adapters := make([]registry.Adapter, sh.replicas)
	for i := range gws {
		dir, err := os.MkdirTemp(b.TempDir(), "spool")
		if err != nil {
			b.Fatal(err)
		}
		opts := []Option{WithSpoolDir(dir), WithSpoolBudget(sh.spoolBudget)}
		switch {
		case sh.limits:
			opts = append(opts, WithUpstreamInflightTotal(scalePodCap), WithFillParts(scalePodDirect, 0))
		case sh.total > 0:
			opts = append(opts, WithUpstreamRateLimit(0, 0), WithUpstreamInflight(0, sh.runFor), WithUpstreamInflightTotal(sh.total))
		default:
			opts = append(opts, WithUpstreamRateLimit(0, 0), WithUpstreamInflight(0, 0), WithUpstreamInflightTotal(0))
		}
		gw := New(storagetest.Shared{Store: store}, opts...)
		if leaser != nil {
			gw.Leaser = leaser
		}
		gws[i] = gw
		a := &scaleAdapter{up: up, nic: &scaleLink{rate: sh.nicRate}, sized: sh.sized}
		adapters[i] = a
		if sh.verifies {
			adapters[i] = scaleVerifiedAdapter{a}
		}
	}

	type request struct{ key, replica int }
	seed := maphash.MakeSeed()
	reqs := make([]request, 0, sh.keys*sh.waiters)
	for k := range sh.keys {
		home := int(maphash.String(seed, strconv.Itoa(k)) % uint64(sh.replicas)) //nolint:gosec // replicas is small and positive
		for j := range sh.waiters {
			r := home
			switch sh.lb {
			case scaleRandom:
				r = rand.IntN(sh.replicas) //nolint:gosec // load spread, not security
			case scaleEvery:
				r = (home + j) % sh.replicas
			}
			reqs = append(reqs, request{k, r})
		}
	}
	rand.Shuffle(len(reqs), func(i, j int) { reqs[i], reqs[j] = reqs[j], reqs[i] })

	run := &scaleRun{storage: &store.ops}
	runtime.GC()
	debug.FreeOSMemory()
	run.idle = sampleScale(gws)
	run.peak = run.idle
	stop := make(chan struct{})
	var bg sync.WaitGroup
	bg.Go(func() {
		tick := time.NewTicker(20 * time.Millisecond)
		defer tick.Stop()
		for {
			select {
			case <-stop:
				return
			case <-tick.C:
				run.peak.maxOf(sampleScale(gws))
			}
		}
	})

	ctx, cancel := context.WithTimeout(b.Context(), sh.runFor)
	defer cancel()
	cpu0, start := cpuTime(), time.Now()
	var wg sync.WaitGroup
	for _, rq := range reqs {
		wg.Go(func() { run.request(ctx, sh, gws[rq.replica], adapters[rq.replica], rq.key) })
	}
	wg.Wait()
	run.makespan, run.cpu = time.Since(start), cpuTime()-cpu0
	close(stop)
	bg.Wait()

	settleScale(gws, up)
	run.fetches, run.upstreamBytes, run.openPeak = up.fetches.Load(), up.bytes.Load(), up.open.Peak()
	if leaser != nil {
		run.leaseOps = leaser.ops.Load()
	}
	return run
}

// settleScale waits for the fills a run left behind, their clients gone, to
// end, so the next run starts from an idle process.
func settleScale(gws []*Gateway, up *scaleUpstream) {
	for deadline := time.Now().Add(2 * time.Minute); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		if up.live.Load() == 0 && sampleScale(gws).spool == 0 {
			return
		}
	}
}

// request is one client asking for key until it is served, refused for good,
// out of attempts or out of time.
func (r *scaleRun) request(ctx context.Context, sh scaleShape, gw *Gateway, adapter registry.Adapter, key int) {
	name := "pkg-" + strconv.Itoa(key)
	principal := auth.Principal{TenantID: "t" + strconv.Itoa(key%sh.tenants)}
	art := registry.Artifact{Ecosystem: "npm", Name: name, Version: "1.0.0", Path: name + "-1.0.0.tgz"}
	if sh.badDigest {
		art.ExpectedSHA256 = strings.Repeat("0", 64)
	}
	opts := DeliverOptions{Redirect: sh.redirect}
	began := time.Now()
	for attempt := 1; ; attempt++ {
		r.attempts.Add(1)
		actx, cancel := context.WithTimeout(ctx, sh.timeout)
		err := r.deliver(actx, gw, principal, art, adapter, opts, began)
		cancel()
		if err == nil {
			r.ok.Add(1)
			r.done.Record(time.Since(began))
			return
		}
		wait, retry := r.classify(ctx, err)
		if !retry || attempt == sh.attempts {
			r.failed.Add(1)
			return
		}
		t := time.NewTimer(wait)
		select {
		case <-t.C:
		case <-ctx.Done():
			t.Stop()
			r.failed.Add(1)
			return
		}
	}
}

func (r *scaleRun) deliver(ctx context.Context, gw *Gateway, principal auth.Principal, art registry.Artifact, adapter registry.Adapter, opts DeliverOptions, began time.Time) error {
	d, err := gw.Deliver(ctx, principal, art, adapter, opts)
	if err != nil {
		return err
	}
	if d.Redirect != nil {
		r.ttfb.Record(time.Since(began))
		return nil
	}
	defer func() { _ = d.Body.Close() }()
	buf := scaleBuffers.Get().(*[]byte)
	defer scaleBuffers.Put(buf)
	var read int64
	for {
		n, err := d.Body.Read(*buf)
		if n > 0 && read == 0 {
			r.ttfb.Record(time.Since(began))
		}
		read += int64(n)
		if err == io.EOF {
			return nil
		}
		if err != nil {
			if read > 0 {
				r.cut.Add(1)
				r.cutBytes.Add(read)
			}
			return err
		}
	}
}

// classify counts err by kind and says whether, and after how long, a client
// asks again.
func (r *scaleRun) classify(ctx context.Context, err error) (time.Duration, bool) {
	var busy *ErrUpstreamBusy
	switch {
	case errors.As(err, &busy):
		r.busy.Add(1)
		return busy.RetryAfter, true
	case errors.Is(err, ErrSpoolFull):
		r.spoolFull.Add(1)
		return scaleRetryAfter, true
	case errors.Is(err, ErrStorageWrite):
		r.storageWrite.Add(1)
		return scaleRetryAfter, true
	case errors.Is(err, context.DeadlineExceeded) && ctx.Err() == nil:
		r.timeouts.Add(1)
		return time.Second, true
	}
	r.other.Add(1)
	r.otherOnce.Do(func() { r.firstOther = err.Error() })
	return 0, false
}

func (r *scaleRun) report(b *testing.B, sh scaleShape) {
	b.Helper()
	const mib = 1 << 20
	requests := float64(sh.keys * sh.waiters)
	perRequest := func(n int64) float64 { return float64(n) / requests }
	b.ReportMetric(r.makespan.Seconds(), "makespan-s")
	r.ttfb.Report(b, "ttfb")
	r.done.Report(b, "served")
	b.ReportMetric(perRequest(r.ok.Load()), "ok/request")
	b.ReportMetric(perRequest(r.attempts.Load()), "attempts/request")
	for name, c := range map[string]*loadtest.Counter{"busy": &r.busy, "spool-full": &r.spoolFull, "storage-write": &r.storageWrite, "timeout": &r.timeouts, "other": &r.other} {
		if c.Load() > 0 {
			b.ReportMetric(perRequest(c.Load()), name+"/request")
		}
	}
	if sh.badDigest || r.cut.Load() > 0 {
		b.ReportMetric(perRequest(r.cut.Load()), "cut/request")
		b.ReportMetric(float64(r.cutBytes.Load())/mib, "cut-MiB")
	}
	b.ReportMetric(float64(r.fetches)/float64(sh.keys), "fetches/key")
	b.ReportMetric(float64(r.upstreamBytes)/mib, "upstream-MiB")
	b.ReportMetric(float64(r.openPeak), "upstream-open-peak")
	b.ReportMetric(perRequest(r.storage.total()), "storage-requests/request")
	b.ReportMetric(perRequest(r.storage.get.Load()), "storage-get/request")
	if sh.lease {
		b.ReportMetric(float64(r.leaseOps)/r.makespan.Seconds(), "lease-ops/s")
		b.ReportMetric(float64(r.leaseOps)/float64(sh.keys), "lease-ops/key")
	}
	b.ReportMetric(r.cpu.Seconds()/r.makespan.Seconds(), "cpu-cores")
	b.ReportMetric(float64(r.cpu.Microseconds())/requests, "cpu-us/request")
	b.ReportMetric(float64(r.peak.liveHeap-r.idle.liveHeap)/mib, "heap-peak-MiB")
	b.ReportMetric(float64(r.peak.runtimeTotal-r.idle.runtimeTotal)/mib, "runtime-peak-MiB")
	b.ReportMetric(float64(r.peak.goroutines-r.idle.goroutines), "goroutines-peak")
	b.ReportMetric(float64(r.peak.spool)/mib, "spool-peak-MiB")
	if r.firstOther != "" {
		b.Logf("first unexpected error: %s", r.firstOther)
	}
}

// The arms of a run across replicas: the open source edition behind a
// round-robin load balancer, the same behind one that routes each file to one
// replica, and the deployment-wide fetch lease.
var scaleArms = []struct {
	name  string
	lb    string
	lease bool
}{
	{"oss-random", scaleRandom, false},
	{"oss-hash", scaleHash, false},
	{"lease-random", scaleRandom, true},
}

// BenchmarkFillScale_Concurrent opens keys cold fills at once with no caps:
// what each open fill costs the process.
func BenchmarkFillScale_Concurrent(b *testing.B) {
	for _, size := range []int64{16 << 10, 1 << 20} {
		for _, keys := range []int{250, 1000, 4000} {
			if size >= 1<<20 && keys > 1000 {
				continue
			}
			b.Run(fmt.Sprintf("size=%s/keys=%d", sizeLabel(size), keys), func(b *testing.B) {
				runScale(b, scaleShape{keys: keys, waiters: 1, replicas: 1, size: size, connRate: float64(size)})
			})
		}
	}
}

// BenchmarkFillScale_Queued sends keys cold files through one replica capped
// at 512 open fills, with a queue as long as the run: how the time to drain,
// and the work per request, grow with the burst.
func BenchmarkFillScale_Queued(b *testing.B) {
	for _, keys := range []int{1000, 10000, 50000, 100000} {
		b.Run(fmt.Sprintf("keys=%d", keys), func(b *testing.B) {
			runScale(b, scaleShape{keys: keys, waiters: 1, replicas: 1, size: 16 << 10, total: 512, runFor: 5 * time.Minute, timeout: 5 * time.Minute})
		})
	}
}

// BenchmarkFillScale_Crowd is a new image's layers pulled by every CI job at
// once: few files, many requests each, across replicas.
func BenchmarkFillScale_Crowd(b *testing.B) {
	for _, waiters := range []int{100, 1000} {
		for _, replicas := range []int{1, 2, 4, 8} {
			for _, arm := range scaleArms {
				if replicas == 1 && arm.lb != scaleRandom || replicas == 1 && arm.lease {
					continue
				}
				b.Run(fmt.Sprintf("waiters=%d/replicas=%d/%s", waiters, replicas, arm.name), func(b *testing.B) {
					runScale(b, scaleShape{
						keys: 8, waiters: waiters, replicas: replicas, size: 8 << 20, lb: arm.lb, lease: arm.lease,
						limits: true, redirect: true, connRate: 6 << 20, nicRate: 100 << 20,
					})
				})
			}
		}
	}
}

// BenchmarkFillScale_LeasePolling has every replica ask for every file, so
// all but one wait on the lease of each: what that waiting costs the lease
// store as files and replicas grow.
func BenchmarkFillScale_LeasePolling(b *testing.B) {
	for _, keys := range []int{100, 1000, 4000} {
		for _, replicas := range []int{2, 4, 8} {
			b.Run(fmt.Sprintf("keys=%d/replicas=%d", keys, replicas), func(b *testing.B) {
				runScale(b, scaleShape{
					keys: keys, waiters: replicas, replicas: replicas, size: 256 << 10, lb: scaleEvery, lease: true,
					redirect: true, connRate: 256 << 10,
				})
			})
		}
	}
}

// BenchmarkFillScale_ScaleOut grows the cold set with the replicas, 64
// distinct layers per replica each pulled by 4 jobs: if the design scales
// out, the time and the cost per request stay flat.
func BenchmarkFillScale_ScaleOut(b *testing.B) {
	for _, replicas := range []int{1, 2, 4, 8} {
		for _, arm := range scaleArms {
			if replicas == 1 && arm.lb != scaleRandom || replicas == 1 && arm.lease {
				continue
			}
			b.Run(fmt.Sprintf("replicas=%d/%s", replicas, arm.name), func(b *testing.B) {
				runScale(b, scaleShape{
					keys: 64 * replicas, waiters: 4, replicas: replicas, size: 8 << 20, lb: arm.lb, lease: arm.lease,
					limits: true, redirect: true, connRate: 3 << 20, nicRate: 50 << 20,
				})
			})
		}
	}
}

// BenchmarkFillScale_StoreAndForward shares one replica's link among fills
// cold files at once: the first byte of each waits for its whole file, so it
// grows with the fills sharing the link.
func BenchmarkFillScale_StoreAndForward(b *testing.B) {
	for _, fills := range []int{1, 4, 16, 64} {
		b.Run(fmt.Sprintf("fills=%d", fills), func(b *testing.B) {
			runScale(b, scaleShape{keys: fills, waiters: 1, replicas: 1, size: 8 << 20, nicRate: 100 << 20})
		})
	}
}

// BenchmarkFillScale_Tail is one large cold file, each response stating its
// length, asked for by a few clients at once over a connection slower than the
// store: the first byte when the client checks the file against a digest it
// already holds (verified) and when it does not (unverified), and what the
// clients of a verified file that fails its digest check read before they
// fail (bad-digest), which must never be the whole file.
func BenchmarkFillScale_Tail(b *testing.B) {
	arms := []struct {
		name          string
		verifies, bad bool
	}{
		{"verified", true, false},
		{"unverified", false, false},
		{"bad-digest", true, true},
	}
	for _, arm := range arms {
		for _, size := range []int64{64 << 20, 256 << 20} {
			b.Run(fmt.Sprintf("%s/size=%s", arm.name, sizeLabel(size)), func(b *testing.B) {
				runScale(b, scaleShape{
					keys: 1, waiters: 4, replicas: 1, size: size, connRate: 32 << 20,
					sized: true, verifies: arm.verifies, badDigest: arm.bad,
				})
			})
		}
	}
}

// BenchmarkFillScale_Overload is one tenant's burst of distinct cold files at
// one replica with the default caps: what refusing and retrying costs once
// the burst is larger than the replica drains within the queue wait.
func BenchmarkFillScale_Overload(b *testing.B) {
	for _, keys := range []int{100, 1000, 5000} {
		b.Run(fmt.Sprintf("keys=%d", keys), func(b *testing.B) {
			runScale(b, scaleShape{keys: keys, waiters: 1, replicas: 1, size: 1 << 20, limits: true, connRate: 6 << 20})
		})
	}
}
