package api

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/blockindex"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/policy"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/storage/memstore"
	"github.com/kurra-dev/kurra/internal/storage/storagetest"
	"github.com/kurra-dev/kurra/internal/usage/usagetest"
)

// fakeReputationChecker returns a fixed verdict/error regardless of the
// artifact asked about — these tests exist to prove checkReputationGate's
// HTTP-level behavior (header vs. 403, and that a blocked request never
// reaches the adapter), not to exercise any real detection heuristics
// (those live in internal/typosquat, with their own network-free
// tests). None of this ever calls a real registry.
type fakeReputationChecker struct {
	verdict policy.Verdict
	err     error
}

func (f fakeReputationChecker) Check(ctx context.Context, principal auth.Principal, art registry.Artifact) (policy.Verdict, error) {
	return f.verdict, f.err
}

// poisonAdapter fails the test outright if Fetch is ever called — the
// strongest way to assert "this request never reached upstream," which
// matters far more here than an ordinary call-counter would: a
// Malicious-classified name that this gate fails to stop would otherwise
// go on to make a real, uninspected outbound HTTP request in production.
type poisonAdapter struct {
	t    *testing.T
	name string
}

func (p poisonAdapter) Name() string { return p.name }

func (p poisonAdapter) Fetch(ctx context.Context, art registry.Artifact) (io.ReadCloser, error) {
	p.t.Fatalf("poisonAdapter.Fetch called for %s/%s — a blocked request must never reach the adapter", art.Ecosystem, art.Name)
	return nil, nil
}

// fakeAdapter is an in-memory-only registry.Adapter — no real network
// call, ever. Tracks how many times Fetch was called, for the "Suspicious
// still fetches" / "nil Reputation behaves as before" assertions above.
type fakeAdapter struct {
	name  string
	body  string
	calls int
}

func (f *fakeAdapter) Name() string { return f.name }

func (f *fakeAdapter) Fetch(ctx context.Context, art registry.Artifact) (io.ReadCloser, error) {
	f.calls++
	return io.NopCloser(strings.NewReader(f.body)), nil
}

func newReputationTestContext(t *testing.T) (*gin.Context, *httptest.ResponseRecorder) {
	t.Helper()
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/pypi/files/totally-fake-test-package-xyz123/x-1.0.0.tar.gz", nil)
	c := newTestContext(rec, req)
	withTestPrincipal(c)
	return c, rec
}

func fakeArtifact() registry.Artifact {
	// A deliberately non-existent name — see the typosquatting design and the
	// package doc comment above for why these tests never use a real
	// package name at all, blocked-path safety notwithstanding.
	return registry.Artifact{Ecosystem: "pypi", Name: "totally-fake-test-package-xyz123", Path: "x-1.0.0.tar.gz"}
}

// TestCheckReputationGate_Block_Returns403AndNeverCallsAdapter is the
// core safety property at the HTTP layer: a Malicious verdict must
// short-circuit before Gateway.FetchWithAdapter — and therefore the
// adapter — is ever reached.
func TestCheckReputationGate_Block_Returns403AndNeverCallsAdapter(t *testing.T) {
	adapter := poisonAdapter{t: t, name: "pypi"}
	gw := cache.New(storagetest.Shared{Store: memstore.New()})
	gw.Reputation = fakeReputationChecker{verdict: policy.Verdict{Decision: policy.Block, Reasons: []string{"synthetic test verdict"}}}
	deps := Deps{Gateway: gw, Usage: &usagetest.Store{}}

	c, rec := newReputationTestContext(t)
	serveArtifact(c, deps, fakeArtifact(), adapter)

	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusForbidden)
	}
	if body := rec.Body.String(); body == "" {
		t.Error("expected a non-empty security-violation message body")
	}
}

type recordedRefusals struct{ events []blockindex.Event }

func (r *recordedRefusals) Record(_ context.Context, e blockindex.Event) {
	r.events = append(r.events, e)
}

