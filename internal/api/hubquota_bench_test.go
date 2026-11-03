package api

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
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
	quotastore "github.com/kurra-dev/kurra/internal/quota"
	"github.com/kurra-dev/kurra/internal/ratelimit"
	"github.com/kurra-dev/kurra/internal/rbac/rbactest"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/storage/memstore"
	"github.com/kurra-dev/kurra/internal/storage/storagetest"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

// The Docker Hub quota cases. Tenants pull images by tag through their own
// anonymous mirror of a fake Docker Hub that meters pulls as Hub does: every
// manifest GET spends one of the caller's pulls and a HEAD spends none, each
// answer carries the ratelimit headers, and a caller with none left is
// answered 429. Every request needs a bearer token from the hub's token
// endpoint. A case reports, per side, what its clients were answered, and for
// the hub the manifest GETs, HEADs and token requests it was sent, and the
// GETs it refused for want of pulls. Each sub-benchmark is one run; use
// BENCHTIME=1x:
//
//	make bench PKG=./internal/api BENCH='BenchmarkHubQuota' BENCHTIME=1x

// hubWindow is the hub's window, longer than any run.
const hubWindow = time.Hour

// hubSpec is the fake hub.
type hubSpec struct {
	// limit is each caller's pulls per window; headDigest whether a HEAD
	// answers with Docker-Content-Digest; rtt is added to every answer.
	limit      int
	headDigest bool
	rtt        time.Duration
	// throttle is a caller every manifest request of which is answered 429.
	throttle string
}

// hubStream is one tenant's clients: parallel runners, each pulling pulls
// times, every apart, from at. A runner's pulls cycle over tags tags of the
// stream's repository, or name a new tag each when distinct is set.
type hubStream struct {
	side, tenant   string
	ci             bool
	parallel       int
	pulls, tags    int
	distinct       bool
	at, every      time.Duration
	repo           string
	sharedDistinct *atomic.Int64
}

// hubCase is one run.
type hubCase struct {
	hub     hubSpec
	streams []hubStream
	// fresh is how long a tag's manifest is served from memory.
	fresh time.Duration
}

// fakeHub is the hub's state during a run.
type fakeHub struct {
	spec hubSpec
	srv  *httptest.Server

	// challenges counts the requests answered 401 for want of a token.
	gets, heads, tokens, challenges, throttled loadtest.Counter

	mu     sync.Mutex
	pulled map[string]int    // pulls per caller
	issued map[string]string // token to caller
}

func newFakeHub(tb testing.TB, spec hubSpec) *fakeHub {
	h := &fakeHub{spec: spec, pulled: map[string]int{}, issued: map[string]string{}}
	h.srv = httptest.NewServer(http.HandlerFunc(h.serve))
	tb.Cleanup(h.srv.Close)
	return h
}

// hubManifest is the manifest tag of repo names, and its digest.
func hubManifest(repo, tag string) ([]byte, string) {
	body := fmt.Appendf(nil, `{"schemaVersion":2,"mediaType":"application/vnd.oci.image.manifest.v1+json",`+
		`"config":{"mediaType":"application/vnd.oci.image.config.v1+json","digest":"sha256:%064x","size":2},`+
		`"layers":[],"annotations":{"ref":"%s:%s"}}`, 0, repo, tag)
	sum := sha256.Sum256(body)
	return body, "sha256:" + hex.EncodeToString(sum[:])
}

func (h *fakeHub) rateHeaders(w http.ResponseWriter, left int) {
	limit := h.spec.limit
	if limit == 0 {
		limit, left = 1<<20, 1<<20
	}
	secs := strconv.Itoa(int(hubWindow.Seconds()))
	w.Header().Set("RateLimit-Limit", strconv.Itoa(limit)+";w="+secs)
	w.Header().Set("RateLimit-Remaining", strconv.Itoa(max(left, 0))+";w="+secs)
}

