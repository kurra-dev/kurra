package api

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"log/slog"
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/loadtest"
	"github.com/kurra-dev/kurra/internal/ratelimit"
	"github.com/kurra-dev/kurra/internal/rbac/rbactest"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/storage/memstore"
	"github.com/kurra-dev/kurra/internal/storage/storagetest"
	"github.com/kurra-dev/kurra/internal/tenancy"
	"github.com/kurra-dev/kurra/internal/usage/usagetest"
)

// The inbound limit cases. One tenant's clients pull layers from its Docker
// mirror through the tenant's request rate and concurrency limits: CI runners
// of one service principal, each with a token of its own as workload identity
// mints them, and a developer. A layer is either held already (a hit) or cold,
// fetched from an upstream that answers after the case's delay. Per side a
// case reports what its clients were answered, the time to the response's
// first byte (start) and to its end (served) of the answers that were 200, and
// for the closed-loop sides the 200s per second. Each sub-benchmark is one
// run; use BENCHTIME=1x:
//
//	make bench PKG=./internal/api BENCH='BenchmarkInbound' BENCHTIME=1x

// What a stream's requests ask for.
type inboundAsk uint8

const (
	// inboundHit asks for one of the layers held before the run.
	inboundHit inboundAsk = iota + 1
	// inboundCold asks for a layer nobody has asked for.
	inboundCold
	// inboundShared asks for one of the case's shared cold layers.
	inboundShared
)

// inboundStream is one side's clients: parallel runners, from at, each making
// requests requests every apart, or, with requests 0, asking again as soon as
// an answer comes (a 429 after a short pause) until every other stream is
// done.
type inboundStream struct {
	side string
	// ci names the service principal whose tokens the runners use; empty is
	// the developer.
	ci       string
	parallel int
	requests int
	ask      inboundAsk
	at       time.Duration
	every    time.Duration
}

// inboundCase is one run.
type inboundCase struct {
	rps         float64
	burst       int
	concurrency int
	// delay is the upstream's time to answer a cold layer.
	delay time.Duration
	// shared is how many shared cold layers there are.
	shared  int
	streams []inboundStream
}

// inboundRetryPause is how long a closed-loop runner leaves after a 429.
const inboundRetryPause = 5 * time.Millisecond

// inboundCITokens is how many tokens a CI service principal's runners use.
const inboundCITokens = 40

// inboundHits is how many layers are held before the run.
const inboundHits = 16

// inboundLayerBytes is a layer's size.
const inboundLayerBytes = 4 << 10

// inboundUpstream serves the layers it was given, by digest, after delay
// nanoseconds.
type inboundUpstream struct {
	delay   atomic.Int64
	fetches loadtest.Counter
	layers  sync.Map // digest -> []byte
}

func (u *inboundUpstream) Name() string { return "docker" }

