package cache

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"math/rand/v2"
	"net/http"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	tracenoop "go.opentelemetry.io/otel/trace/noop"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/loadtest"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/storage/storagetest"
	"github.com/kurra-dev/kurra/internal/upstreamcred"
)

// The contention cases of the fill scale harness. Streams of clients, each one
// principal of a tenant asking for cold files through one of its mirrors,
// meet at one replica on their way to fake upstream hosts that throttle,
// black-hole or stall on cue. Per side (the streams sharing a label) a case
// reports how long its files waited before the upstream was asked for them,
// how fast they were served and why they were refused; per host, the most
// requests it had open at once and what each caller sent it, including while
// it had told that caller to wait. Each sub-benchmark is one run; use
// BENCHTIME=1x:
//
//	make bench PKG=./internal/cache BENCH='BenchmarkFillScale_Contention' BENCHTIME=1x

// fqRTT is a host's time to its response headers unless it sets its own.
const fqRTT = 50 * time.Millisecond

// fqPullsReset is the Retry-After a host whose pull limit is spent gives,
// longer than any run.
const fqPullsReset = time.Hour

// What a host does on cue.
type fqFaultKind uint8

const (
	// fqThrottle answers status, with a Retry-After and Docker Hub's
	// rate-limit headers.
	fqThrottle fqFaultKind = iota + 1
	// fqBlackHole sends no response headers: the request fails as a
	// transport's response-header timeout fails it, after the case's
	// headerTimeout.
	fqBlackHole
	// fqStall sends the headers and a first chunk, then nothing until the
	// body is closed.
	fqStall
)

// fqFault is what a host does from from to to after the run starts, to
// caller ("" is every caller).
type fqFault struct {
	kind       fqFaultKind
	from, to   time.Duration
	caller     string
	status     int
	retryAfter time.Duration
}

// fqHostSpec is one fake upstream host.
type fqHostSpec struct {
	// name is the host its adapters report; eco their ecosystem (npm by
	// default).
	name, eco string
	// rtt is the time to the response headers (fqRTT by default); connRate
	// each response's bytes per second, 0 for no limit.
	rtt      time.Duration
	connRate float64
	faults   []fqFault
	// pulls, when set, is a Docker Hub-like pull limit per caller: each
	// manifest GET spends one, and a caller with none left is answered 429.
	pulls int
}

// fqStream is one principal of a tenant asking for keys distinct cold files,
// waiters times each, through one mirror toward one host.
type fqStream struct {
	// side labels the stream's metrics; name prefixes its files (side by
	// default), and streams of one name ask for the same files.
	side, name string
	tenant     string
	// ci makes the principal the tenant's CI service principal; otherwise it
	// is the tenant's developer.
	ci bool
	// host is the upstream; mirror the registry asked through (none when
	// empty), and credential the upstream credential it authenticates with.
	host, mirror, credential string
	keys, waiters            int
	// sizes are cycled over the keys, to mix small manifests with layers.
	sizes []int64
	// The first request goes at at and the rest spread evenly over spread
	// after it, or, with parallel set, that many clients take them in turn
	// from at.
	at, spread time.Duration
	parallel   int
	// attempts is how often a client asks, honouring each Retry-After (5 by
	// default).
	attempts int
	// tags pulls tags through the live metadata path instead of filling
	// files.
	tags bool
}

// fqCase is one contention run on one replica.
type fqCase struct {
	hosts   []fqHostSpec
	streams []fqStream
	// total is the replica's artifact cap, scalePodCap by default; the host
	// and tenant caps keep their defaults.
	total int
	// headerTimeout is how long a black-holed request takes to fail (3s by
	// default); idleTimeout, when set, the upstream idle timeout.
	headerTimeout, idleTimeout time.Duration
	// credentials are the upstream credentials the streams name, each with
	// its own rate limit (nil for none).
	credentials map[string]*upstreamcred.RateLimit
	// fresh, when set, is how long a tag's manifest is served from memory.
	fresh  time.Duration
	runFor time.Duration
}

// What a client was told, when it was not served.
var fqKinds = []string{"busy", "backoff", "quota", "throttled", "upstream-failed", "spool-full", "storage-write", "timeout", "cut", "other"}

// fqSide is what the streams sharing a label measured.
type fqSide struct {
	start, served loadtest.Latencies
	ok, unstarted loadtest.Counter
	kinds         map[string]*loadtest.Counter
	open          loadtest.Gauge
	// planned and keys are its requests and distinct files; from is when its
	// first stream starts, and lastOK when its last request was served, after
	// the run's start.
	planned, keys int
	from          time.Duration
	lastOK        atomic.Int64
	tags          bool
}

func newFQSide(from time.Duration, tags bool) *fqSide {
	s := &fqSide{kinds: map[string]*loadtest.Counter{}, from: from, tags: tags}
	for _, k := range fqKinds {
		s.kinds[k] = &loadtest.Counter{}
	}
	return s
}