func (h *fakeHub) serve(w http.ResponseWriter, r *http.Request) {
	if h.spec.rtt > 0 {
		time.Sleep(h.spec.rtt)
	}
	if r.URL.Path == "/token" {
		h.tokens.Add(1)
		caller := "anonymous"
		if user, _, ok := r.BasicAuth(); ok {
			caller = user
		}
		h.mu.Lock()
		token := "tok-" + strconv.Itoa(len(h.issued))
		h.issued[token] = caller
		h.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"token": token, "expires_in": 300})
		return
	}
	repo, ref, ok := strings.Cut(strings.TrimPrefix(r.URL.Path, "/v2/"), "/manifests/")
	if !ok || (r.Method != http.MethodGet && r.Method != http.MethodHead) {
		http.NotFound(w, r)
		return
	}
	h.mu.Lock()
	caller, authed := h.issued[strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")]
	h.mu.Unlock()
	if !authed {
		h.challenges.Add(1)
		w.Header().Set("WWW-Authenticate", fmt.Sprintf(`Bearer realm="%s/token",service="fakehub",scope="repository:%s:pull"`, h.srv.URL, repo))
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	if caller == h.spec.throttle {
		h.throttled.Add(1)
		w.Header().Set("Retry-After", "60")
		w.WriteHeader(http.StatusTooManyRequests)
		return
	}
	body, digest := hubManifest(repo, ref)
	if strings.HasPrefix(ref, "sha256:") {
		// Every manifest of this hub is named by a tag; a digest finds nothing.
		w.WriteHeader(http.StatusNotFound)
		return
	}
	// left is what the caller has after this request, -1 for a GET it has no
	// pull for.
	h.mu.Lock()
	left := h.spec.limit - h.pulled[caller]
	switch {
	case r.Method != http.MethodGet || h.spec.limit == 0:
	case left > 0:
		h.pulled[caller]++
		left--
	default:
		left = -1
	}
	h.mu.Unlock()

	if r.Method == http.MethodHead {
		h.heads.Add(1)
		h.rateHeaders(w, left)
		if h.spec.headDigest {
			w.Header().Set("Docker-Content-Digest", digest)
		}
		w.Header().Set("Content-Type", "application/vnd.oci.image.manifest.v1+json")
		w.Header().Set("Content-Length", strconv.Itoa(len(body)))
		w.WriteHeader(http.StatusOK)
		return
	}
	h.gets.Add(1)
	if left < 0 {
		h.throttled.Add(1)
		h.rateHeaders(w, 0)
		w.Header().Set("Retry-After", strconv.Itoa(int(hubWindow.Seconds())))
		w.WriteHeader(http.StatusTooManyRequests)
		return
	}
	h.rateHeaders(w, left)
	w.Header().Set("Docker-Content-Digest", digest)
	w.Header().Set("Content-Type", "application/vnd.oci.image.manifest.v1+json")
	w.Header().Set("Content-Length", strconv.Itoa(len(body)))
	_, _ = w.Write(body)
}

// hubTokens is a kurra token per tenant.
type hubTokens struct {
	fakeOCITokenStore
	byToken map[string]auth.Principal
}

func (s *hubTokens) VerifyToken(_ context.Context, plaintext string) (auth.Principal, error) {
	p, ok := s.byToken[plaintext]
	if !ok {
		return auth.Principal{}, auth.ErrInvalidToken
	}
	return p, nil
}

// hubSide is what one side's clients were answered.
type hubSide struct {
	planned       int
	ok, throttled loadtest.Counter
	other         loadtest.Counter
	latency       loadtest.Latencies
	otherOnce     sync.Once
	firstOther    string
}

func runHubQuota(b *testing.B, c hubCase) {
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.DiscardHandler))
	b.Cleanup(func() { slog.SetDefault(prev) })
	SetAllowPrivateUpstreams(true)
	b.Cleanup(func() { SetAllowPrivateUpstreams(false) })
	var hub *fakeHub
	var sides map[string]*hubSide
	for b.Loop() {
		hub, sides = runHubQuotaOnce(b, c)
	}
	reportHubQuota(b, hub, sides)
}

