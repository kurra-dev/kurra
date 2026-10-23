package cargohosted_test

import (
	"net/http"
	"testing"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/cargohosted"
	"github.com/kurra-dev/kurra/internal/cargopackage"
	"github.com/kurra-dev/kurra/internal/catalog"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/registries"
)

var _ api.HostedFileChecker = (*cargohosted.Handler)(nil)

// The console download presigns a hosted file only when the registry serves
// it: a removed version keeps its catalog row and bytes but is not served; a
// yanked one still is.
func TestHostedFileServed_RemovedAndKept(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		records := map[string]catalog.Record{}
		for _, v := range []string{"1.0.0", "1.1.0", "1.2.0"} {
			mustPublish(t, router, publishSpec{meta: meta("left-pad", v), crate: []byte("crate " + v)})
			row, err := e.handler.Store.GetVersion(t.Context(), e.tenant, e.hosted, "left-pad", v)
			if err != nil {
				t.Fatalf("GetVersion(%s): %v", v, err)
			}
			records[v] = catalog.Record{
				Ecosystem:  "cargo-published",
				Name:       "left-pad",
				Version:    v,
				Path:       "left-pad-" + v + ".crate",
				StorageKey: cargopackage.BlobKey(e.hosted, row.ContentDigest),
			}
		}
		requireStatus(t, doCargoRequest(router, http.MethodDelete, hostedURL+"/api/v1/crates/left-pad/1.1.0/yank", tokenAdmin, nil), http.StatusOK)
		e.mustAdmin(t, http.StatusOK, http.MethodDelete, e.crateURL("left-pad", "1.2.0"), tokenAdmin)

		reg := registries.Registry{ID: e.hosted, TenantID: e.tenant, Ecosystem: ecosystem.Cargo, Kind: registries.KindHosted}
		for version, want := range map[string]bool{"1.0.0": true, "1.1.0": true, "1.2.0": false} {
			got, err := e.handler.HostedFileServed(t.Context(), reg, records[version])
			if err != nil || got != want {
				t.Fatalf("HostedFileServed(%s) = %v, %v; want %v", version, got, err, want)
			}
		}

		// A record naming one version with another's key, or an unknown
		// version, is not served.
		forged := records["1.0.0"]
		forged.StorageKey = records["1.1.0"].StorageKey
		if got, err := e.handler.HostedFileServed(t.Context(), reg, forged); err != nil || got {
			t.Fatalf("mismatched key: HostedFileServed = %v, %v; want false", got, err)
		}
		forged = records["1.0.0"]
		forged.Version, forged.Path = "9.9.9", "left-pad-9.9.9.crate"
		if got, err := e.handler.HostedFileServed(t.Context(), reg, forged); err != nil || got {
			t.Fatalf("unknown version: HostedFileServed = %v, %v; want false", got, err)
		}
	})
}
