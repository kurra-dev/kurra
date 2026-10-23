package rubygemshosted_test

import (
	"net/http"
	"testing"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/catalog"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/rubygemshosted"
	"github.com/kurra-dev/kurra/internal/rubygemspackage"
)

var _ api.HostedFileChecker = (*rubygemshosted.Handler)(nil)

// The console download presigns a hosted file only when the registry serves
// it: a yanked or removed version keeps its catalog row and bytes but is not
// served.
func TestHostedFileServed_RemovedAndKept(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		records := map[string]catalog.Record{}
		for _, v := range []string{"1.0.0", "1.1.0", "1.2.0"} {
			mustPushGem(t, router, gemOpts{name: "rake", version: v, payload: "gem " + v})
			nv, err := e.handler.Store.GetByFilename(t.Context(), e.tenant, e.hosted, "rake-"+v+".gem")
			if err != nil {
				t.Fatalf("GetByFilename(%s): %v", v, err)
			}
			records[v] = catalog.Record{
				Ecosystem:  "rubygems-published",
				Name:       "rake",
				Version:    v,
				Path:       "rake-" + v + ".gem",
				StorageKey: rubygemspackage.BlobKey(e.hosted, nv.ContentDigest),
			}
		}
		// gem yank removes a version, as the admin route does.
		requireStatus(t, request(router, http.MethodDelete, hostedURL+"/api/v1/gems/yank", tokenAdmin, nil, yankForm("rake", "1.1.0")), http.StatusOK)
		e.mustAdmin(t, http.StatusOK, http.MethodDelete, e.gemURL("rake", "1.2.0"), tokenAdmin)

		reg := registries.Registry{ID: e.hosted, TenantID: e.tenant, Ecosystem: ecosystem.RubyGems, Kind: registries.KindHosted}
		for version, want := range map[string]bool{"1.0.0": true, "1.1.0": false, "1.2.0": false} {
			got, err := e.handler.HostedFileServed(t.Context(), reg, records[version])
			if err != nil || got != want {
				t.Fatalf("HostedFileServed(%s) = %v, %v; want %v", version, got, err, want)
			}
		}

		// A record naming one version with another's key is not served.
		forged := records["1.0.0"]
		forged.StorageKey = records["1.1.0"].StorageKey
		if got, err := e.handler.HostedFileServed(t.Context(), reg, forged); err != nil || got {
			t.Fatalf("mismatched key: HostedFileServed = %v, %v; want false", got, err)
		}
	})
}
