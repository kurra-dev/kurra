package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/ratelimit"
)

// countingLimiter counts the calls a request makes of its tenant's bucket.
type countingLimiter struct {
	*ratelimit.TokenBucket
	allows, refunds atomic.Int64
}

func (c *countingLimiter) Allow(key string, rate, burst float64) (bool, time.Duration, int) {
	c.allows.Add(1)
	return c.TokenBucket.Allow(key, rate, burst)
}

func (c *countingLimiter) Refund(key string, rate, burst float64) {
	c.refunds.Add(1)
	c.TokenBucket.Refund(key, rate, burst)
}

func (c *countingLimiter) Wait(ctx context.Context, key string, rate, burst float64) error {
	return c.TokenBucket.Wait(ctx, key, rate, burst)
}

// rateHolder asks for tokens of one tenant whose bucket refills too slowly to
// matter during a test.
type rateHolder struct {
	t      *testing.T
	l      *PrincipalLimits
	tokens *countingLimiter
	burst  int
}

const slowRPS = 0.01

func newRateHolder(t *testing.T, l *PrincipalLimits, burst int) *rateHolder {
	return &rateHolder{t: t, l: l, tokens: &countingLimiter{TokenBucket: ratelimit.NewTokenBucket()}, burst: burst}
}

// ask returns the refusal of principal's request, nil when it was admitted.
func (h *rateHolder) ask(principal string) *inboundRefusal {
	s, refused := h.l.admit("t1", principal, h.tokens, ratelimit.NewConcurrencyLimiter(), slowRPS, h.burst, 0)
	if refused == nil {
		s.done()
	}
	return refused
}

func (h *rateHolder) askN(principal string, n int) {
	h.t.Helper()
	for i := range n {
		if refused := h.ask(principal); refused != nil {
			h.t.Fatalf("%s's request %d of %d refused: %s", principal, i+1, n, refused.reason)
		}
	}
}

func reasonOf(r *inboundRefusal) string {
	if r == nil {
		return ""
	}
	return r.reason
}

// Once a quiet principal is refused a token, a principal that took a quarter
// of the burst or more in the last 10 s is refused a token that would leave
// fewer than a quarter, and its token is refunded, while a quiet principal
// still passes. After 10 s with no quiet principal refused, the recent one
// takes the bucket down again.
func TestPrincipalLimits_TheRateReserveHoldsARecentPrincipalBack(t *testing.T) {
	l, clock := newTestPrincipalLimits()
	h := newRateHolder(t, l, 8) // a quarter is 2
	// With nobody quiet refused, CI takes the whole burst.
	h.askN("ci", 8)
	if reason := reasonOf(h.ask("dev")); reason != rejectRPS {
		t.Fatalf("the developer at an empty bucket: %q, want %q", reason, rejectRPS)
	}
	// Three tokens come back, as a refill would bring them.
	for range 3 {
		h.tokens.Refund("t1", slowRPS, 8)
	}
	h.askN("ci", 1) // leaves 2: the quarter
	allows, refunds := h.tokens.allows.Load(), h.tokens.refunds.Load()
	refused := h.ask("ci") // would leave 1
	if reasonOf(refused) != rejectPrincipalRPS {
		t.Fatalf("CI below the quarter after the developer was refused: %q, want %q", reasonOf(refused), rejectPrincipalRPS)
	}
	if got := h.tokens.allows.Load() - allows; got != 1 {
		t.Fatalf("Allow calls for the refusal = %d, want 1", got)
	}
	if got := h.tokens.refunds.Load() - refunds; got != 1 {
		t.Fatalf("Refund calls for the refusal = %d, want 1", got)
	}
	// Retry-After: max(1 s, ceil((quarter - remaining) / rps) s).
	if want := 100 * time.Second; refused.retryAfter != want {
		t.Fatalf("Retry-After = %s, want %s", refused.retryAfter, want)
	}
	// The token was refunded: a quiet principal takes both that are left.
	h.askN("dev-b", 2)
	if reason := reasonOf(h.ask("dev-b")); reason != rejectRPS {
		t.Fatalf("after the two left: %q, want %q", reason, rejectRPS)
	}
	for range 2 {
		h.tokens.Refund("t1", slowRPS, 8)
	}
	clock.advance(principalWantWindow - time.Second)
	if reason := reasonOf(h.ask("ci")); reason != rejectPrincipalRPS {
		t.Fatalf("CI inside the window: %q, want %q", reason, rejectPrincipalRPS)
	}
	// Ten seconds after the last quiet refusal, CI takes the bucket down.
	clock.advance(time.Second)
	h.askN("ci", 2)
}

// The count, not a flag: a principal that took fewer than a quarter of the
// burst in the window is still light, even below the quarter.
func TestPrincipalLimits_TheRateReserveCountsTokens(t *testing.T) {
	l, _ := newTestPrincipalLimits()
	h := newRateHolder(t, l, 8)
	h.askN("ci", 7)
	h.askN("dev", 1) // the last token
	if reason := reasonOf(h.ask("dev")); reason != rejectRPS {
		t.Fatalf("dev at an empty bucket: %q", reason)
	}
	h.tokens.Refund("t1", slowRPS, 8)
	h.tokens.Refund("t1", slowRPS, 8)
	// dev took one token in the window, fewer than the quarter of 2.
	h.askN("dev", 1)
	if reason := reasonOf(h.ask("ci")); reason != rejectPrincipalRPS {
		t.Fatalf("CI below the quarter: %q, want %q", reason, rejectPrincipalRPS)
	}
}