func runHubQuotaOnce(b *testing.B, c hubCase) (*fakeHub, map[string]*hubSide) {
	hub := newFakeHub(b, c.hub)
	gw := cache.New(storagetest.Shared{Store: memstore.New()}, cache.WithMetadataFreshness(c.fresh, 0))
	gw.Quota = quotastore.Adapter{Store: quotastore.NewMemStore()}
	tokens := &hubTokens{byToken: map[string]auth.Principal{}}
	deps := Deps{
		Gateway:            gw,
		Tokens:             tokens,
		PermissionResolver: NewPermissionResolver(rbactest.NewStore(), nil),
		Usage:              &fakeOCIUsageStore{},
		UpstreamHTTPClient: &http.Client{Transport: &http.Transport{MaxIdleConnsPerHost: 512}},
		// The tenant limits are off: the clients meet only the hub's.
		RateLimitTokens:      ratelimit.NewTokenBucket(),
		RateLimitConcurrency: ratelimit.NewConcurrencyLimiter(),
	}
	handler := NewOCIHostHandler(deps)

	type plan struct {
		st   hubStream
		side *hubSide
		reg  registries.Registry
		tok  string
	}
	sides := map[string]*hubSide{}
	regs := map[string]registries.Registry{}
	plans := make([]plan, 0, len(c.streams))
	for _, st := range c.streams {
		side, ok := sides[st.side]
		if !ok {
			side = &hubSide{}
			sides[st.side] = side
		}
		side.planned += st.parallel * st.pulls
		reg, ok := regs[st.tenant]
		if !ok {
			reg = registries.Registry{
				ID: fmt.Sprintf("%08x-0000-4000-8000-000000000000", len(regs)+1), TenantID: st.tenant,
				Ecosystem: ecosystem.Docker, Kind: registries.KindMirror, Slug: "hub-" + st.tenant,
				Hostname: "hub-" + st.tenant + ".registry.test", UpstreamURL: hub.srv.URL,
			}
			regs[st.tenant] = reg
		}
		principal := auth.Principal{TenantID: st.tenant, UserID: st.tenant + "-dev", Role: tenancy.RolePublisher, RoleID: string(tenancy.RolePublisher)}
		if st.ci {
			principal = auth.Principal{TenantID: st.tenant, ServicePrincipalID: st.tenant + "-ci", Role: tenancy.RolePublisher, RoleID: string(tenancy.RolePublisher)}
		}
		tok := "kurra_" + st.tenant
		tokens.byToken[tok] = principal
		st.repo = cmp.Or(st.repo, st.tenant+"/app")
		if st.distinct && st.sharedDistinct == nil {
			st.sharedDistinct = &atomic.Int64{}
		}
		plans = append(plans, plan{st: st, side: side, reg: reg, tok: tok})
	}

	start := time.Now()
	var wg sync.WaitGroup
	for _, p := range plans {
		for runner := range p.st.parallel {
			wg.Go(func() {
				time.Sleep(time.Until(start.Add(p.st.at)))
				for j := range p.st.pulls {
					if j > 0 && p.st.every > 0 {
						time.Sleep(p.st.every)
					}
					tag := "t" + strconv.Itoa((runner+j)%max(p.st.tags, 1))
					if p.st.distinct {
						tag = "d" + strconv.FormatInt(p.st.sharedDistinct.Add(1), 10)
					}
					pullHubTag(b.Context(), handler, p.reg, p.tok, p.st.repo, tag, p.side)
				}
			})
		}
	}
	wg.Wait()
	return hub, sides
}

// pullHubTag asks for repo's manifest by tag, as `docker pull repo:tag` first
// does.
func pullHubTag(ctx context.Context, handler http.Handler, reg registries.Registry, token, repo, tag string, side *hubSide) {
	req := httptest.NewRequestWithContext(registries.NewContext(ctx, reg), http.MethodGet, "/v2/"+repo+"/manifests/"+tag, nil)
	req.Host = reg.Hostname
	req.Header.Set("Authorization", "Bearer "+token)
	rec := httptest.NewRecorder()
	began := time.Now()
	handler.ServeHTTP(rec, req)
	side.latency.Record(time.Since(began))
	switch rec.Code {
	case http.StatusOK:
		side.ok.Add(1)
	case http.StatusTooManyRequests:
		side.throttled.Add(1)
	default:
		side.other.Add(1)
		side.otherOnce.Do(func() { side.firstOther = strconv.Itoa(rec.Code) + " " + rec.Body.String() })
	}
}