func (s *fqSide) served1(since time.Duration) {
	s.ok.Add(1)
	for {
		last := s.lastOK.Load()
		if int64(since) <= last || s.lastOK.CompareAndSwap(last, int64(since)) {
			return
		}
	}
}

type fqFile struct {
	side *fqSide
	size int64
}

// fqRun is one run of a case.
type fqRun struct {
	c     fqCase
	start time.Time
	hosts map[string]*fqHost
	sides map[string]*fqSide
	files map[string]fqFile
	// asked and arrived hold, per file, when a client first asked for it and
	// when the upstream was first asked.
	asked, arrived sync.Map
	live           atomic.Int64
	// inWindow counts the requests a host was sent while it had told their
	// caller to wait; throttled the 429s and 503s it answered.
	inWindow, throttled loadtest.Counter
	makespan            time.Duration
	refused             map[string]int64
	otherOnce           sync.Once
	firstOther          string
}

// fqHost is one fake upstream host's state during a run.
type fqHost struct {
	spec fqHostSpec
	run  *fqRun
	open loadtest.Gauge
	gets loadtest.Counter

	mu      sync.Mutex
	callers map[string]int64     // requests per caller
	until   map[string]time.Time // per caller, the end of the last wait it was told
	pulled  map[string]int       // manifest GETs per caller
}

// arrive records a request for file from caller and returns the fault the
// host shows it, the zero fault when none.
func (h *fqHost) arrive(file, caller string) fqFault {
	now := time.Now()
	h.run.arrived.LoadOrStore(file, now)
	h.mu.Lock()
	h.callers[caller]++
	waiting := now.Before(h.until[caller])
	h.mu.Unlock()
	if waiting {
		h.run.inWindow.Add(1)
	}
	at := now.Sub(h.run.start)
	for _, f := range h.spec.faults {
		if at >= f.from && at < f.to && (f.caller == "" || f.caller == caller) {
			return f
		}
	}
	return fqFault{}
}

// throttle records that caller was answered 429 or 503 and told to wait d.
func (h *fqHost) throttle(caller string, d time.Duration) {
	h.run.throttled.Add(1)
	until := time.Now().Add(d)
	h.mu.Lock()
	if until.After(h.until[caller]) {
		h.until[caller] = until
	}
	h.mu.Unlock()
}

