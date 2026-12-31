package governance

// Integration test for the seam between internal/cache.Gateway and the real
// composite blocklist: internal/cache's own BlocklistChecker gating is proven
// against a synthetic checker, and the composite against fakes on its other
// side. This wires the real composite into a real cache.Gateway, the way
// app.Run does, and proves a FetchWithAdapter call comes back blocked. The
// store stays in memory: this is about the Go-level wiring, not Postgres.

import (
	"bytes"
	"context"
	"errors"
	"io"
	"testing"

	"github.com/kurra-dev/kurra/internal/artifactgovernance"
	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/policy"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/storage/memstore"
	"github.com/kurra-dev/kurra/internal/storage/storagetest"
)

// governanceFakeStore is a full in-memory artifactgovernance.Store, keyed by
// (ecosystem, name, version) with version "" as its own whole-name row.
type governanceFakeStore struct {
	overrides map[[3]string]artifactgovernance.Override
}

func newGovernanceFakeStore() *governanceFakeStore {
	return &governanceFakeStore{overrides: make(map[[3]string]artifactgovernance.Override)}
}

func (f *governanceFakeStore) SetOverride(ctx context.Context, tenantID string, o artifactgovernance.Override) (artifactgovernance.Override, error) {
	f.overrides[[3]string{o.Ecosystem, o.Name, o.Version}] = o
	return o, nil
}

func (f *governanceFakeStore) ClearOverride(ctx context.Context, tenantID, ecosystem, name, version string) error {
	delete(f.overrides, [3]string{ecosystem, name, version})
	return nil
}

func (f *governanceFakeStore) ListOverrides(ctx context.Context, tenantID string) ([]artifactgovernance.Override, error) {
	out := make([]artifactgovernance.Override, 0, len(f.overrides))
	for _, o := range f.overrides {
		out = append(out, o)
	}
	return out, nil
}

func (f *governanceFakeStore) ListOverridesPage(ctx context.Context, tenantID string, flt artifactgovernance.ListFilter) (artifactgovernance.Page, error) {
	panic("not used by the gateway tests")
}

func (f *governanceFakeStore) ApplyBatch(ctx context.Context, tenantID string, ops []artifactgovernance.BatchOp) ([]artifactgovernance.Override, error) {
	panic("not used by the gateway tests")
}

func (f *governanceFakeStore) GetOverride(ctx context.Context, tenantID string, art registry.Artifact) (artifactgovernance.Override, bool, error) {
	if o, ok := f.overrides[[3]string{art.Ecosystem, art.Name, art.Version}]; ok {
		return o, true, nil
	}
	if o, ok := f.overrides[[3]string{art.Ecosystem, art.Name, ""}]; ok {
		return o, true, nil
	}
	return artifactgovernance.Override{}, false, nil
}

var _ artifactgovernance.Store = (*governanceFakeStore)(nil)

// gatewayFakeAdapter is a minimal registry.Adapter double.
type gatewayFakeAdapter struct {
	calls int
}

func (f *gatewayFakeAdapter) Name() string { return "npm" }

func (f *gatewayFakeAdapter) Fetch(ctx context.Context, art registry.Artifact) (io.ReadCloser, error) {
	f.calls++
	return io.NopCloser(bytes.NewBufferString("tarball-bytes")), nil
}

var _ registry.Adapter = (*gatewayFakeAdapter)(nil)

// TestGatewayFetch_RealManualOverride_BlocksFetch proves a manually denylisted
// (ecosystem, name, version) stops Gateway.FetchWithAdapter before upstream,
// and that another version of the same package, with no override row, is
// unaffected.
func TestGatewayFetch_RealManualOverride_BlocksFetch(t *testing.T) {
	store := newGovernanceFakeStore()
	_, err := store.SetOverride(context.Background(), "t1", artifactgovernance.Override{
		Ecosystem: "npm", Name: "left-pad", Version: "1.0.0",
		Decision: policy.Block, Reason: "known malicious release",
	})
	if err != nil {
		t.Fatalf("SetOverride: %v", err)
	}

	adapter := &gatewayFakeAdapter{}
	gw := cache.New(storagetest.Shared{Store: memstore.New()}, cache.WithUpstreamRateLimit(0, 0))
	gw.Blocklist = NewBlocklist(store)

	principal := auth.Principal{TenantID: "t1", OrganizationID: "o1"}

	blockedArt := registry.Artifact{Ecosystem: "npm", Name: "left-pad", Path: "left-pad-1.0.0.tgz"}
	_, _, err = gw.FetchWithAdapter(context.Background(), principal, blockedArt, adapter)
	var blocked *cache.ErrArtifactBlocked
	if !errors.As(err, &blocked) {
		t.Fatalf("expected ErrArtifactBlocked for the overridden version, got %v", err)
	}
	if blocked.Verdict.Decision != policy.Block {
		t.Fatalf("Decision = %v, want %v", blocked.Verdict.Decision, policy.Block)
	}
	if blocked.Verdict.Source != policy.SourceManual {
		t.Fatalf("Source = %q, want %q", blocked.Verdict.Source, policy.SourceManual)
	}
	if adapter.calls != 0 {
		t.Fatalf("expected upstream never called for a blocked artifact, got %d calls", adapter.calls)
	}

	allowedArt := registry.Artifact{Ecosystem: "npm", Name: "left-pad", Path: "left-pad-2.0.0.tgz"}
	if _, _, err := gw.FetchWithAdapter(context.Background(), principal, allowedArt, adapter); err != nil {
		t.Fatalf("expected the non-overridden version to fetch cleanly, got %v", err)
	}
	if adapter.calls != 1 {
		t.Fatalf("expected exactly 1 upstream call for the non-overridden version, got %d", adapter.calls)
	}
}