func (u *inboundUpstream) Fetch(ctx context.Context, art registry.Artifact) (io.ReadCloser, error) {
	u.fetches.Add(1)
	body, ok := u.layers.Load(strings.TrimPrefix(art.Path, "blobs/"))
	if !ok {
		return nil, &registry.ErrUpstreamStatus{StatusCode: http.StatusNotFound}
	}
	if d := time.Duration(u.delay.Load()); d > 0 {
		t := time.NewTimer(d)
		defer t.Stop()
		select {
		case <-t.C:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	return io.NopCloser(bytes.NewReader(body.([]byte))), nil
}

// layer makes the layer named name and returns its digest.
func (u *inboundUpstream) layer(name string) string {
	body := bytes.Repeat([]byte(name+"\n"), inboundLayerBytes/(len(name)+1)+1)[:inboundLayerBytes]
	sum := sha256.Sum256(body)
	digest := "sha256:" + hex.EncodeToString(sum[:])
	u.layers.Store(digest, body)
	return digest
}

// inboundSide is what one side's clients were answered.
type inboundSide struct {
	ok, limited, other loadtest.Counter
	start, served      loadtest.Latencies
	otherOnce          sync.Once
	firstOther         string
	closedLoop         bool
}

// timedRecorder notes when the response's first byte was written.
type timedRecorder struct {
	*httptest.ResponseRecorder
	once  sync.Once
	first time.Time
}

func (r *timedRecorder) mark() { r.once.Do(func() { r.first = time.Now() }) }

func (r *timedRecorder) WriteHeader(code int) {
	r.mark()
	r.ResponseRecorder.WriteHeader(code)
}

func (r *timedRecorder) Write(p []byte) (int, error) {
	r.mark()
	return r.ResponseRecorder.Write(p)
}

// inboundRun is a case's state during a run.
type inboundRun struct {
	handler  http.Handler
	reg      registries.Registry
	upstream *inboundUpstream
	hits     []string
	shared   []string
	cold     atomic.Int64
	ciTokens map[string][]string
	sides    map[string]*inboundSide
	elapsed  time.Duration
	// principals counts the requests parked and resumed.
	principals *PrincipalLimits
}

func runInbound(b *testing.B, c inboundCase) {
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.DiscardHandler))
	b.Cleanup(func() { slog.SetDefault(prev) })
	var run *inboundRun
	for b.Loop() {
		run = runInboundOnce(b, c)
	}
	reportInbound(b, run)
}

func runInboundOnce(b *testing.B, c inboundCase) *inboundRun {
	upstream := &inboundUpstream{}
	orig := ociAdapterFactory
	ociAdapterFactory = func(ecosystem.Ecosystem, string) registry.Adapter { return upstream }
	b.Cleanup(func() { ociAdapterFactory = orig })

	tokens := &hubTokens{byToken: map[string]auth.Principal{}}
	dev := auth.Principal{TenantID: "t1", UserID: "dev", Role: tenancy.RolePublisher, RoleID: string(tenancy.RolePublisher)}
	tokens.byToken["kurra_dev"] = dev
	run := &inboundRun{
		reg: registries.Registry{
			ID: "21111111-1111-4111-8111-111111111111", TenantID: "t1", Ecosystem: ecosystem.Docker, Kind: registries.KindMirror,
			Slug: "mirror", Hostname: "mirror.registry.test", UpstreamURL: "https://upstream.registry.test",
		},
		upstream: upstream,
		sides:    map[string]*inboundSide{},
	}
	run.ciTokens = map[string][]string{}
	for _, st := range c.streams {
		if st.ci == "" || run.ciTokens[st.ci] != nil {
			continue
		}
		for i := range inboundCITokens {
			tok := "kurra_" + st.ci + "_" + strconv.Itoa(i)
			tokens.byToken[tok] = auth.Principal{
				TenantID: "t1", ServicePrincipalID: st.ci, TokenID: st.ci + "-token-" + strconv.Itoa(i),
				Role: tenancy.RolePublisher, RoleID: string(tenancy.RolePublisher),
			}
			run.ciTokens[st.ci] = append(run.ciTokens[st.ci], tok)
		}
	}
	deps := Deps{
		Gateway:                     cache.New(storagetest.Shared{Store: memstore.New()}),
		Tokens:                      tokens,
		PermissionResolver:          NewPermissionResolver(rbactest.NewStore(), nil),
		Usage:                       &usagetest.Store{},
		RateLimitTokens:             ratelimit.NewTokenBucket(),
		RateLimitConcurrency:        ratelimit.NewConcurrencyLimiter(),
		RateLimitPrincipals:         NewPrincipalLimits(),
		RateLimitDefaultRPS:         c.rps,
		RateLimitDefaultBurst:       c.burst,
		RateLimitDefaultConcurrency: c.concurrency,
	}
	run.principals = deps.RateLimitPrincipals

	// The hits are fetched through a handler of their own limits, so the
	// run starts with the tenant's full.
	warm := deps
	warm.RateLimitTokens, warm.RateLimitConcurrency = ratelimit.NewTokenBucket(), ratelimit.NewConcurrencyLimiter()
	warm.RateLimitPrincipals = NewPrincipalLimits()
	warmHandler := NewOCIHostHandler(warm)
	for i := range inboundHits {
		digest := upstream.layer("hit-" + strconv.Itoa(i))
		run.hits = append(run.hits, digest)
		rec := httptest.NewRecorder()
		warmHandler.ServeHTTP(rec, run.request(b.Context(), "kurra_dev", digest))
		if rec.Code != http.StatusOK {
			b.Fatalf("warming a layer answered %d: %s", rec.Code, rec.Body.String())
		}
	}
	for i := range c.shared {
		run.shared = append(run.shared, upstream.layer("shared-"+strconv.Itoa(i)))
	}
	upstream.fetches.Reset()
	upstream.delay.Store(int64(c.delay))
	run.handler = NewOCIHostHandler(deps)

	var paced, closed sync.WaitGroup
	done := make(chan struct{})
	start := time.Now()
	for _, st := range c.streams {
		side, ok := run.sides[st.side]
		if !ok {
			side = &inboundSide{}
			run.sides[st.side] = side
		}
		side.closedLoop = side.closedLoop || st.requests == 0
		wg := &paced
		if st.requests == 0 {
			wg = &closed
		}
		for runner := range st.parallel {
			wg.Go(func() {
				time.Sleep(time.Until(start.Add(st.at)))
				for j := 0; st.requests == 0 || j < st.requests; j++ {
					if st.requests == 0 {
						select {
						case <-done:
							return
						default:
						}
					} else if j > 0 && st.every > 0 {
						time.Sleep(st.every)
					}
					token := "kurra_dev"
					if pool := run.ciTokens[st.ci]; st.ci != "" {
						token = pool[(runner+j)%len(pool)]
					}
					code := run.pull(b.Context(), token, run.digest(st.ask, runner+j), side)
					if code == http.StatusTooManyRequests && st.requests == 0 {
						time.Sleep(inboundRetryPause)
					}
				}
			})
		}
	}
	paced.Wait()
	close(done)
	closed.Wait()
	run.elapsed = time.Since(start)
	return run
}