// pull spends one of caller's pulls where the host limits them, and returns
// the limit, what is left and whether there was one to spend.
func (h *fqHost) pull(caller string) (limit, left int, ok bool) {
	if h.spec.pulls == 0 {
		return 0, 0, true
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.pulled[caller] >= h.spec.pulls {
		return h.spec.pulls, 0, false
	}
	h.pulled[caller]++
	return h.spec.pulls, h.spec.pulls - h.pulled[caller], true
}

// fqHeaderTimeout is the error of a request whose response headers never
// came, as a transport reports it.
type fqHeaderTimeout struct{}

func (fqHeaderTimeout) Error() string { return "net/http: timeout awaiting response headers" }
func (fqHeaderTimeout) Timeout() bool { return true }

var errFQHeaderTimeout error = fqHeaderTimeout{}

// fqAdapter is the replica's way to one host, for artifacts and tag
// manifests, with or without a credential.
type fqAdapter struct{ h *fqHost }

func (a *fqAdapter) Name() string         { return a.h.spec.eco }
func (a *fqAdapter) UpstreamHost() string { return a.h.spec.name }

func (a *fqAdapter) Fetch(ctx context.Context, art registry.Artifact) (io.ReadCloser, error) {
	return a.fetch(ctx, art, nil)
}

func (a *fqAdapter) FetchWithCredential(ctx context.Context, art registry.Artifact, cred registry.Credential) (io.ReadCloser, error) {
	return a.fetch(ctx, art, &cred)
}

// fqCallerOf is the caller a host sees: the credential, whose secret is its
// id, or the shared egress.
func fqCallerOf(cred *registry.Credential) string {
	if cred == nil {
		return "anonymous"
	}
	return cred.Token
}

// opened counts one request to the host open, until the returned func is
// first called.
func (a *fqAdapter) opened(file string) func() {
	side := a.h.run.files[file].side
	a.h.open.Inc()
	side.open.Inc()
	a.h.run.live.Add(1)
	var once sync.Once
	return func() {
		once.Do(func() {
			a.h.open.Dec()
			side.open.Dec()
			a.h.run.live.Add(-1)
		})
	}
}

func (a *fqAdapter) fetch(ctx context.Context, art registry.Artifact, cred *registry.Credential) (io.ReadCloser, error) {
	caller := fqCallerOf(cred)
	f := a.h.arrive(art.Name, caller)
	done := a.opened(art.Name)
	wait := a.h.spec.rtt
	if f.kind == fqBlackHole {
		wait = a.h.run.c.headerTimeout
	}
	if err := fqSleep(ctx, wait); err != nil {
		done()
		return nil, err
	}
	switch f.kind {
	case fqBlackHole:
		done()
		return nil, errFQHeaderTimeout
	case fqThrottle:
		done()
		a.h.throttle(caller, f.retryAfter)
		fqObserveQuota(ctx, fqRateHeaders(100, 0, f.retryAfter))
		return nil, &registry.ErrUpstreamStatus{Artifact: art, StatusCode: f.status, RetryAfter: f.retryAfter}
	}
	return &fqBody{
		left:   a.h.run.files[art.Name].size,
		conn:   &scaleLink{rate: a.h.spec.connRate},
		stall:  f.kind == fqStall,
		closed: make(chan struct{}),
		done:   done,
	}, nil
}

// FetchMetadata answers a tag's manifest, counting each call as a GET, which
// a conditional request still is. Only fqThrottle and the pull limit apply.
func (a *fqAdapter) FetchMetadata(ctx context.Context, art registry.Artifact, cred *registry.Credential, etag string) (registry.MetadataResult, error) {
	caller := fqCallerOf(cred)
	f := a.h.arrive(art.Name, caller)
	a.h.gets.Add(1)
	defer a.opened(art.Name)()
	if err := fqSleep(ctx, a.h.spec.rtt); err != nil {
		return registry.MetadataResult{}, err
	}
	limit, left, ok := a.h.pull(caller)
	if !ok || f.kind == fqThrottle {
		status, wait := f.status, f.retryAfter
		if !ok {
			status, wait = http.StatusTooManyRequests, fqPullsReset
		}
		fqObserveQuota(ctx, fqRateHeaders(limit, left, wait))
		a.h.throttle(caller, wait)
		return registry.MetadataResult{}, &registry.ErrUpstreamStatus{Artifact: art, StatusCode: status, RetryAfter: wait}
	}
	if limit > 0 {
		fqObserveQuota(ctx, fqRateHeaders(limit, left, 0))
	}
	tag := `"` + art.Name + ":" + art.Version + `"`
	if etag == tag {
		return registry.MetadataResult{StatusCode: http.StatusNotModified, NotModified: true}, nil
	}
	return registry.MetadataResult{StatusCode: http.StatusOK, Body: []byte(`{"schemaVersion":2}`),
		ContentType: "application/vnd.oci.image.manifest.v1+json", ETag: tag}, nil
}

// fqRateHeaders are Docker Hub's rate-limit headers for limit pulls with left
// remaining, and a Retry-After of wait when it is set.
func fqRateHeaders(limit, left int, wait time.Duration) http.Header {
	h := http.Header{}
	h.Set("RateLimit-Limit", strconv.Itoa(limit)+";w=21600")
	h.Set("RateLimit-Remaining", strconv.Itoa(left)+";w=21600")
	if wait > 0 {
		h.Set("Retry-After", strconv.Itoa(int(wait.Seconds())))
	}
	return h
}

func fqObserveQuota(ctx context.Context, h http.Header) {
	if o, ok := registry.QuotaObserverFromContext(ctx); ok {
		o.ObserveQuota(h)
	}
}

// fqBody is one response, paced by its connection. A stalled one sends its
// first chunk and then nothing until it is closed.
type fqBody struct {
	left        int64
	conn        *scaleLink
	stall, sent bool
	closed      chan struct{}
	closeOnce   sync.Once
	done        func()
}

func (b *fqBody) Read(p []byte) (int, error) {
	if b.left == 0 {
		b.done()
		return 0, io.EOF
	}
	if b.stall && b.sent {
		<-b.closed
		return 0, io.ErrClosedPipe
	}
	n := int(min(int64(len(p)), b.left, scaleChunk))
	if d := time.Until(b.conn.book(n)); d > 0 {
		t := time.NewTimer(d)
		select {
		case <-t.C:
		case <-b.closed:
			t.Stop()
			return 0, io.ErrClosedPipe
		}
	}
	b.left -= int64(n)
	b.sent = true
	return n, nil
}

func (b *fqBody) Close() error {
	b.closeOnce.Do(func() { close(b.closed) })
	b.done()
	return nil
}

// fqQuota keeps the quota each key's last response reported and, as the
// default tracker does, refuses a key that response left none until the wait
// it gave has passed.
type fqQuota struct {
	mu sync.Mutex
	m  map[string]UpstreamQuotaSnapshot
}

func (q *fqQuota) Check(_ context.Context, key string) (UpstreamQuotaSnapshot, bool, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	s, ok := q.m[key]
	s.Exhausted = ok && s.Remaining <= 0 && time.Now().Before(s.ResetAt)
	return s, ok, nil
}

func (q *fqQuota) Observe(_ context.Context, key string, h http.Header) {
	limit, window, okLimit := fqRateValue(h.Get("RateLimit-Limit"))
	left, _, okLeft := fqRateValue(h.Get("RateLimit-Remaining"))
	if !okLimit && !okLeft {
		return
	}
	if s, err := strconv.Atoi(h.Get("Retry-After")); err == nil {
		window = time.Duration(s) * time.Second
	}
	q.mu.Lock()
	q.m[key] = UpstreamQuotaSnapshot{Limit: limit, Remaining: left, ResetAt: time.Now().Add(window)}
	q.mu.Unlock()
}

// fqRateValue parses "<n>;w=<seconds>".
func fqRateValue(v string) (n int, window time.Duration, ok bool) {
	head, rest, _ := strings.Cut(v, ";")
	n, err := strconv.Atoi(strings.TrimSpace(head))
	if err != nil {
		return 0, 0, false
	}
	if w, found := strings.CutPrefix(strings.TrimSpace(rest), "w="); found {
		if s, err := strconv.Atoi(w); err == nil {
			window = time.Duration(s) * time.Second
		}
	}
	return n, window, true
}

// fqCredentials resolves each upstream credential of a case to a secret
// equal to its id, with its own rate limit.
type fqCredentials map[string]*upstreamcred.RateLimit

func (c fqCredentials) Resolve(_ context.Context, _, id string) (upstreamcred.Resolved, error) {
	limit, ok := c[id]
	if !ok {
		return upstreamcred.Resolved{}, fmt.Errorf("no upstream credential %q", id)
	}
	return upstreamcred.Resolved{Credential: upstreamcred.Credential{ID: id, Scheme: "bearer", UpstreamRateLimit: limit}, Secret: id}, nil
}

// fqSleep waits d, or until ctx ends.
func fqSleep(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return ctx.Err()
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func runContention(b *testing.B, c fqCase) {
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.DiscardHandler))
	b.Cleanup(func() { slog.SetDefault(prev) })
	var last *fqRun
	for b.Loop() {
		last = runContentionOnce(b, c)
	}
	last.report(b)
}

