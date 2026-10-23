package composerhosted_test

import (
	"net/http"
	"testing"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/catalog"
	"github.com/kurra-dev/kurra/internal/composerhosted"
	"github.com/kurra-dev/kurra/internal/composerpackage"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/registries"
)

var _ api.HostedFileChecker = (*composerhosted.Handler)(nil)

// The console download presigns a package zip only when the registry serves
// it: a removed version keeps its catalog row and its bytes, but is not
// served.
func TestHostedFileServed(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		digests := map[string]string{}
		for _, v := range []string{"1.0.0", "1.1.0"} {
			e.mustUpload(t, router, v, buildZip(t, zipSpec{name: widgets, payload: v}))
			got, err := e.packages.GetVersion(t.Context(), e.tenant, e.hosted, "acme", "widgets", v)
			if err != nil {
				t.Fatalf("GetVersion(%s): %v", v, err)
			}
			digests[v] = got.ContentDigest
		}
		e.mustAdmin(t, http.StatusOK, "remove", tokenAdmin, adminBody{"package": widgets, "version": "1.1.0"})

		reg := registries.Registry{ID: e.hosted, TenantID: e.tenant, Ecosystem: ecosystem.Composer, Kind: registries.KindHosted}
		record := func(name, version, path, key string) catalog.Record {
			return catalog.Record{Ecosystem: "composer-published", Name: name, Version: version, Path: path, StorageKey: key}
		}
		key := func(registryID, version string) string {
			return composerpackage.BlobKey(registryID, digests[version])
		}
		for _, tc := range []struct {
			label string
			rec   catalog.Record
			want  bool
		}{
			{"kept", record(widgets, "1.0.0", "zip", key(e.hosted, "1.0.0")), true},
			{"removed", record(widgets, "1.1.0", "zip", key(e.hosted, "1.1.0")), false},
			{"never published", record(widgets, "9.9.9", "zip", key(e.hosted, "1.0.0")), false},
			{"other file kind", record(widgets, "1.0.0", "json", key(e.hosted, "1.0.0")), false},
			{"another version's key", record(widgets, "1.0.0", "zip", key(e.hosted, "1.1.0")), false},
			{"another registry's key", record(widgets, "1.0.0", "zip", key(e.second, "1.0.0")), false},
			{"unknown package", record("acme/none", "1.0.0", "zip", key(e.hosted, "1.0.0")), false},
			{"malformed name", record("widgets", "1.0.0", "zip", key(e.hosted, "1.0.0")), false},
			{"no version", record(widgets, "", "zip", key(e.hosted, "1.0.0")), false},
		} {
			got, err := e.handler.HostedFileServed(t.Context(), reg, tc.rec)
			if err != nil || got != tc.want {
				t.Errorf("%s: HostedFileServed = %v, %v; want %v", tc.label, got, err, tc.want)
			}
		}
	})
}
