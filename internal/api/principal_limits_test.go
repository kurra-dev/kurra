package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/ratelimit"
)

// fakeLimitClock is a clock a test moves by hand.
type fakeLimitClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *fakeLimitClock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *fakeLimitClock) advance(d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	c.mu.Unlock()
}

func newTestPrincipalLimits() (*PrincipalLimits, *fakeLimitClock) {
	clock := &fakeLimitClock{t: time.Date(2026, 11, 2, 12, 0, 0, 0, time.UTC)}
	l := NewPrincipalLimits()
	l.now = clock.now
	return l, clock
}

// limitHolder takes slots of one tenant for principals and keeps them until
// told to give them back.
type limitHolder struct {
	t       *testing.T
	l       *PrincipalLimits
	backend ratelimit.Concurrency
	limit   int
	held    map[string][]*inboundSlot
}

func newLimitHolder(t *testing.T, l *PrincipalLimits, limit int) *limitHolder {
	return &limitHolder{t: t, l: l, backend: ratelimit.NewConcurrencyLimiter(), limit: limit, held: map[string][]*inboundSlot{}}
}

// take asks for a slot for principal and returns the refusal's reason, or ""
// when it was given one.
func (h *limitHolder) take(principal string) string {
	h.t.Helper()
	s, refused := h.l.admit("t1", principal, ratelimit.NewTokenBucket(), h.backend, 0, 0, h.limit)
	if refused != nil {
		return refused.reason
	}
	h.held[principal] = append(h.held[principal], s)
	return ""
}

// takeN takes n slots for principal, failing the test on a refusal.
func (h *limitHolder) takeN(principal string, n int) {
	h.t.Helper()
	for i := range n {
		if reason := h.take(principal); reason != "" {
			h.t.Fatalf("%s's slot %d of %d refused: %s", principal, i+1, n, reason)
		}
	}
}

// giveBack gives n of principal's slots back.
func (h *limitHolder) giveBack(principal string, n int) {
	h.t.Helper()
	for range n {
		slots := h.held[principal]
		slots[len(slots)-1].done()
		h.held[principal] = slots[:len(slots)-1]
	}
}

// A principal alone takes every slot of its tenant, and its own refusals at
// the limit never hold it out of the reserve: under the work-conserving rule
// it loses nothing.
func TestPrincipalLimits_ALonePrincipalLosesNothing(t *testing.T) {
	l, clock := newTestPrincipalLimits()
	h := newLimitHolder(t, l, 8)
	h.takeN("ci", 8)
	if reason := h.take("ci"); reason != rejectConcurrency {
		t.Fatalf("the ninth slot: %q, want %q", reason, rejectConcurrency)
	}
	h.giveBack("ci", 2)
	clock.advance(time.Second)
	h.takeN("ci", 2)
	if n := h.backend.InUse("t1"); n != 8 {
		t.Fatalf("in use = %d, want all 8", n)
	}
}

// Once a light principal is refused, a heavy one is held to L - R for 10 s,
// and may use the reserve again after.
func TestPrincipalLimits_AHeavyPrincipalIsHeldOutOfTheReserveAfterALightOneIsRefused(t *testing.T) {
	l, clock := newTestPrincipalLimits()
	h := newLimitHolder(t, l, 8) // R = 2, L - R = 6
	h.takeN("ci", 8)
	if reason := h.take("dev"); reason != rejectConcurrency {
		t.Fatalf("the developer at a full tenant: %q, want %q", reason, rejectConcurrency)
	}
	h.giveBack("ci", 3)
	h.takeN("ci", 1) // 6 in use: below L - R it still takes one
	if reason := h.take("ci"); reason != rejectPrincipalConcurrency {
		t.Fatalf("CI at L - R after the developer was refused: %q, want %q", reason, rejectPrincipalConcurrency)
	}
	clock.advance(principalWantWindow - time.Millisecond)
	if reason := h.take("ci"); reason != rejectPrincipalConcurrency {
		t.Fatalf("CI just inside the window: %q, want %q", reason, rejectPrincipalConcurrency)
	}
	clock.advance(time.Millisecond)
	h.takeN("ci", 2)
}