// fqPlan is one stream ready to run.
type fqPlan struct {
	st      fqStream
	side    *fqSide
	adapter *fqAdapter
	reqs    []string
}

func runContentionOnce(b *testing.B, c fqCase) *fqRun {
	c.runFor = cmp.Or(c.runFor, 30*time.Second)
	c.headerTimeout = cmp.Or(c.headerTimeout, 3*time.Second)
	r := &fqRun{c: c, hosts: map[string]*fqHost{}, sides: map[string]*fqSide{}, files: map[string]fqFile{}}
	quota := false
	for _, spec := range c.hosts {
		spec.eco = cmp.Or(spec.eco, "npm")
		spec.rtt = cmp.Or(spec.rtt, fqRTT)
		r.hosts[spec.name] = &fqHost{spec: spec, run: r, callers: map[string]int64{}, until: map[string]time.Time{}, pulled: map[string]int{}}
		quota = quota || spec.pulls > 0
	}
	plans := make([]fqPlan, 0, len(c.streams))
	for _, st := range c.streams {
		st.name = cmp.Or(st.name, st.side)
		st.waiters = max(st.waiters, 1)
		st.attempts = cmp.Or(st.attempts, 5)
		h, ok := r.hosts[st.host]
		if !ok {
			b.Fatalf("stream %s names no host %q", st.name, st.host)
		}
		side, ok := r.sides[st.side]
		if !ok {
			side = newFQSide(st.at, st.tags)
			r.sides[st.side] = side
		}
		side.from = min(side.from, st.at)
		reqs := make([]string, 0, st.keys*st.waiters)
		for k := range st.keys {
			name := st.name + "-" + strconv.Itoa(k)
			if _, seen := r.files[name]; !seen {
				side.keys++
				var size int64
				if len(st.sizes) > 0 {
					size = st.sizes[k%len(st.sizes)]
				}
				r.files[name] = fqFile{side: side, size: size}
			}
			for range st.waiters {
				reqs = append(reqs, name)
			}
		}
		rand.Shuffle(len(reqs), func(i, j int) { reqs[i], reqs[j] = reqs[j], reqs[i] })
		side.planned += len(reqs)
		plans = append(plans, fqPlan{st: st, side: side, adapter: &fqAdapter{h: h}, reqs: reqs})
	}

	reader := sdkmetric.NewManualReader()
	mp := sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader))
	defer func() { _ = mp.Shutdown(context.Background()) }()
	dir, err := os.MkdirTemp(b.TempDir(), "spool")
	if err != nil {
		b.Fatal(err)
	}
	fillCtx, stopFills := context.WithCancel(context.Background())
	defer stopFills()
	opts := []Option{
		WithSpoolDir(dir), WithUpstreamInflightTotal(cmp.Or(c.total, scalePodCap)), WithFillParts(scalePodDirect, 0),
		WithFillStopContext(fillCtx), WithObservability(tracenoop.NewTracerProvider(), mp),
	}
	if c.idleTimeout > 0 {
		opts = append(opts, WithUpstreamIdleTimeout(c.idleTimeout))
	}
	// KURRA_UPSTREAM_FAIR_QUEUING=false runs the cases with the kill switch off.
	if os.Getenv("KURRA_UPSTREAM_FAIR_QUEUING") == "false" {
		opts = append(opts, WithUpstreamFairQueuing(false))
	}
	if c.fresh > 0 {
		opts = append(opts, WithMetadataFreshness(c.fresh, 0))
	}
	gw := New(storagetest.Shared{Store: newScaleStore()}, opts...)
	// The deployment's tenant count, as its poll reports it at start.
	tenants := map[string]bool{}
	for _, st := range c.streams {
		tenants[st.tenant] = true
	}
	gw.SetUpstreamTenantCount(len(tenants))
	if c.credentials != nil {
		gw.UpstreamCredentials = fqCredentials(c.credentials)
	}
	if quota {
		gw.Quota = &fqQuota{m: map[string]UpstreamQuotaSnapshot{}}
	}

	ctx, cancel := context.WithTimeout(b.Context(), c.runFor)
	defer cancel()
	r.start = time.Now()
	var wg sync.WaitGroup
	for _, p := range plans {
		if p.st.parallel > 0 {
			var next atomic.Int64
			for range p.st.parallel {
				wg.Go(func() {
					if fqSleep(ctx, time.Until(r.start.Add(p.st.at))) != nil {
						return
					}
					for i := next.Add(1) - 1; i < int64(len(p.reqs)) && ctx.Err() == nil; i = next.Add(1) - 1 {
						r.request(ctx, gw, p, p.reqs[i])
					}
				})
			}
			continue
		}
		for i, name := range p.reqs {
			at := p.st.at + time.Duration(int64(p.st.spread)*int64(i)/int64(len(p.reqs)))
			wg.Go(func() {
				if fqSleep(ctx, time.Until(r.start.Add(at))) == nil {
					r.request(ctx, gw, p, name)
				}
			})
		}
	}
	wg.Wait()
	end := time.Now()
	r.makespan = end.Sub(r.start)

	// The fills the clients left behind are stopped, so the next run starts
	// from an idle process.
	stopFills()
	for deadline := time.Now().Add(30 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		if r.live.Load() == 0 && gw.spoolBudget.inUse() == 0 {
			break
		}
	}
	for name, f := range r.files {
		if f.side.tags {
			continue
		}
		v, ok := r.asked.Load(name)
		if !ok {
			f.side.unstarted.Add(1)
			continue
		}
		began := v.(time.Time)
		if a, ok := r.arrived.Load(name); ok {
			f.side.start.Record(a.(time.Time).Sub(began))
		} else {
			// Never asked of the upstream: it waited the whole run.
			f.side.unstarted.Add(1)
			f.side.start.Record(end.Sub(began))
		}
	}
	r.refused = fqRefusals(reader)
	return r
}