func reportHubQuota(b *testing.B, hub *fakeHub, sides map[string]*hubSide) {
	b.Helper()
	pulls := 0
	for _, name := range slices.Sorted(maps.Keys(sides)) {
		s := sides[name]
		pulls += s.planned
		planned := float64(max(s.planned, 1))
		b.ReportMetric(float64(s.ok.Load()), name+"-ok")
		b.ReportMetric(float64(s.throttled.Load()), name+"-429")
		if n := s.other.Load(); n > 0 {
			b.ReportMetric(float64(n)/planned, name+"-other/request")
			b.Logf("%s: first unexpected answer: %s", name, s.firstOther)
		}
		s.latency.Report(b, name)
	}
	gets, heads, tokens, challenges := float64(hub.gets.Load()), float64(hub.heads.Load()), float64(hub.tokens.Load()), float64(hub.challenges.Load())
	b.ReportMetric(gets, "hub-gets")
	b.ReportMetric(heads, "hub-heads")
	b.ReportMetric(tokens, "hub-tokens")
	b.ReportMetric(challenges, "hub-401s")
	b.ReportMetric(float64(hub.throttled.Load()), "hub-gets-past-limit")
	if pulls > 0 {
		b.ReportMetric(gets/float64(pulls), "hub-gets/pull")
		b.ReportMetric((gets+heads+tokens+challenges)/float64(pulls), "hub-requests/pull")
	}
}

// BenchmarkHubQuota runs the Docker Hub quota cases.
func BenchmarkHubQuota(b *testing.B) {
	const ms = time.Millisecond
	ciTags := func(headDigest bool) hubCase {
		return hubCase{
			hub:   hubSpec{headDigest: headDigest, rtt: 5 * ms},
			fresh: 250 * ms,
			streams: []hubStream{
				{side: "ci", tenant: "ci", ci: true, parallel: 50, pulls: 40, tags: 10, every: 100 * ms},
			},
		}
	}
	cases := []struct {
		name string
		c    hubCase
	}{
		// 50 CI runners pull 10 tags over and over for about 4s, a manifest
		// staying fresh for 250ms: a tag past that is revalidated with a HEAD
		// where the hub's HEAD names the digest, and with a GET where it does
		// not.
		{"ci-tag-pulls/head-digest=yes", ciTags(true)},
		{"ci-tag-pulls/head-digest=no", ciTags(false)},
		// 32 CI runners pull 416 distinct tags at once from a hub that allows
		// 100: what the hub is sent past its last pull.
		{"over-limit", hubCase{
			hub: hubSpec{limit: 100, headDigest: true, rtt: 20 * ms},
			streams: []hubStream{
				{side: "ci", tenant: "ci", ci: true, parallel: 32, pulls: 13, distinct: true},
			},
		}},
		// Three tenants share the anonymous limit of 90. Each pulls a tag first;
		// then one bursts 320 distinct tags, and the other two pull 32 each two
		// seconds later.
		{"anonymous-share", hubCase{
			hub: hubSpec{limit: 90, headDigest: true, rtt: 10 * ms},
			streams: []hubStream{
				{side: "big", tenant: "big", ci: true, parallel: 1, pulls: 1, tags: 1, repo: "big/warm"},
				{side: "b", tenant: "b", parallel: 1, pulls: 1, tags: 1, repo: "b/warm"},
				{side: "c", tenant: "c", parallel: 1, pulls: 1, tags: 1, repo: "c/warm"},
				{side: "big", tenant: "big", ci: true, parallel: 16, pulls: 20, distinct: true, at: 200 * ms},
				{side: "b", tenant: "b", parallel: 4, pulls: 8, distinct: true, at: 2 * time.Second},
				{side: "c", tenant: "c", parallel: 4, pulls: 8, distinct: true, at: 2 * time.Second},
			},
		}},
	}
	for _, tc := range cases {
		b.Run(tc.name, func(b *testing.B) { runHubQuota(b, tc.c) })
	}
}
