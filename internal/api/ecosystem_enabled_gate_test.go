package api

import (
	"context"
	"net/http"
	"testing"

	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/storage/memstore"
	"github.com/kurra-dev/kurra/internal/storage/storagetest"
	"github.com/kurra-dev/kurra/internal/usage/usagetest"
)

// TestCheckEcosystemEnabled_Disabled_Returns403AndNeverCallsAdapter is
// the core safety property: a tenant that disabled an ecosystem must
// never reach the adapter for it — checked before checkReputationGate
// even runs, using the same poisonAdapter technique
// reputation_gate_test.go uses for its own analogous property.
func TestCheckEcosystemEnabled_Disabled_Returns403AndNeverCallsAdapter(t *testing.T) {
	reg := registry.NewManager()
	adapter := poisonAdapter{t: t, name: "pypi"}
	gw := cache.New(reg, storagetest.Shared{Store: memstore.New()})
	gw.Settings = fakeSettingsResolver{settings: map[string]any{"disabled_ecosystems": []any{"pypi"}}}
	deps := Deps{Gateway: gw, Usage: &usagetest.Store{}}

	c, rec := newReputationTestContext(t)
	serveArtifact(c, deps, fakeArtifact(), adapter)

	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusForbidden)
	}
	if body := rec.Body.String(); body == "" {
		t.Error("expected a non-empty ecosystem-disabled message body")
	}
}

// TestCheckEcosystemEnabled_NotListed_StillServes confirms disabling one
// ecosystem doesn't collaterally block a different one.
func TestCheckEcosystemEnabled_NotListed_StillServes(t *testing.T) {
	reg := registry.NewManager()
	adapter := &fakeAdapter{name: "pypi", body: "clean-bytes"}
	reg.Register(adapter)
	gw := cache.New(reg, storagetest.Shared{Store: memstore.New()})
	gw.Settings = fakeSettingsResolver{settings: map[string]any{"disabled_ecosystems": []any{"npm"}}}
	deps := Deps{Gateway: gw, Usage: &usagetest.Store{}}

	c, rec := newReputationTestContext(t)
	serveArtifact(c, deps, fakeArtifact(), adapter)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
	}
	if adapter.calls != 1 {
		t.Fatalf("expected exactly 1 adapter call, got %d", adapter.calls)
	}
}

// TestCheckEcosystemEnabled_NilSettings_NeverBlocks checks the OSS
// default posture: Gateway.Settings unset behaves exactly as it did
// before this feature existed.
func TestCheckEcosystemEnabled_NilSettings_NeverBlocks(t *testing.T) {
	reg := registry.NewManager()
	adapter := &fakeAdapter{name: "pypi", body: "clean-bytes"}
	reg.Register(adapter)
	deps := Deps{Gateway: cache.New(reg, storagetest.Shared{Store: memstore.New()}), Usage: &usagetest.Store{}}

	c, rec := newReputationTestContext(t)
	serveArtifact(c, deps, fakeArtifact(), adapter)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
	}
}

// TestCheckEcosystemEnabled_SettingsLookupError_FailsOpen confirms a
// settings-resolution hiccup doesn't itself start blocking every
// request — same fail-open posture ResolveFetchMode's own lookup-error
// path already takes (distinct from checkReputationGate, which
// deliberately fails *closed* on its own engine error — a settings
// outage isn't a security signal the way a reputation-check failure is).
func TestCheckEcosystemEnabled_SettingsLookupError_FailsOpen(t *testing.T) {
	reg := registry.NewManager()
	adapter := &fakeAdapter{name: "pypi", body: "clean-bytes"}
	reg.Register(adapter)
	gw := cache.New(reg, storagetest.Shared{Store: memstore.New()})
	gw.Settings = fakeSettingsResolver{err: context.DeadlineExceeded}
	deps := Deps{Gateway: gw, Usage: &usagetest.Store{}}

	c, rec := newReputationTestContext(t)
	serveArtifact(c, deps, fakeArtifact(), adapter)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
	}
}