// request is one client asking for file until it is served, refused for
// good, out of attempts or out of time.
func (r *fqRun) request(ctx context.Context, gw *Gateway, p fqPlan, file string) {
	principal := auth.Principal{TenantID: p.st.tenant, UserID: p.st.tenant + "-dev"}
	if p.st.ci {
		principal = auth.Principal{TenantID: p.st.tenant, ServicePrincipalID: p.st.tenant + "-ci"}
	}
	art := registry.Artifact{Ecosystem: p.adapter.Name(), Name: file, Version: "1.0.0", Path: file + "-1.0.0.tgz",
		RegistryID: p.st.mirror, UpstreamCredentialID: p.st.credential}
	if p.st.tags {
		art.Version, art.Path = "latest", "manifests/latest"
	}
	began := time.Now()
	r.asked.LoadOrStore(file, began)
	deadline, _ := ctx.Deadline()
	for attempt := 1; ; attempt++ {
		actx, cancel := context.WithTimeout(ctx, time.Minute)
		err := r.deliver(actx, gw, principal, art, p)
		cancel()
		if err == nil {
			p.side.served.Record(time.Since(began))
			p.side.served1(time.Since(r.start))
			return
		}
		kind, wait := r.kindOf(ctx, err)
		p.side.kinds[kind].Add(1)
		if wait < 0 || attempt == p.st.attempts || time.Until(deadline) < wait {
			return
		}
		if fqSleep(ctx, wait) != nil {
			return
		}
	}
}

