package cache

import (
	"context"
	"sync"
	"testing"

	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/storage/memstore"
)

// priorDigestCatalog is a catalog that remembers what it held for a key before.
type priorDigestCatalog struct {
	prior string
	found bool
}

func (c priorDigestCatalog) RecordCache(context.Context, string, string, registry.Artifact, int64, string, string, string) error {
	return nil
}

func (c priorDigestCatalog) RecordAccess(context.Context, string) error { return nil }

func (c priorDigestCatalog) StoredDigest(context.Context, string) (string, bool, error) {
	return c.prior, c.found, nil
}

func fetchWithCatalog(t *testing.T, cat priorDigestCatalog, adapter registry.Adapter, mutate func(*Gateway)) []DigestChange {
	t.Helper()
	gw := robustnessGateway(t, memstore.New(), adapter)
	gw.Catalog = cat
	var mu sync.Mutex
	var seen []DigestChange
	gw.OnDigestChange = func(_ context.Context, c DigestChange) {
		mu.Lock()
		seen = append(seen, c)
		mu.Unlock()
	}
	if mutate != nil {
		mutate(gw)
	}
	if err := fetchFor(gw, robustnessArtifact, adapter, FetchModeCacheFirst); err != nil {
		t.Fatalf("fetch: %v", err)
	}
	mu.Lock()
	defer mu.Unlock()
	return seen
}

// An upstream that serves different bytes for a coordinate it served before is
// reported. The fetch still succeeds: some ecosystems publish mutable files
// (Maven snapshots), so this is evidence for an operator, not a refusal.
func TestDigestChange_IsReportedWhenAnUpstreamServesDifferentBytes(t *testing.T) {
	adapter := &fakeAdapter{name: "npm", body: "new bytes"}
	seen := fetchWithCatalog(t, priorDigestCatalog{prior: sha256Hex("old bytes"), found: true}, adapter, nil)
	if len(seen) != 1 {
		t.Fatalf("reported %d changes, want 1", len(seen))
	}
	got := seen[0]
	if got.Previous != sha256Hex("old bytes") || got.Current != sha256Hex("new bytes") || got.Name != robustnessArtifact.Name || got.TenantID != "t1" {
		t.Fatalf("change = %+v", got)
	}
}

func TestDigestChange_NotReportedForTheSameBytesOrAFirstSighting(t *testing.T) {
	adapter := &fakeAdapter{name: "npm", body: "same"}
	if seen := fetchWithCatalog(t, priorDigestCatalog{prior: sha256Hex("same"), found: true}, adapter, nil); len(seen) != 0 {
		t.Fatalf("same bytes reported: %+v", seen)
	}
	adapter = &fakeAdapter{name: "npm", body: "first"}
	if seen := fetchWithCatalog(t, priorDigestCatalog{}, adapter, nil); len(seen) != 0 {
		t.Fatalf("first sighting reported: %+v", seen)
	}
}