// digest is the layer a request of ask asks for; n spreads the shared ones.
func (r *inboundRun) digest(ask inboundAsk, n int) string {
	switch ask {
	case inboundHit:
		return r.hits[n%len(r.hits)]
	case inboundShared:
		return r.shared[n%len(r.shared)]
	}
	return r.upstream.layer("cold-" + strconv.FormatInt(r.cold.Add(1), 10))
}

func (r *inboundRun) request(ctx context.Context, token, digest string) *http.Request {
	req := httptest.NewRequestWithContext(registries.NewContext(ctx, r.reg), http.MethodGet, "/v2/team/app/blobs/"+digest, nil)
	req.Host = r.reg.Hostname
	req.Header.Set("Authorization", "Bearer "+token)
	return req
}

// pull asks for digest with token and records the answer on side.
func (r *inboundRun) pull(ctx context.Context, token, digest string, side *inboundSide) (code int) {
	rec := &timedRecorder{ResponseRecorder: httptest.NewRecorder()}
	began := time.Now()
	func() {
		defer func() {
			if v := recover(); v != nil {
				if v != http.ErrAbortHandler {
					panic(v)
				}
				code = -1
			}
		}()
		r.handler.ServeHTTP(rec, r.request(ctx, token, digest))
		code = rec.Code
	}()
	switch {
	case code == http.StatusOK && rec.Body.Len() == inboundLayerBytes:
		side.ok.Add(1)
		side.start.Record(rec.first.Sub(began))
		side.served.Record(time.Since(began))
	case code == http.StatusTooManyRequests:
		side.limited.Add(1)
	default:
		side.other.Add(1)
		side.otherOnce.Do(func() { side.firstOther = strconv.Itoa(code) + " " + rec.Body.String() })
	}
	return code
}