func (r *fqRun) deliver(ctx context.Context, gw *Gateway, principal auth.Principal, art registry.Artifact, p fqPlan) error {
	if p.st.tags {
		res, err := gw.FetchMetadataLiveThrottled(ctx, principal, art, p.adapter)
		if err == nil && res.StatusCode != http.StatusOK {
			err = fmt.Errorf("tag answered %d", res.StatusCode)
		}
		return err
	}
	d, err := gw.Deliver(ctx, principal, art, p.adapter, DeliverOptions{})
	if err != nil || d.Body == nil {
		return err
	}
	defer func() { _ = d.Body.Close() }()
	buf := scaleBuffers.Get().(*[]byte)
	defer scaleBuffers.Put(buf)
	_, err = io.CopyBuffer(io.Discard, d.Body, *buf)
	return err
}

// kindOf names what err told a client, and how long it waits before it asks
// again; a negative wait is not at all.
func (r *fqRun) kindOf(ctx context.Context, err error) (string, time.Duration) {
	var busy *ErrUpstreamBusy
	var backoff *ErrUpstreamBackoff
	var quota *ErrUpstreamQuotaExhausted
	var status *registry.ErrUpstreamStatus
	switch {
	case ctx.Err() != nil:
		return "cut", -1
	case errors.As(err, &busy):
		// Spread as the response that carries it is.
		return "busy", JitteredRetryAfter(busy.RetryAfter)
	case errors.As(err, &backoff):
		return "backoff", backoff.RetryAfter
	case errors.As(err, &quota):
		return "quota", time.Until(quota.Quota.ResetAt)
	case errors.As(err, &status) && isThrottle(status.StatusCode):
		return "throttled", max(status.RetryAfter, time.Second)
	case errors.Is(err, ErrSpoolFull):
		return "spool-full", scaleRetryAfter
	case errors.Is(err, ErrStorageWrite):
		return "storage-write", scaleRetryAfter
	case errors.Is(err, ErrUpstreamStalled), errors.Is(err, errFQHeaderTimeout):
		return "upstream-failed", time.Second
	case errors.Is(err, context.DeadlineExceeded):
		return "timeout", time.Second
	}
	r.otherOnce.Do(func() { r.firstOther = err.Error() })
	return "other", -1
}

// fqRefusals sums cache.refused by reason.
func fqRefusals(reader *sdkmetric.ManualReader) map[string]int64 {
	out := map[string]int64{}
	var rm metricdata.ResourceMetrics
	if err := reader.Collect(context.Background(), &rm); err != nil {
		return out
	}
	for _, sm := range rm.ScopeMetrics {
		for _, m := range sm.Metrics {
			sum, ok := m.Data.(metricdata.Sum[int64])
			if m.Name != "cache.refused" || !ok {
				continue
			}
			for _, dp := range sum.DataPoints {
				reason, _ := dp.Attributes.Value("reason")
				out[reason.AsString()] += dp.Value
			}
		}
	}
	return out
}

func (r *fqRun) report(b *testing.B) {
	b.Helper()
	b.ReportMetric(r.makespan.Seconds(), "makespan-s")
	pulls, gets := 0, int64(0)
	for _, name := range slices.Sorted(maps.Keys(r.sides)) {
		s := r.sides[name]
		if s.tags {
			pulls += s.planned
		} else {
			s.start.Report(b, name+"-start")
			b.ReportMetric(float64(s.unstarted.Load())/float64(max(s.keys, 1)), name+"-unstarted/key")
		}
		s.served.Report(b, name+"-served")
		planned := float64(max(s.planned, 1))
		b.ReportMetric(float64(s.ok.Load())/planned, name+"-ok/request")
		if span := time.Duration(s.lastOK.Load()) - s.from; s.ok.Load() > 0 && span > 0 {
			b.ReportMetric(float64(s.ok.Load())/span.Seconds(), name+"-ok/s")
		}
		for _, k := range fqKinds {
			if n := s.kinds[k].Load(); n > 0 {
				b.ReportMetric(float64(n)/planned, name+"-"+k+"/request")
			}
		}
		b.ReportMetric(float64(s.open.Peak()), name+"-upstream-open-peak")
	}
	for _, name := range slices.Sorted(maps.Keys(r.hosts)) {
		h := r.hosts[name]
		b.ReportMetric(float64(h.open.Peak()), name+"-open-peak")
		for _, caller := range slices.Sorted(maps.Keys(h.callers)) {
			b.ReportMetric(float64(h.callers[caller]), name+"-"+caller+"-requests")
		}
		if n := h.gets.Load(); n > 0 {
			gets += n
			b.ReportMetric(float64(n), name+"-gets")
		}
	}
	if pulls > 0 {
		b.ReportMetric(float64(gets)/float64(pulls), "gets/pull")
	}
	b.ReportMetric(float64(r.inWindow.Load()), "upstream-in-429-window")
	b.ReportMetric(float64(r.throttled.Load()), "upstream-throttled")
	for _, reason := range slices.Sorted(maps.Keys(r.refused)) {
		b.ReportMetric(float64(r.refused[reason]), "refused-"+reason)
	}
	if r.firstOther != "" {
		b.Logf("first unexpected error: %s", r.firstOther)
	}
}

