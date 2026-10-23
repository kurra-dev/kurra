package pypihosted_test

import (
	"net/http"
	"testing"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/catalog"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/pypihosted"
	"github.com/kurra-dev/kurra/internal/registries"
)

var _ api.HostedFileChecker = (*pypihosted.Handler)(nil)

// pypiRecord is the catalog row an upload records for path (a distribution
// file, or that file plus ".metadata" or ".provenance").
func pypiRecord(name, version, path, key string) catalog.Record {
	return catalog.Record{Ecosystem: "pypi-published", Name: name, Version: version, Path: path, StorageKey: key}
}

// fileKeys reads the storage keys of a file and its sidecars while it is
// still ready.
func fileKeys(t *testing.T, e *env, name, filename string) (blob, meta, prov string) {
	t.Helper()
	f, err := e.handler.Store.GetFile(t.Context(), e.tenant, e.hosted, name, filename)
	if err != nil {
		t.Fatalf("GetFile(%s): %v", filename, err)
	}
	return f.BlobKey(e.hosted), f.MetadataKey(e.hosted), f.ProvenanceKey(e.hosted)
}

// The console download presigns a hosted file only when the registry serves
// it: a removed release or file keeps its catalog row and bytes but is not
// served, and a yanked one still is.
func TestHostedFileServed_RemovedAndKept(t *testing.T) {
	adminCases(t, func(t *testing.T, e *env) {
		router := e.router()
		versions := []string{"1.0.0", "2.0.0", "3.0.0"}
		sdist := func(v string) string { return "my-package-" + v + ".tar.gz" }
		wheel := func(v string) string { return "my_package-" + v + "-py3-none-any.whl" }
		keys := map[string]string{}
		for _, v := range versions {
			uploadSdistAndWheel(t, e, "my-package", v)
			blob, _, _ := fileKeys(t, e, "my-package", sdist(v))
			keys[sdist(v)] = blob
			blob, meta, _ := fileKeys(t, e, "my-package", wheel(v))
			keys[wheel(v)], keys[wheel(v)+".metadata"] = blob, meta
		}

		e.mustAdmin(t, http.StatusNoContent, http.MethodDelete, e.pkgURL("my-package", "1.0.0"), tokenAdmin)
		e.mustAdmin(t, http.StatusNoContent, http.MethodDelete, e.pkgURL("my-package", "files", wheel("2.0.0")), tokenAdmin)
		if rec := adminPost(router, "/api/v1/tenants/"+e.tenant+"/registries/"+e.hosted+"/pypi-packages/my-package/3.0.0/yank", tokenAdmin, ""); rec.Code != http.StatusOK {
			t.Fatalf("yank: status = %d, body = %s", rec.Code, rec.Body.String())
		}

		reg := registries.Registry{ID: e.hosted, TenantID: e.tenant, Ecosystem: ecosystem.PyPI, Kind: registries.KindHosted}
		served := func(version, path, key string) bool {
			t.Helper()
			got, err := e.handler.HostedFileServed(t.Context(), reg, pypiRecord("my-package", version, path, key))
			if err != nil {
				t.Fatalf("HostedFileServed(%s): %v", path, err)
			}
			return got
		}
		cases := []struct {
			name, version, path string
			want                bool
		}{
			{"removed release sdist", "1.0.0", sdist("1.0.0"), false},
			{"removed release wheel", "1.0.0", wheel("1.0.0"), false},
			{"removed release metadata", "1.0.0", wheel("1.0.0") + ".metadata", false},
			{"kept release sdist", "2.0.0", sdist("2.0.0"), true},
			{"removed file wheel", "2.0.0", wheel("2.0.0"), false},
			{"removed file metadata", "2.0.0", wheel("2.0.0") + ".metadata", false},
			{"yanked sdist", "3.0.0", sdist("3.0.0"), true},
			{"yanked wheel", "3.0.0", wheel("3.0.0"), true},
			{"yanked metadata", "3.0.0", wheel("3.0.0") + ".metadata", true},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				if got := served(tc.version, tc.path, keys[tc.path]); got != tc.want {
					t.Fatalf("HostedFileServed = %v; want %v", got, tc.want)
				}
			})
		}

		// A record naming one file with another file's key is not served.
		if served("3.0.0", sdist("3.0.0"), keys[sdist("2.0.0")]) {
			t.Fatal("mismatched key served")
		}
		if served("3.0.0", wheel("3.0.0")+".metadata", keys[wheel("3.0.0")]) {
			t.Fatal("metadata served with the wheel's key")
		}
		if served("9.9.9", sdist("3.0.0"), keys[sdist("3.0.0")]) {
			t.Fatal("wrong version served")
		}
		if served("3.0.0", "other-3.0.0.tar.gz", keys[sdist("3.0.0")]) {
			t.Fatal("unknown file served")
		}
		// An sdist has no metadata or provenance sidecar.
		if served("3.0.0", sdist("3.0.0")+".metadata", keys[sdist("3.0.0")]) {
			t.Fatal("sdist metadata served")
		}
		if served("3.0.0", sdist("3.0.0")+".provenance", keys[sdist("3.0.0")]) {
			t.Fatal("absent provenance served")
		}
	})
}

// A provenance sidecar follows its distribution file.
func TestHostedFileServed_Provenance(t *testing.T) {
	adminCases(t, func(t *testing.T, e *env) {
		e.handler.Provenance = &fakeProvenanceIngester{}
		if rec := uploadPip25(t, e.router()); rec.Code != http.StatusOK {
			t.Fatalf("upload: status = %d, body = %s", rec.Code, rec.Body.String())
		}
		const wheel = "pip-25.2-py3-none-any.whl"
		blob, meta, prov := fileKeys(t, e, "pip", wheel)
		reg := registries.Registry{ID: e.hosted, TenantID: e.tenant, Ecosystem: ecosystem.PyPI, Kind: registries.KindHosted}
		check := func(want bool) {
			t.Helper()
			for path, key := range map[string]string{wheel: blob, wheel + ".metadata": meta, wheel + ".provenance": prov} {
				got, err := e.handler.HostedFileServed(t.Context(), reg, pypiRecord("pip", "25.2", path, key))
				if err != nil || got != want {
					t.Fatalf("HostedFileServed(%s) = %v, %v; want %v", path, got, err, want)
				}
			}
		}
		check(true)
		e.mustAdmin(t, http.StatusNoContent, http.MethodDelete, e.pkgURL("pip", "files", wheel), tokenAdmin)
		check(false)
	})
}