// A principal alone is never held out of the rate's reserve by its own
// refusals while it was quiet.
func TestPrincipalLimits_ALonePrincipalLosesNoTokens(t *testing.T) {
	l, clock := newTestPrincipalLimits()
	h := newRateHolder(t, l, 8)
	h.askN("ci", 8)
	clock.advance(principalWantWindow)
	// Quiet now, CI is refused by the empty bucket.
	if reason := reasonOf(h.ask("ci")); reason != rejectRPS {
		t.Fatalf("at an empty bucket: %q", reason)
	}
	for range 6 {
		h.tokens.Refund("t1", slowRPS, 8)
	}
	// Recent again after two, it takes the bucket down to nothing.
	h.askN("ci", 6)
}

// A request rate of 0 or less is off: the bucket reports nothing left, and
// the reserve is not applied.
func TestPrincipalLimits_NoRateSkipsTheReserve(t *testing.T) {
	l, _ := newTestPrincipalLimits()
	tokens := &countingLimiter{TokenBucket: ratelimit.NewTokenBucket()}
	for range 1000 {
		for _, p := range []string{"ci", "dev"} {
			if _, refused := l.admit("t1", p, tokens, ratelimit.NewConcurrencyLimiter(), 0, 8, 0); refused != nil {
				t.Fatalf("%s refused with the rate off: %s", p, refused.reason)
			}
		}
	}
	if n := tokens.refunds.Load(); n != 0 {
		t.Fatalf("refunds = %d, want 0", n)
	}
}

// An admitted request asks its tenant's bucket once, and a principal_rps
// refusal says so in the response, with its Retry-After.
func TestTenantRateLimit_OneBucketCallPerAdmittedRequest(t *testing.T) {
	counter, reader := newRejectionCounter(t)
	tokens := &countingLimiter{TokenBucket: ratelimit.NewTokenBucket()}
	deps := Deps{
		RateLimitTokens:             tokens,
		RateLimitConcurrency:        ratelimit.NewConcurrencyLimiter(),
		RateLimitPrincipals:         NewPrincipalLimits(),
		RateLimitDefaultRPS:         slowRPS,
		RateLimitDefaultBurst:       8,
		RateLimitDefaultConcurrency: 8,
		RateLimitRejections:         counter,
	}
	engine := newPrincipalTestRouter(deps, map[string]auth.Principal{
		"ci": {TenantID: "t1", ServicePrincipalID: "ci"}, "dev": {TenantID: "t1", UserID: "dev"},
	}, nil)
	get := func(token string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, "/test", nil)
		req.Header.Set("Authorization", token)
		rec := httptest.NewRecorder()
		engine.ServeHTTP(rec, req)
		return rec
	}
	for i := range 8 {
		if rec := get("ci"); rec.Code != http.StatusOK {
			t.Fatalf("CI request %d: %d", i, rec.Code)
		}
	}
	if n := tokens.allows.Load(); n != 8 {
		t.Fatalf("Allow calls for 8 admitted requests = %d, want 8", n)
	}
	if rec := get("dev"); rec.Code != http.StatusTooManyRequests {
		t.Fatalf("dev at an empty bucket: %d", rec.Code)
	}
	for range 2 {
		tokens.Refund("t1", slowRPS, 8)
	}
	rec := get("ci")
	if rec.Code != http.StatusTooManyRequests || rec.Header().Get("Retry-After") != "100" {
		t.Fatalf("CI below the quarter: %d, Retry-After %q; want 429 with 100", rec.Code, rec.Header().Get("Retry-After"))
	}
	if n := tokens.refunds.Load(); n != 3 { // the two above, and the refusal's
		t.Fatalf("refunds = %d, want 3", n)
	}
	if rec := get("dev"); rec.Code != http.StatusOK {
		t.Fatalf("dev with the reserve kept: %d", rec.Code)
	}
	if got := countReasons(rejectionReasons(t, reader)); len(got) != 2 || got[rejectRPS] != 1 || got[rejectPrincipalRPS] != 1 {
		t.Fatalf("rejections = %v, want one each of %s and %s", got, rejectRPS, rejectPrincipalRPS)
	}
}

// countReasons counts reasons by name: a metric reader gives them in no
// particular order.
func countReasons(reasons []string) map[string]int {
	n := map[string]int{}
	for _, r := range reasons {
		n[r]++
	}
	return n
}

func TestTokenWindow(t *testing.T) {
	var w tokenWindow
	start := time.Unix(1_700_000_000, 0)
	for i := range 5 {
		w.add(start.Add(time.Duration(i) * time.Second))
	}
	if n := w.count(start.Add(4 * time.Second)); n != 5 {
		t.Fatalf("count = %d, want 5", n)
	}
	if n := w.count(start.Add(11 * time.Second)); n != 3 {
		t.Fatalf("count 11 s on = %d, want 3 (seconds 2 to 4)", n)
	}
	if n := w.count(start.Add(time.Hour)); n != 0 {
		t.Fatalf("count an hour on = %d, want 0", n)
	}
}
