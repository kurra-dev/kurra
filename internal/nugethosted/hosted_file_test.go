package nugethosted_test

import (
	"testing"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/catalog"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/nugethosted"
	"github.com/kurra-dev/kurra/internal/nugetpackage"
	"github.com/kurra-dev/kurra/internal/registries"
)

var _ api.HostedFileChecker = (*nugethosted.Handler)(nil)

// The console download presigns a hosted file only when the registry serves
// it: a removed version keeps its catalog row and bytes but is not served; an
// unlisted one still is.
func TestHostedFileServed_RemovedAndKept(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		records := map[string]catalog.Record{}
		for _, v := range []string{"1.0.0", "1.1.0", "1.2.0"} {
			mustPush(t, router, buildNupkg(t, pkgOpts{id: widgets, version: v, description: v}))
			_, row, err := e.packages.GetVersion(t.Context(), e.tenant, e.hosted, widgets, v)
			if err != nil {
				t.Fatalf("GetVersion(%s): %v", v, err)
			}
			records[v] = catalog.Record{
				Ecosystem:  "nuget-published",
				Name:       "acme.widgets",
				Version:    v,
				Path:       "acme.widgets." + v + ".nupkg",
				StorageKey: nugetpackage.BlobKey(e.hosted, row.ContentDigest),
			}
		}
		unlist(t, router, widgets, "1.1.0")
		e.mustAdmin(t, 200, "remove", tokenAdmin, adminBody{"package": "acme.widgets", "version": "1.2.0"})

		reg := registries.Registry{ID: e.hosted, TenantID: e.tenant, Ecosystem: ecosystem.NuGet, Kind: registries.KindHosted}
		for version, want := range map[string]bool{"1.0.0": true, "1.1.0": true, "1.2.0": false} {
			got, err := e.handler.HostedFileServed(t.Context(), reg, records[version])
			if err != nil || got != want {
				t.Fatalf("HostedFileServed(%s) = %v, %v; want %v", version, got, err, want)
			}
		}

		// A record naming one version with another's key, or an unknown
		// path, is not served.
		forged := records["1.0.0"]
		forged.StorageKey = records["1.1.0"].StorageKey
		if got, err := e.handler.HostedFileServed(t.Context(), reg, forged); err != nil || got {
			t.Fatalf("mismatched key: HostedFileServed = %v, %v; want false", got, err)
		}
		forged = records["1.0.0"]
		forged.Path = "acme.widgets.1.0.0.nuspec"
		if got, err := e.handler.HostedFileServed(t.Context(), reg, forged); err != nil || got {
			t.Fatalf("nuspec path: HostedFileServed = %v, %v; want false", got, err)
		}
	})
}