func kib(n ...int64) []int64 {
	out := make([]int64, len(n))
	for i, v := range n {
		out[i] = v << 10
	}
	return out
}

// BenchmarkFillScale_Contention runs the contention cases, each a cold burst
// that meets a quieter or later one on the way to its upstream, at the
// default caps (64 per host and 32 per tenant toward it) unless it says
// otherwise.
func BenchmarkFillScale_Contention(b *testing.B) {
	const ms = time.Millisecond
	cases := []struct {
		name string
		c    fqCase
	}{
		// One tenant's 5,000 cold files and another's 50, on one host.
		{"two-tenants", fqCase{
			hosts: []fqHostSpec{{name: "npm", connRate: 512 << 10}},
			streams: []fqStream{
				{side: "big", tenant: "big", ci: true, host: "npm", keys: 5000, sizes: kib(64)},
				{side: "small", tenant: "small", host: "npm", keys: 50, sizes: kib(64), at: 500 * ms, parallel: 16},
			},
			runFor: 40 * time.Second,
		}},
		// One tenant's two mirrors, 5,000 image layers and manifests and 50
		// tarballs, behind a replica cap of 64: on two hosts, and both on one.
		{"two-mirrors/hosts=2", twoMirrors("npm")},
		{"two-mirrors/hosts=1", twoMirrors("hub")},
		// Two tenants' long holds start together and fill the host; a third
		// tenant's short files arrive a second later.
		{"long-holds", fqCase{
			hosts: []fqHostSpec{{name: "hub", eco: "docker", rtt: 100 * ms, connRate: 256 << 10}},
			streams: []fqStream{
				{side: "long", name: "ci1", tenant: "ci1", ci: true, host: "hub", keys: 96, sizes: kib(1024)},
				{side: "long", name: "ci2", tenant: "ci2", ci: true, host: "hub", keys: 96, sizes: kib(1024)},
				{side: "quiet", tenant: "dev", host: "hub", keys: 8, sizes: kib(64), at: time.Second, parallel: 8},
			},
		}},
		// One tenant across eight hosts, behind a replica cap of 64, and a
		// newcomer on one of them.
		{"many-hosts", manyHosts(8)},
		// 100 tenants on one host: half pull long layers in a burst with five
		// tries each, half short tarballs over five seconds with two.
		{"many-tenants", manyTenants(100)},
		// A CI burst meets 429s with Retry-After for the shared egress from 1s
		// to 4s, while a developer and a tenant with its own credential arrive.
		{"throttle-storm", fqCase{
			hosts: []fqHostSpec{{name: "hub", eco: "docker", connRate: 512 << 10, faults: []fqFault{
				{kind: fqThrottle, from: time.Second, to: 4 * time.Second, caller: "anonymous", status: http.StatusTooManyRequests, retryAfter: 2 * time.Second},
			}}},
			streams: []fqStream{
				{side: "ci", tenant: "ci", ci: true, host: "hub", keys: 2000, sizes: kib(64)},
				{side: "dev", tenant: "dev", host: "hub", keys: 20, sizes: kib(64), at: 2 * time.Second, parallel: 8},
				{side: "paid", tenant: "paid", host: "hub", mirror: "paid-hub", credential: "paid-cred", keys: 20, sizes: kib(64), at: 2 * time.Second, parallel: 8},
			},
			credentials: map[string]*upstreamcred.RateLimit{"paid-cred": nil},
			runFor:      40 * time.Second,
		}},
		// A host that answers nothing, at a replica cap equal to the host's
		// 64: one tenant pulls from it and from a live host, and a developer
		// from the live host. Black-holed before the headers, then stalled
		// after them.
		{"black-hole/mode=headers", blackHole(fqBlackHole)},
		{"black-hole/mode=stall", blackHole(fqStall)},
		// One tenant's CI burst and its developer, one host.
		{"principals", fqCase{
			hosts: []fqHostSpec{{name: "npm", connRate: 256 << 10}},
			streams: []fqStream{
				{side: "ci", tenant: "acme", ci: true, host: "npm", keys: 500, sizes: kib(256)},
				{side: "dev", tenant: "acme", host: "npm", keys: 10, sizes: kib(64), at: time.Second, parallel: 8},
			},
			runFor: 40 * time.Second,
		}},
		// A tenant whose credential allows 2 calls a second bursts beside an
		// anonymous one, and a quiet tenant arrives a second later.
		{"slow-credential", fqCase{
			hosts: []fqHostSpec{{name: "hub", eco: "docker", connRate: 512 << 10}},
			streams: []fqStream{
				{side: "slow", tenant: "slow", ci: true, host: "hub", mirror: "slow-hub", credential: "slow-cred", keys: 300, sizes: kib(64)},
				{side: "fast", tenant: "fast", ci: true, host: "hub", keys: 300, sizes: kib(64)},
				{side: "quiet", tenant: "quiet", host: "hub", keys: 10, sizes: kib(64), at: time.Second, parallel: 8},
			},
			credentials: map[string]*upstreamcred.RateLimit{"slow-cred": {RequestsPerSecond: 2, Burst: 2}},
		}},
		// CI jobs pull 40 tags five at a time in three waves, a manifest
		// staying fresh for 1s, from a Docker Hub that allows the shared egress
		// 100 pulls; a second tenant pulls 5 tags after them.
		{"hub-tag-pulls", hubTagPulls()},
	}
	for _, tc := range cases {
		b.Run(tc.name, func(b *testing.B) { runContention(b, tc.c) })
	}
}

