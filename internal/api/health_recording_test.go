package api

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/health"
	"github.com/kurra-dev/kurra/internal/policy"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/storage/memstore"
	"github.com/kurra-dev/kurra/internal/storage/storagetest"
	"github.com/kurra-dev/kurra/internal/usage/usagetest"
)

// ociArtifact is an OCI-shaped registry.Artifact (UpstreamID set) — the
// only shape recordHealthSuccess/recordHealthFailure ever record against,
// per registry.Artifact.UpstreamID's doc.
func ociArtifact() registry.Artifact {
	return registry.Artifact{Ecosystem: "docker", Name: "library/alpine", Path: "manifests/latest", UpstreamID: "up1"}
}

func newHealthTestContext(t *testing.T) (*gin.Context, *httptest.ResponseRecorder) {
	t.Helper()
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/v2/library/alpine/manifests/latest", nil)
	c := newTestContext(rec, req)
	withTestPrincipal(c)
	return c, rec
}

func TestServeArtifact_CacheMissThenHit_RecordsHealthSuccessOnlyOnMiss(t *testing.T) {
	reg := registry.NewManager()
	reg.Register(&fakeAdapter{name: "docker", body: "manifest-bytes"})
	gw := cache.New(reg, storagetest.Shared{Store: memstore.New()})
	tracker := health.NewMemTracker(health.DefaultWindow, health.DefaultBucketWidth)
	gw.Health = tracker
	deps := Deps{Gateway: gw, Usage: &usagetest.Store{}}

	c, _ := newHealthTestContext(t)
	serveArtifact(c, deps, ociArtifact())

	summary, err := tracker.Status(context.Background(), healthKey("t1", "up1"))
	if err != nil {
		t.Fatalf("Status: %v", err)
	}
	if summary.Successes != 1 || summary.Failures != 0 {
		t.Fatalf("after a cache miss: summary = %+v, want {Successes:1 Failures:0}", summary)
	}

	// Second request for the same artifact is a cache hit — must NOT add
	// another success sample.
	c2, _ := newHealthTestContext(t)
	serveArtifact(c2, deps, ociArtifact())

	summary, err = tracker.Status(context.Background(), healthKey("t1", "up1"))
	if err != nil {
		t.Fatalf("Status: %v", err)
	}
	if summary.Successes != 1 {
		t.Fatalf("after a cache hit: Successes = %d, want still 1 (a hit never touched upstream)", summary.Successes)
	}
}

func TestServeArtifact_NonOCIArtifact_NeverTouchesHealthTracker(t *testing.T) {
	reg := registry.NewManager()
	reg.Register(&fakeAdapter{name: "pypi", body: "clean-bytes"})
	gw := cache.New(reg, storagetest.Shared{Store: memstore.New()})
	tracker := health.NewMemTracker(health.DefaultWindow, health.DefaultBucketWidth)
	gw.Health = tracker
	deps := Deps{Gateway: gw, Usage: &usagetest.Store{}}

	c, _ := newHealthTestContext(t)
	serveArtifact(c, deps, fakeArtifact()) // pypi, UpstreamID == ""

	summary, err := tracker.Status(context.Background(), healthKey("t1", ""))
	if err != nil {
		t.Fatalf("Status: %v", err)
	}
	if summary.Total() != 0 {
		t.Fatalf("Total = %d, want 0 — a non-OCI artifact (empty UpstreamID) must never be recorded", summary.Total())
	}
}

func TestHandleFetchError_UpstreamStatus_RecordsHealthFailure(t *testing.T) {
	gw := &cache.Gateway{Health: health.NewMemTracker(health.DefaultWindow, health.DefaultBucketWidth)}
	deps := Deps{Gateway: gw}
	c, _ := newHealthTestContext(t)
	art := ociArtifact()

	handleFetchError(c, deps, art, &registry.ErrUpstreamStatus{Artifact: art, StatusCode: http.StatusUnauthorized})

	summary, _ := gw.Health.Status(context.Background(), healthKey("t1", "up1"))
	if summary.Failures != 1 {
		t.Fatalf("Failures = %d, want 1", summary.Failures)
	}
}

func TestHandleFetchError_GenericNetworkError_RecordsHealthFailure(t *testing.T) {
	gw := &cache.Gateway{Health: health.NewMemTracker(health.DefaultWindow, health.DefaultBucketWidth)}
	deps := Deps{Gateway: gw}
	c, _ := newHealthTestContext(t)
	art := ociArtifact()

	handleFetchError(c, deps, art, errors.New("dial tcp: connection refused"))

	summary, _ := gw.Health.Status(context.Background(), healthKey("t1", "up1"))
	if summary.Failures != 1 {
		t.Fatalf("Failures = %d, want 1", summary.Failures)
	}
}

// TestHandleFetchError_PolicyErrors_DoNotRecordHealthFailure is the
// regression test for the scope boundary itself: none of kurra's own
// policy/quota decisions say anything about whether the upstream is
// reachable or the credential kurra holds for it is still good, so none
// of them may count as a health failure.
func TestHandleFetchError_PolicyErrors_DoNotRecordHealthFailure(t *testing.T) {
	art := ociArtifact()
	cases := []struct {
		name string
		err  error
	}{
		{"unknown ecosystem", cache.ErrUnknownEcosystem},
		{"bucket not configured", cache.ErrBucketNotConfigured},
		{"artifact blocked", &cache.ErrArtifactBlocked{Artifact: art, Verdict: policy.Verdict{Decision: policy.Block}}},
		{"reputation blocked", &cache.ErrReputationBlocked{Artifact: art, Verdict: policy.Verdict{Decision: policy.Block}}},
		{"quota exhausted", &cache.ErrUpstreamQuotaExhausted{Artifact: art, Quota: cache.UpstreamQuotaSnapshot{ResetAt: time.Now().Add(time.Minute)}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gw := &cache.Gateway{Health: health.NewMemTracker(health.DefaultWindow, health.DefaultBucketWidth)}
			deps := Deps{Gateway: gw}
			c, _ := newHealthTestContext(t)

			handleFetchError(c, deps, art, tc.err)

			summary, _ := gw.Health.Status(context.Background(), healthKey("t1", "up1"))
			if summary.Total() != 0 {
				t.Fatalf("Total = %d, want 0 — %q must not count as an upstream-health failure", summary.Total(), tc.name)
			}
		})
	}
}