// With CI held to its limit because a light principal wanted a slot, another
// developer's first request starts, and so does its second, up to R.
func TestPrincipalLimits_ADeveloperStartsWhileCIHoldsItsLimit(t *testing.T) {
	l, _ := newTestPrincipalLimits()
	h := newLimitHolder(t, l, 20) // R = 5, L - R = 15
	h.takeN("ci", 20)
	if reason := h.take("dev-a"); reason != rejectConcurrency {
		t.Fatalf("dev-a at a full tenant: %q", reason)
	}
	h.giveBack("ci", 5)
	if reason := h.take("ci"); reason != rejectPrincipalConcurrency {
		t.Fatalf("CI at its limit: %q, want %q", reason, rejectPrincipalConcurrency)
	}
	h.takeN("dev-b", 5)
	if reason := h.take("dev-b"); reason != rejectConcurrency {
		t.Fatalf("dev-b past R at a full tenant: %q, want %q", reason, rejectConcurrency)
	}
}

// The reserve and the cap come from the backend's effective limit, as a
// per-replica backend divides it.
func TestPrincipalLimits_TheReserveIsOfTheEffectiveLimit(t *testing.T) {
	l, _ := newTestPrincipalLimits()
	h := newLimitHolder(t, l, 40)
	h.backend = halvedConcurrency{ratelimit.NewConcurrencyLimiter()} // 20 here: R = 5
	h.takeN("ci", 20)
	if reason := h.take("dev"); reason != rejectConcurrency {
		t.Fatalf("dev at the effective limit: %q", reason)
	}
	h.giveBack("ci", 5)
	if reason := h.take("ci"); reason != rejectPrincipalConcurrency {
		t.Fatalf("CI at the effective L - R: %q, want %q", reason, rejectPrincipalConcurrency)
	}
	h.takeN("dev", 5)
}

// Racing requests of a heavy principal, held out of the reserve, never take
// the tenant past L - R, however they interleave with their releases, while a
// light principal's still reach L.
func TestPrincipalLimits_RacingHeavyRequestsStayBelowTheReserve(t *testing.T) {
	const limit, reserve = 8, 2
	l, _ := newTestPrincipalLimits()
	backend := ratelimit.NewConcurrencyLimiter()
	take := func(principal string) *inboundSlot {
		s, _ := l.admit("t1", principal, ratelimit.NewTokenBucket(), backend, 0, 0, limit)
		return s
	}
	// The developer is refused at a full tenant: CI is held out from now on.
	full := make([]*inboundSlot, limit)
	for i := range full {
		full[i] = take("ci")
	}
	if take("dev") != nil {
		t.Fatal("the developer was given a slot of a full tenant")
	}
	for _, s := range full {
		s.done()
	}

	var wg sync.WaitGroup
	var over atomic.Int64
	for range 16 {
		wg.Go(func() {
			for range 500 {
				if s := take("ci"); s != nil {
					if n := backend.InUse("t1"); n > limit-reserve {
						over.Add(1)
					}
					s.done()
				}
			}
		})
	}
	wg.Wait()
	if n := over.Load(); n != 0 {
		t.Fatalf("CI alone took the tenant past L - R %d times", n)
	}
	held := make([]*inboundSlot, 0, limit)
	for range limit - reserve {
		held = append(held, take("ci"))
	}
	for range reserve {
		s := take("dev")
		if s == nil {
			t.Fatal("the developer was refused the reserve")
		}
		held = append(held, s)
	}
	if n := backend.InUse("t1"); n != limit {
		t.Fatalf("in use = %d, want %d", n, limit)
	}
	for _, s := range held {
		s.done()
	}
}

// A slot is its request's context: it answers the request context's values
// and ends with it. That a fill finds it there is
// TestOCIMirror_PullsBeyondTheParkedCapAreRefusedWithoutAFill.
func TestInboundSlot_IsItsRequestsContext(t *testing.T) {
	type key struct{}
	parent, cancel := context.WithCancel(context.WithValue(context.Background(), key{}, "v"))
	s := &inboundSlot{Context: parent}
	if s.Value(key{}) != "v" || cache.IsInboundSlotKey(key{}) {
		t.Fatal("the slot does not answer its request context's values")
	}
	child, stop := context.WithCancel(s)
	defer stop()
	cancel()
	select {
	case <-child.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("a context below the slot did not end with the request's")
	}
}

// halvedConcurrency holds a key to half the limit it is given, as a replica
// of two does.
type halvedConcurrency struct{ *ratelimit.ConcurrencyLimiter }

