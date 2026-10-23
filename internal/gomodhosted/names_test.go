package gomodhosted_test

import (
	"context"
	"net/http"
	"sync"
	"testing"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/catalog"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/gomodpackage"
	"github.com/kurra-dev/kurra/internal/hosted"
	"github.com/kurra-dev/kurra/internal/policy"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/registry"
)

// namesBlocklist records the names the gateway asks about and blocks one.
type namesBlocklist struct {
	mu    sync.Mutex
	names []string
	block string
}

func (b *namesBlocklist) Check(_ context.Context, _ auth.Principal, art registry.Artifact) (policy.Verdict, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.names = append(b.names, art.Name)
	if art.Name == b.block {
		return policy.Verdict{Decision: policy.Block, Gates: []string{policy.GateGovernance}}, nil
	}
	return policy.Verdict{Decision: policy.Allow}, nil
}

// A module is named by its own spelling everywhere it is reported or checked:
// the governance read check, the read events, and the catalog lookup that
// decides whether the console may presign a zip. The store stays keyed by the
// escaped path.
func TestMixedCaseModuleIsNamedByItsOwnSpelling(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		const mod = "example.com/Acme/Foo"
		const escaped = "example.com/!acme/!foo"
		bl := &namesBlocklist{block: mod}
		e.gateway.Blocklist = bl
		rec := &recorder{}
		e.handler.Governance = rec
		router := e.router()
		zipBytes := buildModuleZip(t, mod, "v1.0.0-RC1")
		e.mustUpload(t, router, mod, "v1.0.0-RC1", zipBytes)

		// The blocked module's zip is refused through the escaped route.
		requireStatus(t, get(router, moduleURL(hostedSlug, escaped, "v1.0.0-%21r%21c1.zip")), http.StatusUnavailableForLegalReasons)
		if len(bl.names) == 0 || bl.names[len(bl.names)-1] != mod {
			t.Fatalf("blocklist was asked about %q, want %q", bl.names, mod)
		}

		bl.block = ""
		requireStatus(t, get(router, moduleURL(hostedSlug, escaped, "v1.0.0-%21r%21c1.zip")), http.StatusOK)
		requireStatus(t, get(router, moduleURL(hostedSlug, escaped, "v1.0.0-%21r%21c1.mod")), http.StatusOK)
		requireStatus(t, get(router, goPath(hostedSlug, escaped+"/@v/list")), http.StatusOK)
		reads := 0
		for _, ev := range rec.all() {
			if ev.Kind != hosted.EventRead {
				continue
			}
			reads++
			if ev.Name != mod {
				t.Errorf("read event names %q, want %q", ev.Name, mod)
			}
		}
		if reads == 0 {
			t.Fatal("no read was reported")
		}

		got, err := e.packages.GetVersion(t.Context(), e.tenant, e.hosted, escaped, "v1.0.0-RC1")
		if err != nil {
			t.Fatalf("GetVersion: %v", err)
		}
		reg := registries.Registry{ID: e.hosted, TenantID: e.tenant, Ecosystem: ecosystem.Go, Kind: registries.KindHosted}
		for _, name := range []string{mod, escaped} {
			rec := catalog.Record{Ecosystem: "go-published", Name: name, Version: "v1.0.0-RC1", Path: "zip", StorageKey: gomodpackage.BlobKey(e.hosted, got.ContentDigest)}
			if served, err := e.handler.HostedFileServed(t.Context(), reg, rec); err != nil || !served {
				t.Errorf("HostedFileServed(%q) = %v, %v; want true", name, served, err)
			}
		}
	})
}