func twoMirrors(npmHost string) fqCase {
	return fqCase{
		hosts: []fqHostSpec{
			{name: "hub", eco: "docker", rtt: 100 * time.Millisecond, connRate: 1 << 20},
			{name: "npm", connRate: 512 << 10},
		},
		streams: []fqStream{
			{side: "oci", tenant: "ci", ci: true, host: "hub", mirror: "ci-hub", keys: 5000, sizes: kib(4, 128, 128, 128)},
			{side: "npm", tenant: "ci", ci: true, host: npmHost, mirror: "ci-npm", keys: 50, sizes: kib(64), at: 500 * time.Millisecond, parallel: 16},
		},
		total:  64,
		runFor: 40 * time.Second,
	}
}

func manyHosts(n int) fqCase {
	c := fqCase{total: 64}
	for i := range n {
		host := "h" + strconv.Itoa(i)
		c.hosts = append(c.hosts, fqHostSpec{name: host, connRate: 512 << 10})
		c.streams = append(c.streams, fqStream{side: "ci", name: "ci-" + host, tenant: "ci", ci: true, host: host, keys: 200, sizes: kib(128)})
	}
	c.streams = append(c.streams, fqStream{side: "newcomer", tenant: "dev", host: "h0", keys: 20, sizes: kib(64), at: time.Second, parallel: 8})
	return c
}

func manyTenants(n int) fqCase {
	c := fqCase{hosts: []fqHostSpec{{name: "hub", eco: "docker", rtt: 100 * time.Millisecond, connRate: 256 << 10}}, runFor: 40 * time.Second}
	for i := range n {
		tenant := fmt.Sprintf("t%02d", i)
		if i < n/2 {
			c.streams = append(c.streams, fqStream{side: "long", name: tenant, tenant: tenant, ci: true, host: "hub", keys: 4, sizes: kib(1024)})
		} else {
			c.streams = append(c.streams, fqStream{side: "short", name: tenant, tenant: tenant, host: "hub", keys: 10, sizes: kib(32), spread: 5 * time.Second, attempts: 2})
		}
	}
	return c
}

func blackHole(kind fqFaultKind) fqCase {
	return fqCase{
		hosts: []fqHostSpec{
			{name: "dead", connRate: 512 << 10, faults: []fqFault{{kind: kind, to: time.Hour}}},
			{name: "live", connRate: 512 << 10},
		},
		streams: []fqStream{
			{side: "ci-dead", tenant: "ci", ci: true, host: "dead", keys: 500, sizes: kib(64)},
			{side: "ci-live", tenant: "ci", ci: true, host: "live", keys: 500, sizes: kib(64)},
			{side: "dev", tenant: "dev", host: "live", keys: 20, sizes: kib(64), at: time.Second, parallel: 8},
		},
		total:         64,
		headerTimeout: 3 * time.Second,
		idleTimeout:   3 * time.Second,
	}
}

func hubTagPulls() fqCase {
	c := fqCase{
		hosts:  []fqHostSpec{{name: "hub", eco: "docker", pulls: 100}},
		fresh:  time.Second,
		runFor: 15 * time.Second,
	}
	for _, at := range []time.Duration{0, 2500 * time.Millisecond, 5 * time.Second} {
		c.streams = append(c.streams, fqStream{side: "ci", name: "ci-repo", tenant: "ci", ci: true, host: "hub", mirror: "ci-hub", keys: 40, waiters: 5, at: at, tags: true})
	}
	c.streams = append(c.streams, fqStream{side: "dev", name: "dev-repo", tenant: "dev", host: "hub", mirror: "dev-hub", keys: 5, at: 6 * time.Second, parallel: 4, tags: true})
	return c
}