// TestCheckReputationGate_RecordsTheRefusal checks that a refusal written by
// the pre-check, for a Block verdict or an engine error, is indexed under the
// reputation gate like one the gateway makes itself.
func TestCheckReputationGate_RecordsTheRefusal(t *testing.T) {
	for name, checker := range map[string]fakeReputationChecker{
		"block": {verdict: policy.Verdict{Decision: policy.Block, Reasons: []string{"synthetic test verdict"}}},
		"error": {err: context.DeadlineExceeded},
	} {
		t.Run(name, func(t *testing.T) {
			gw := cache.New(storagetest.Shared{Store: memstore.New()})
			gw.Reputation = checker
			refusals := &recordedRefusals{}
			gw.Refusals = refusals
			deps := Deps{Gateway: gw, Usage: &usagetest.Store{}}

			c, rec := newReputationTestContext(t)
			serveArtifact(c, deps, fakeArtifact(), poisonAdapter{t: t, name: "pypi"})

			if rec.Code != http.StatusForbidden {
				t.Fatalf("status = %d, want %d", rec.Code, http.StatusForbidden)
			}
			if len(refusals.events) != 1 {
				t.Fatalf("recorded %d refusals, want 1: %+v", len(refusals.events), refusals.events)
			}
			if e := refusals.events[0]; e.Gate != policy.GateReputation || e.Name != fakeArtifact().Name {
				t.Errorf("recorded %+v, want gate %q for %q", e, policy.GateReputation, fakeArtifact().Name)
			}
		})
	}
}

// TestCheckReputationGate_EngineError_FailsSecureWith403 checks that a
// Check error (the detection engine itself failing) gets the same 403
// treatment as an explicit Block verdict — fail-secure, not fail-open.
func TestCheckReputationGate_EngineError_FailsSecureWith403(t *testing.T) {
	adapter := poisonAdapter{t: t, name: "pypi"}
	gw := cache.New(storagetest.Shared{Store: memstore.New()})
	gw.Reputation = fakeReputationChecker{err: context.DeadlineExceeded}
	deps := Deps{Gateway: gw, Usage: &usagetest.Store{}}

	c, rec := newReputationTestContext(t)
	serveArtifact(c, deps, fakeArtifact(), adapter)

	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusForbidden)
	}
}

// TestCheckReputationGate_Suspicious_SetsHeaderAndStillServes checks the
// "allow through, but warn" behavior: the response carries
// X-Kurra-Security-Warning, and — unlike the Block tests above — the
// (ordinary, non-poison, in-memory-only) adapter is called normally.
func TestCheckReputationGate_Suspicious_SetsHeaderAndStillServes(t *testing.T) {
	adapter := &fakeAdapter{name: "pypi", body: "suspicious-but-served"}
	gw := cache.New(storagetest.Shared{Store: memstore.New()})
	gw.Reputation = fakeReputationChecker{verdict: policy.Verdict{Decision: policy.Warn, Reasons: []string{"synthetic test verdict"}}}
	deps := Deps{Gateway: gw, Usage: &usagetest.Store{}}

	c, rec := newReputationTestContext(t)
	serveArtifact(c, deps, fakeArtifact(), adapter)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
	}
	if got := rec.Header().Get(reputationWarningHeader); got == "" {
		t.Error("expected X-Kurra-Security-Warning to be set")
	}
	if adapter.calls != 1 {
		t.Fatalf("expected exactly 1 adapter call, got %d", adapter.calls)
	}
	if rec.Body.String() != "suspicious-but-served" {
		t.Fatalf("unexpected body: %q", rec.Body.String())
	}
}

// TestCheckReputationGate_Allow_NoHeaderNoBlock checks the common case:
// nothing flagged, no header, request proceeds exactly as if
// Gateway.Reputation were nil.
func TestCheckReputationGate_Allow_NoHeaderNoBlock(t *testing.T) {
	adapter := &fakeAdapter{name: "pypi", body: "clean-bytes"}
	gw := cache.New(storagetest.Shared{Store: memstore.New()})
	gw.Reputation = fakeReputationChecker{verdict: policy.Verdict{Decision: policy.Allow}}
	deps := Deps{Gateway: gw, Usage: &usagetest.Store{}}

	c, rec := newReputationTestContext(t)
	serveArtifact(c, deps, fakeArtifact(), adapter)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
	}
	if got := rec.Header().Get(reputationWarningHeader); got != "" {
		t.Errorf("expected no warning header, got %q", got)
	}
}

// TestCheckReputationGate_NilReputation_NeverBlocks checks the OSS
// default: Gateway.Reputation is nil (no enterprise/typosquat compiled
// in), and the request behaves exactly as it did before this feature
// existed.
func TestCheckReputationGate_NilReputation_NeverBlocks(t *testing.T) {
	adapter := &fakeAdapter{name: "pypi", body: "clean-bytes"}
	deps := Deps{Gateway: cache.New(storagetest.Shared{Store: memstore.New()}), Usage: &usagetest.Store{}}

	c, rec := newReputationTestContext(t)
	serveArtifact(c, deps, fakeArtifact(), adapter)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
	}
	if adapter.calls != 1 {
		t.Fatalf("expected exactly 1 adapter call, got %d", adapter.calls)
	}
}