func reportInbound(b *testing.B, run *inboundRun) {
	b.Helper()
	for _, name := range slices.Sorted(maps.Keys(run.sides)) {
		s := run.sides[name]
		b.ReportMetric(float64(s.ok.Load()), name+"-ok")
		b.ReportMetric(float64(s.limited.Load()), name+"-429")
		if n := s.other.Load(); n > 0 {
			b.ReportMetric(float64(n), name+"-other")
			b.Logf("%s: first unexpected answer: %s", name, s.firstOther)
		}
		if s.closedLoop && run.elapsed > 0 {
			b.ReportMetric(float64(s.ok.Load())/run.elapsed.Seconds(), name+"-ok/s")
		}
		s.start.Report(b, name+"-start")
		s.served.Report(b, name+"-served")
	}
	b.ReportMetric(float64(run.upstream.fetches.Load()), "upstream-fetches")
	b.ReportMetric(float64(run.principals.parks.Load()), "parked")
	b.ReportMetric(float64(run.principals.resumes.Load()), "resumed")
	b.ReportMetric(float64(run.principals.parkRefusals.Load()), "queue-full")
}

// BenchmarkInbound runs the inbound limit cases.
func BenchmarkInbound(b *testing.B) {
	const ms = time.Millisecond
	cases := []struct {
		name string
		c    inboundCase
	}{
		// CI's 32 runners ask for held layers as fast as they are answered,
		// spending the tenant's request rate (100/s, burst 200), while the
		// developer asks for one every 20 ms.
		{"ci-rate", inboundCase{
			rps: 100, burst: 200,
			streams: []inboundStream{
				{side: "ci", ci: "ci", parallel: 32, ask: inboundHit},
				{side: "dev", parallel: 1, requests: 60, every: 20 * ms, ask: inboundHit, at: 100 * ms},
			},
		}},
		// CI's 64 runners ask for cold layers an upstream answers in 200 ms,
		// against the tenant's 20 requests in flight, while the developer asks
		// for held layers and its own cold ones.
		{"ci-concurrency", inboundCase{
			concurrency: 20, delay: 200 * ms,
			streams: []inboundStream{
				{side: "ci", ci: "ci", parallel: 64, ask: inboundCold},
				{side: "dev-hit", parallel: 1, requests: 40, every: 25 * ms, ask: inboundHit, at: 100 * ms},
				{side: "dev-cold", parallel: 1, requests: 10, every: 100 * ms, ask: inboundCold, at: 100 * ms},
			},
		}},
		// 200 CI runners ask at once for four cold layers an upstream answers
		// in 500 ms, ten times the tenant's 20 requests in flight; the
		// developer asks for held layers beside them, and for one of the four.
		{"parking", inboundCase{
			concurrency: 20, delay: 500 * ms, shared: 4,
			streams: []inboundStream{
				{side: "ci", ci: "ci", parallel: 200, requests: 1, ask: inboundShared},
				{side: "dev-hit", parallel: 1, requests: 40, every: 20 * ms, ask: inboundHit, at: 50 * ms},
				{side: "dev-cold", parallel: 1, requests: 1, ask: inboundShared, at: 100 * ms},
			},
		}},
		// As parking, with the 200 runners split between two service
		// principals.
		{"parking-two-ci", inboundCase{
			concurrency: 20, delay: 500 * ms, shared: 4,
			streams: []inboundStream{
				{side: "ci", ci: "ci-a", parallel: 100, requests: 1, ask: inboundShared},
				{side: "ci", ci: "ci-b", parallel: 100, requests: 1, ask: inboundShared},
				{side: "dev-hit", parallel: 1, requests: 40, every: 20 * ms, ask: inboundHit, at: 50 * ms},
				{side: "dev-cold", parallel: 1, requests: 1, ask: inboundShared, at: 100 * ms},
			},
		}},
	}
	for _, tc := range cases {
		b.Run(tc.name, func(b *testing.B) { runInbound(b, tc.c) })
	}
}