func (h halvedConcurrency) TryAcquire(key string, limit int) (bool, func()) {
	return h.ConcurrencyLimiter.TryAcquire(key, h.Limit(limit))
}

func (h halvedConcurrency) Limit(limit int) int { return max(1, limit/2) }

// A concurrency of 0 or less is off: nothing is held or refused.
func TestPrincipalLimits_NoConcurrencyLimitHoldsNothing(t *testing.T) {
	l, _ := newTestPrincipalLimits()
	h := newLimitHolder(t, l, 0)
	h.takeN("ci", 100)
	if n := h.backend.InUse("t1"); n != 0 {
		t.Fatalf("in use = %d, want 0", n)
	}
}

// Idle principals, and then their tenant, are forgotten; one holding a slot is
// not.
func TestPrincipalLimits_SweepForgetsIdlePrincipals(t *testing.T) {
	l, clock := newTestPrincipalLimits()
	h := newLimitHolder(t, l, 8)
	h.takeN("ci", 1)
	h.takeN("dev", 1)
	h.giveBack("dev", 1)
	clock.advance(principalIdle + time.Second)
	l.sweep(clock.now())
	tenant, ok := l.tenant("t1")
	if !ok {
		t.Fatal("the tenant was forgotten while CI holds a slot")
	}
	if _, ok := tenant.principals["dev"]; ok {
		t.Fatal("the idle developer was kept")
	}
	h.giveBack("ci", 1)
	clock.advance(principalIdle + time.Second)
	l.sweep(clock.now())
	if _, ok := l.tenant("t1"); ok {
		t.Fatal("the tenant was kept with no principal left")
	}
	// A request after the sweep finds a new tenant, not the forgotten one.
	h.takeN("ci", 1)
	if tenant2, _ := l.tenant("t1"); tenant2 == tenant || tenant2.gone {
		t.Fatal("a request after the sweep used the forgotten tenant")
	}
}

// newPrincipalTestRouter is the with*Auth -> TenantRateLimit -> handler chain,
// with the principal named by each request's token. A request whose token has
// a channel in holds keeps its slot until that channel closes. The handler
// answers with the request's principal key.
func newPrincipalTestRouter(deps Deps, principals map[string]auth.Principal, holds map[string]chan struct{}) *gin.Engine {
	engine := newEngine(deps)
	engine.GET("/test",
		func(c *gin.Context) { c.Set(principalContextKey, principals[c.GetHeader("Authorization")]) },
		TenantRateLimit(deps),
		func(c *gin.Context) {
			if hold, ok := holds[c.GetHeader("Authorization")]; ok {
				<-hold
			}
			c.String(http.StatusOK, auth.PrincipalKey(c.Request.Context(), PrincipalFrom(c)))
		},
	)
	return engine
}

