package gomodhosted_test

import (
	"net/http"
	"testing"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/catalog"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/gomodhosted"
	"github.com/kurra-dev/kurra/internal/gomodpackage"
	"github.com/kurra-dev/kurra/internal/registries"
)

var _ api.HostedFileChecker = (*gomodhosted.Handler)(nil)

// The console download presigns a module zip only when the registry serves
// it: a removed version keeps its catalog row and its bytes, but is not
// served.
func TestHostedFileServed(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		for _, v := range []string{"v1.0.0", "v1.1.0"} {
			e.uploadVersion(t, router, testModule, v)
		}
		name := escapedPath(testModule)
		digests := map[string]string{}
		for _, v := range []string{"v1.0.0", "v1.1.0"} {
			got, err := e.packages.GetVersion(t.Context(), e.tenant, e.hosted, name, v)
			if err != nil {
				t.Fatalf("GetVersion(%s): %v", v, err)
			}
			digests[v] = got.ContentDigest
		}
		e.mustAdmin(t, http.StatusOK, "remove", tokenAdmin, adminBody{"module": testModule, "version": "v1.1.0"})

		reg := registries.Registry{ID: e.hosted, TenantID: e.tenant, Ecosystem: ecosystem.Go, Kind: registries.KindHosted}
		record := func(version, path, key string) catalog.Record {
			return catalog.Record{Ecosystem: "go-published", Name: name, Version: version, Path: path, StorageKey: key}
		}
		for _, tc := range []struct {
			label string
			rec   catalog.Record
			want  bool
		}{
			{"kept", record("v1.0.0", "zip", gomodpackage.BlobKey(e.hosted, digests["v1.0.0"])), true},
			{"removed", record("v1.1.0", "zip", gomodpackage.BlobKey(e.hosted, digests["v1.1.0"])), false},
			{"never published", record("v9.9.9", "zip", gomodpackage.BlobKey(e.hosted, digests["v1.0.0"])), false},
			{"other file kind", record("v1.0.0", "mod", gomodpackage.BlobKey(e.hosted, digests["v1.0.0"])), false},
			{"another version's key", record("v1.0.0", "zip", gomodpackage.BlobKey(e.hosted, digests["v1.1.0"])), false},
			{"another registry's key", record("v1.0.0", "zip", gomodpackage.BlobKey(e.second, digests["v1.0.0"])), false},
			{"unknown module", catalog.Record{Ecosystem: "go-published", Name: "example.com/none", Version: "v1.0.0", Path: "zip", StorageKey: gomodpackage.BlobKey(e.hosted, digests["v1.0.0"])}, false},
			{"no version", record("", "zip", gomodpackage.BlobKey(e.hosted, digests["v1.0.0"])), false},
		} {
			got, err := e.handler.HostedFileServed(t.Context(), reg, tc.rec)
			if err != nil || got != tc.want {
				t.Errorf("%s: HostedFileServed = %v, %v; want %v", tc.label, got, err, tc.want)
			}
		}
	})
}
