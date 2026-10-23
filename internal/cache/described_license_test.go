package cache

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/policy"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/storage/memstore"
	"github.com/kurra-dev/kurra/internal/storage/storagetest"
)

// licenseAwareBlocklist refuses a package only once it knows the license the
// package's own file states, as the license check does for an apk or an RPM,
// whose license is written nowhere else.
type licenseAwareBlocklist struct {
	deny  string
	calls atomic.Int32
	seen  []string
}

func (l *licenseAwareBlocklist) Check(_ context.Context, _ auth.Principal, art registry.Artifact) (policy.Verdict, error) {
	l.calls.Add(1)
	l.seen = append(l.seen, art.CatalogLicense)
	if art.CatalogLicense != "" && art.CatalogLicense == l.deny {
		return policy.Verdict{Decision: policy.Block, Gates: []string{policy.GateLicense}, Reasons: []string{"license " + art.CatalogLicense + " is denied"}}, nil
	}
	return policy.Verdict{Decision: policy.Allow}, nil
}

func newLicenseGateway(t *testing.T, facts registry.PackageFacts, deny string) (*Gateway, *describingAdapter, *licenseAwareBlocklist, *fakeCatalogRecorder, *memstore.Store) {
	t.Helper()
	store := memstore.New()
	adapter := &describingAdapter{fakeAdapter: fakeAdapter{name: "rpm", body: "rpm-bytes"}, facts: facts}
	reg := registry.NewManager()
	reg.Register(adapter)
	gw := New(reg, storagetest.Shared{Store: store}, WithUpstreamRateLimit(0, 0))
	list := &licenseAwareBlocklist{deny: deny}
	gw.Blocklist = NewCachedBlocklistChecker(list)
	recorder := &fakeCatalogRecorder{}
	gw.Catalog = recorder
	return gw, adapter, list, recorder, store
}

// A package whose file states only a license (no source package, no fuller
// version) is still checked again once it is read, so the license check can
// refuse it before it is served or kept.
func TestGatewayFetch_RefusesOnTheLicenseTheFileStates(t *testing.T) {
	gw, adapter, list, recorder, store := newLicenseGateway(t, registry.PackageFacts{License: "GPL-3.0-only"}, "GPL-3.0-only")
	principal := auth.Principal{TenantID: "t1"}

	_, _, err := gw.FetchWithAdapter(context.Background(), principal, describedArt, adapter)
	var blocked *ErrArtifactBlocked
	if !errors.As(err, &blocked) {
		t.Fatalf("Fetch error = %v, want ErrArtifactBlocked", err)
	}
	if list.calls.Load() != 2 {
		t.Errorf("blocklist consulted %d times, want the pre-fetch check and the one on the file's license (the first, cached as an allow, must not answer the second)", list.calls.Load())
	}
	if exists, _ := store.Exists(context.Background(), storageKey(principal, describedArt)); exists {
		t.Error("the refused package was left in storage")
	}
	if recorder.calls != 0 {
		t.Errorf("the refused package was catalogued %d times", recorder.calls)
	}
}

func TestGatewayFetch_ServesAPackageWhoseLicenseIsNotDenied(t *testing.T) {
	gw, adapter, list, recorder, _ := newLicenseGateway(t, registry.PackageFacts{License: "MIT"}, "GPL-3.0-only")
	rc, _, err := gw.FetchWithAdapter(context.Background(), auth.Principal{TenantID: "t1"}, describedArt, adapter)
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	_ = rc.Close()
	if recorder.calls != 1 {
		t.Errorf("catalogued %d times, want once", recorder.calls)
	}
	if got := list.seen; len(got) != 2 || got[0] != "" || got[1] != "MIT" {
		t.Errorf("licenses the blocklist was shown = %q, want none before the fetch and MIT after it", got)
	}
}

// A file that states no license has nothing more to ask the blocklist.
func TestGatewayFetch_AFileThatStatesNothingIsNotCheckedAgain(t *testing.T) {
	gw, adapter, list, _, _ := newLicenseGateway(t, registry.PackageFacts{}, "GPL-3.0-only")
	rc, _, err := gw.FetchWithAdapter(context.Background(), auth.Principal{TenantID: "t1"}, describedArt, adapter)
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	_ = rc.Close()
	if list.calls.Load() != 1 {
		t.Errorf("blocklist consulted %d times, want only the check made before the fetch", list.calls.Load())
	}
}

func TestBlocklistCacheKey_DistinguishesTheLicenseAFileStates(t *testing.T) {
	art := registry.Artifact{Ecosystem: "apk", Name: "curl", Version: "8.5.0-r0"}
	withLicense := art
	withLicense.CatalogLicense = "MIT"
	other := art
	other.CatalogLicense = "GPL-3.0-only"
	keys := map[string]bool{blocklistCacheKey("t1", art): true, blocklistCacheKey("t1", withLicense): true, blocklistCacheKey("t1", other): true}
	if len(keys) != 3 {
		t.Errorf("keys %v: a check made from the request, and ones made from each license the file states, must not share an answer", keys)
	}
}