// Forty workload-identity tokens of one service principal are one principal:
// once a developer is refused, they are held to L - R together, where forty
// principals would each be light, and the developer's next request starts.
func TestTenantRateLimit_FortyTokensOfOneServicePrincipalAreOnePrincipal(t *testing.T) {
	counter, reader := newRejectionCounter(t)
	deps := Deps{
		RateLimitTokens:             ratelimit.NewTokenBucket(),
		RateLimitConcurrency:        ratelimit.NewConcurrencyLimiter(),
		RateLimitPrincipals:         NewPrincipalLimits(),
		RateLimitDefaultConcurrency: 8, // R = 2, L - R = 6
		RateLimitRejections:         counter,
	}
	principals := map[string]auth.Principal{"dev": {TenantID: "t1", UserID: "dev"}}
	holds := map[string]chan struct{}{}
	for i := range 40 {
		token := "ci-" + strconv.Itoa(i)
		principals[token] = auth.Principal{TenantID: "t1", ServicePrincipalID: "ci", TokenID: "job-" + strconv.Itoa(i)}
		if i < 8 {
			holds[token] = make(chan struct{})
		}
	}
	engine := newPrincipalTestRouter(deps, principals, holds)
	get := func(token string) int {
		req := httptest.NewRequest(http.MethodGet, "/test", nil)
		req.Header.Set("Authorization", token)
		rec := httptest.NewRecorder()
		engine.ServeHTTP(rec, req)
		return rec.Code
	}

	var wg sync.WaitGroup
	defer func() {
		for i := 2; i < 6; i++ {
			close(holds["ci-"+strconv.Itoa(i)])
		}
		wg.Wait()
	}()
	// Eight jobs, each with its own token, hold every slot: nobody light
	// wants one.
	for i := range 8 {
		wg.Go(func() { get("ci-" + strconv.Itoa(i)) })
	}
	waitInUse(t, deps.RateLimitConcurrency, 8)
	if code := get("dev"); code != http.StatusTooManyRequests {
		t.Fatalf("the developer at a full tenant: %d, want 429", code)
	}
	close(holds["ci-6"])
	close(holds["ci-7"])
	waitInUse(t, deps.RateLimitConcurrency, 6)
	// None of the other 32 tokens is light: each is the service principal,
	// holding 6, at L - R while the developer wants a slot.
	for i := 8; i < 40; i++ {
		if code := get("ci-" + strconv.Itoa(i)); code != http.StatusTooManyRequests {
			t.Fatalf("token %d: %d, want 429", i, code)
		}
	}
	if code := get("dev"); code != http.StatusOK {
		t.Fatalf("the developer's request with CI at its limit: %d, want 200", code)
	}
	state, _ := deps.RateLimitPrincipals.tenant("t1")
	state.mu.Lock()
	n, ci := len(state.principals), state.principals[auth.ServicePrincipalActorPrefix+"ci"]
	state.mu.Unlock()
	if n != 2 || ci == nil || ci.held != 6 {
		t.Fatalf("principals = %d, service principal = %+v; want 2 principals, the service principal holding 6", n, ci)
	}
	close(holds["ci-0"])
	close(holds["ci-1"])
	if got := countReasons(rejectionReasons(t, reader)); len(got) != 2 || got[rejectConcurrency] != 1 || got[rejectPrincipalConcurrency] != 32 {
		t.Fatalf("rejections = %v, want one %s and 32 %s", got, rejectConcurrency, rejectPrincipalConcurrency)
	}
}

func waitInUse(t *testing.T, c ratelimit.Concurrency, n int) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for c.InUse("t1") != n {
		if time.Now().After(deadline) {
			t.Fatalf("in use = %d, want %d", c.InUse("t1"), n)
		}
		time.Sleep(time.Millisecond)
	}
}

// A principal that names nobody is its client's address, as a trusted proxy
// reports it and as the connection gives it otherwise, and the request's
// context carries that on.
func TestTenantRateLimit_AnonymousClientsAreKeyedByClientAddress(t *testing.T) {
	deps := Deps{
		RateLimitTokens:             ratelimit.NewTokenBucket(),
		RateLimitConcurrency:        ratelimit.NewConcurrencyLimiter(),
		RateLimitPrincipals:         NewPrincipalLimits(),
		RateLimitDefaultConcurrency: 8,
		TrustedProxies:              []string{"10.0.0.1"},
	}
	engine := newPrincipalTestRouter(deps, map[string]auth.Principal{"": {TenantID: "t1"}}, nil)
	defer func() {
		if n := deps.RateLimitConcurrency.InUse("t1"); n != 0 {
			t.Errorf("in use after the requests = %d, want 0", n)
		}
	}()
	cases := []struct {
		remote, forwarded, want string
	}{
		{"192.0.2.5:1234", "", "client:192.0.2.5"},
		{"10.0.0.1:1234", "198.51.100.9", "client:198.51.100.9"},
		// An untrusted peer's X-Forwarded-For is not believed.
		{"192.0.2.6:1234", "198.51.100.9", "client:192.0.2.6"},
	}
	for _, tc := range cases {
		req := httptest.NewRequest(http.MethodGet, "/test", nil)
		req.RemoteAddr = tc.remote
		if tc.forwarded != "" {
			req.Header.Set("X-Forwarded-For", tc.forwarded)
		}
		rec := httptest.NewRecorder()
		engine.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK || rec.Body.String() != tc.want {
			t.Fatalf("from %s (forwarded %q): %d %q, want 200 %q", tc.remote, tc.forwarded, rec.Code, rec.Body.String(), tc.want)
		}
	}
	state, _ := deps.RateLimitPrincipals.tenant("t1")
	state.mu.Lock()
	defer state.mu.Unlock()
	for _, key := range []string{"client:192.0.2.5", "client:198.51.100.9", "client:192.0.2.6"} {
		if _, ok := state.principals[key]; !ok {
			t.Errorf("no principal %s; have %v", key, state.principals)
		}
	}
}
