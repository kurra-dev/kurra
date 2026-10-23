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

// describingAdapter is an adapter whose package file states a source package
// the request path does not.
type describingAdapter struct {
	fakeAdapter
	facts registry.PackageFacts
	// unreadable makes the file refuse to give its facts.
	unreadable bool
}

func (d *describingAdapter) DescribesContent(registry.Artifact) bool { return true }

func (d *describingAdapter) DescribeContent(context.Context, registry.Artifact, registry.ContentFile) (registry.PackageFacts, bool) {
	return d.facts, !d.unreadable
}

// sourceAwareBlocklist refuses a package only once it knows its source
// package, as an advisory check does for an RPM whose file name omits it.
type sourceAwareBlocklist struct {
	refuseSource string
	// refuseUnreadable refuses a package whose file could not be read, as a
	// tenant that fails closed does.
	refuseUnreadable bool
	calls            atomic.Int32
}

func (s *sourceAwareBlocklist) Check(_ context.Context, _ auth.Principal, art registry.Artifact) (policy.Verdict, error) {
	s.calls.Add(1)
	if art.FactsUnreadable && s.refuseUnreadable {
		return policy.Verdict{Decision: policy.Block, Reasons: []string{"package could not be read"}}, nil
	}
	if art.CatalogSource != "" && art.CatalogSource == s.refuseSource {
		return policy.Verdict{Decision: policy.Block, Reasons: []string{"advisory for " + s.refuseSource}}, nil
	}
	return policy.Verdict{Decision: policy.Allow}, nil
}

func newDescribedGateway(t *testing.T, facts registry.PackageFacts, refuse string) (*Gateway, *describingAdapter, *sourceAwareBlocklist, *fakeCatalogRecorder, *memstore.Store) {
	t.Helper()
	store := memstore.New()
	adapter := &describingAdapter{fakeAdapter: fakeAdapter{name: "rpm", body: "rpm-bytes"}, facts: facts}
	reg := registry.NewManager()
	reg.Register(adapter)
	gw := New(reg, storagetest.Shared{Store: store}, WithUpstreamRateLimit(0, 0))
	list := &sourceAwareBlocklist{refuseSource: refuse}
	// Through the real cache: the check made before the fetch is cached as an
	// allow, and must not answer the better-informed one made after it.
	gw.Blocklist = NewCachedBlocklistChecker(list)
	recorder := &fakeCatalogRecorder{}
	gw.Catalog = recorder
	return gw, adapter, list, recorder, store
}

var describedArt = registry.Artifact{Ecosystem: "rpm", Name: "openssl-libs", Version: "3.0.1-43.el9_0", Path: "Packages/o/openssl-libs-3.0.1-43.el9_0.x86_64.rpm"}

// A package the request alone cannot judge is refused on its first pull once
// its file names the source package: not served, not kept, not catalogued.
func TestGatewayFetch_RefusesOnWhatTheFileStatesBeforeServingIt(t *testing.T) {
	gw, adapter, list, recorder, store := newDescribedGateway(t, registry.PackageFacts{Version: "1:3.0.1-43.el9_0", SourceName: "openssl"}, "openssl")
	principal := auth.Principal{TenantID: "t1"}

	_, _, err := gw.FetchWithAdapter(context.Background(), principal, describedArt, adapter)
	var blocked *ErrArtifactBlocked
	if !errors.As(err, &blocked) {
		t.Fatalf("Fetch error = %v, want ErrArtifactBlocked", err)
	}
	if adapter.calls != 1 {
		t.Errorf("upstream fetched %d times, want once (the file is what names its source)", adapter.calls)
	}
	if list.calls.Load() != 2 {
		t.Errorf("blocklist consulted %d times, want the pre-fetch check and the one on the file's facts", list.calls.Load())
	}
	if exists, _ := store.Exists(context.Background(), storageKey(principal, describedArt)); exists {
		t.Error("the refused package was left in storage")
	}
	if recorder.calls != 0 {
		t.Errorf("the refused package was catalogued %d times", recorder.calls)
	}
}

// A package whose file raises nothing is served and catalogued with what the
// file states.
func TestGatewayFetch_ServesAndCataloguesWhenTheFilesFactsAreClean(t *testing.T) {
	gw, adapter, list, recorder, _ := newDescribedGateway(t, registry.PackageFacts{Version: "1:3.0.1-43.el9_0", SourceName: "openssl"}, "something-else")

	rc, _, err := gw.FetchWithAdapter(context.Background(), auth.Principal{TenantID: "t1"}, describedArt, adapter)
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	_ = rc.Close()
	if list.calls.Load() != 2 {
		t.Errorf("blocklist consulted %d times, want 2", list.calls.Load())
	}
	if recorder.calls != 1 || recorder.art.Version != "1:3.0.1-43.el9_0" || recorder.art.CatalogSource != "openssl" {
		t.Errorf("catalogued %d times as %+v, want once with the file's version and source", recorder.calls, recorder.art)
	}
}

// A package whose file cannot be read is not waved through: the check is made
// again, marked so, and a tenant that fails closed has it refused and not kept.
func TestGatewayFetch_AnUnreadableFileIsCheckedAgainAndCanBeRefused(t *testing.T) {
	for _, tc := range []struct {
		name         string
		failClosed   bool
		wantRefusedA bool
	}{
		{"fail closed", true, true},
		{"fail open", false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			gw, adapter, list, recorder, store := newDescribedGateway(t, registry.PackageFacts{}, "")
			adapter.unreadable = true
			list.refuseUnreadable = tc.failClosed
			principal := auth.Principal{TenantID: "t1"}

			rc, _, err := gw.FetchWithAdapter(context.Background(), principal, describedArt, adapter)
			var blocked *ErrArtifactBlocked
			refused := errors.As(err, &blocked)
			if rc != nil {
				_ = rc.Close()
			}
			if refused != tc.wantRefusedA {
				t.Fatalf("Fetch error = %v, refused = %v, want refused = %v", err, refused, tc.wantRefusedA)
			}
			if list.calls.Load() != 2 {
				t.Errorf("blocklist consulted %d times, want the pre-fetch check and the one on the unreadable file", list.calls.Load())
			}
			kept, _ := store.Exists(context.Background(), storageKey(principal, describedArt))
			if kept == tc.wantRefusedA || (recorder.calls == 1) == tc.wantRefusedA {
				t.Errorf("kept = %v, catalogued %d times; a refused package must be neither", kept, recorder.calls)
			}
		})
	}
}

// An adapter with nothing to read from its file is checked once, as before.
func TestGatewayFetch_NoSecondCheckWithoutFacts(t *testing.T) {
	gw, adapter, list, _, _ := newDescribedGateway(t, registry.PackageFacts{}, "openssl")

	rc, _, err := gw.FetchWithAdapter(context.Background(), auth.Principal{TenantID: "t1"}, describedArt, adapter)
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	_ = rc.Close()
	if list.calls.Load() != 1 {
		t.Errorf("blocklist consulted %d times, want once", list.calls.Load())
	}
}
