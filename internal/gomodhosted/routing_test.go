package gomodhosted_test

import (
	"bytes"
	"net/http"
	"strings"
	"testing"

	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/gomodpackage"
	"github.com/kurra-dev/kurra/internal/registries"
)

// Paths without a registry slug are not served: the first path element is
// read as a slug, finds no registry and the request never reaches an
// upstream.
func TestRouting_UnprefixedRoutesAreGone(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		e.mustUpload(t, router, testModule, "v1.0.0", buildModuleZip(t, testModule, "v1.0.0"))
		for _, path := range []string{
			"/go/example.com/acme/foo/@v/list",
			"/go/example.com/acme/foo/@latest",
			"/go/example.com/acme/foo/@v/v1.0.0.info",
			"/go/example.com/mirrored/@v/list",
		} {
			rec := get(router, path)
			if rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), "registry not found") {
				t.Errorf("%s: status = %d, body = %q, want 404 for an unknown registry", path, rec.Code, rec.Body.String())
			}
		}
		if hits := e.upstreamHits.Load(); hits != 0 {
			t.Fatalf("%d requests reached the upstream", hits)
		}
	})
}

// A hosted miss, a missing version and an unknown module are 404s that never
// reach a mirror's upstream, even for a module the upstream has.
func TestRouting_HostedMissNeverReachesUpstream(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		e.mustUpload(t, router, testModule, "v1.0.0", buildModuleZip(t, testModule, "v1.0.0"))
		for _, path := range []string{
			goPath(hostedSlug, "example.com/mirrored/@v/list"),
			goPath(hostedSlug, "example.com/mirrored/@latest"),
			goPath(hostedSlug, "example.com/mirrored/@v/v1.0.0.info"),
			goPath(hostedSlug, "example.com/mirrored/@v/v1.0.0.mod"),
			goPath(hostedSlug, "example.com/mirrored/@v/v1.0.0.zip"),
			goPath(hostedSlug, testModule+"/@v/v9.9.9.info"),
			goPath(hostedSlug, testModule+"/@v/v9.9.9.mod"),
			goPath(hostedSlug, testModule+"/@v/v9.9.9.zip"),
			goPath(hostedSlug, "example.com/acme/foo/sub/@v/list"),
			// A branch query is not a version the registry has.
			goPath(hostedSlug, testModule+"/@v/master.info"),
		} {
			requireStatus(t, get(router, path), http.StatusNotFound)
		}
		if hits := e.upstreamHits.Load(); hits != 0 {
			t.Fatalf("%d requests reached the upstream", hits)
		}
	})
}

func TestRouting_UnknownAndRemovedRegistriesAre404(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		e.mustUpload(t, router, testModule, "v1.0.0", buildModuleZip(t, testModule, "v1.0.0"))

		requireStatus(t, get(router, goPath("nope", testModule+"/@v/list")), http.StatusNotFound)
		// A registry of another ecosystem's slug space is not found either.
		requireStatus(t, get(router, goPath("npmjs", testModule+"/@v/list")), http.StatusNotFound)
		// The registry root is answered by the resolver too.
		requireStatus(t, get(router, "/go/"+hostedSlug), http.StatusNotFound)
		requireStatus(t, get(router, "/go/nope"), http.StatusNotFound)

		e.removeRegistry()
		for _, rest := range []string{testModule + "/@v/list", testModule + "/@latest", testModule + "/@v/v1.0.0.zip"} {
			requireStatus(t, get(router, goPath(hostedSlug, rest)), http.StatusNotFound)
		}
	})
}

// A registry belongs to its tenant: another tenant's token finds nothing,
// whatever the slug.
func TestRouting_OtherTenantFindsNoRegistry(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		e.mustUpload(t, router, testModule, "v1.0.0", buildModuleZip(t, testModule, "v1.0.0"))
		for _, rest := range []string{testModule + "/@v/list", testModule + "/@v/v1.0.0.zip"} {
			rec := getWithToken(router, goPath(hostedSlug, rest), tokenOther)
			requireStatus(t, rec, http.StatusNotFound)
		}
		rec := getWithToken(router, goPath(mirrorSlug, "example.com/mirrored/@v/list"), tokenOther)
		requireStatus(t, rec, http.StatusNotFound)
		if hits := e.upstreamHits.Load(); hits != 0 {
			t.Fatalf("%d requests reached the upstream", hits)
		}
	})
}

// Bearer (GOAUTH) and Basic (netrc, any user name) credentials are accepted;
// anything else is a 401.
func TestRouting_Auth(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		e.mustUpload(t, router, testModule, "v1.0.0", buildModuleZip(t, testModule, "v1.0.0"))
		path := goPath(hostedSlug, testModule+"/@v/list")

		requireStatus(t, get(router, path), http.StatusOK)
		requireStatus(t, getBasic(router, path, "kurra_test"), http.StatusOK)
		requireStatus(t, getBasic(router, path, "wrong"), http.StatusUnauthorized)
		requireStatus(t, getWithToken(router, path, "wrong"), http.StatusUnauthorized)
		requireStatus(t, getWithToken(router, path, ""), http.StatusUnauthorized)
		// A reader token reads.
		requireStatus(t, getWithToken(router, path, tokenReader), http.StatusOK)
	})
}

// Two hosted registries of one tenant hold independent modules.
func TestRouting_RegistriesAreIndependent(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		zipA := buildModuleZipWith(t, testModule, "v1.0.0", "1.21", "package foo // a\n")
		zipB := buildModuleZipWith(t, testModule, "v1.0.0", "1.22", "package foo // b\n")
		requireStatus(t, e.upload(t, router, e.hosted, testModule, "v1.0.0", zipA), http.StatusCreated)
		// The same module and version in the second registry is not a duplicate.
		requireStatus(t, e.upload(t, router, e.second, testModule, "v1.0.0", zipB), http.StatusCreated)

		rec := get(router, moduleURL(hostedSlug, testModule, "v1.0.0.zip"))
		requireStatus(t, rec, http.StatusOK)
		if !bytes.Equal(rec.Body.Bytes(), zipA) {
			t.Fatal("the first registry served the second one's zip")
		}
		rec = get(router, moduleURL(otherSlug, testModule, "v1.0.0.zip"))
		requireStatus(t, rec, http.StatusOK)
		if !bytes.Equal(rec.Body.Bytes(), zipB) {
			t.Fatal("the second registry served the first one's zip")
		}

		// A module only in the second registry is not in the first.
		requireStatus(t, e.upload(t, router, e.second, "example.com/acme/only", "v1.0.0", buildModuleZip(t, "example.com/acme/only", "v1.0.0")), http.StatusCreated)
		requireStatus(t, get(router, goPath(hostedSlug, "example.com/acme/only/@v/list")), http.StatusNotFound)
		requireStatus(t, get(router, goPath(otherSlug, "example.com/acme/only/@v/list")), http.StatusOK)
	})
}

// A mirror registry keeps proxying its upstream and never serves what a
// hosted registry holds.
func TestRouting_MirrorProxiesUpstream(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		e.mustUpload(t, router, testModule, "v1.0.0", buildModuleZip(t, testModule, "v1.0.0"))

		rec := get(router, goPath(mirrorSlug, "example.com/mirrored/@v/list"))
		requireStatus(t, rec, http.StatusOK)
		if rec.Body.String() != "v1.0.0\n" {
			t.Fatalf("mirror list = %q", rec.Body.String())
		}
		rec = get(router, goPath(mirrorSlug, "example.com/mirrored/@v/v1.0.0.mod"))
		requireStatus(t, rec, http.StatusOK)
		if e.upstreamHits.Load() != 2 {
			t.Fatalf("upstream hits = %d, want 2", e.upstreamHits.Load())
		}

		// What was uploaded to a hosted registry is not on the mirror.
		requireStatus(t, get(router, goPath(mirrorSlug, testModule+"/@v/list")), http.StatusNotFound)
	})
}

func TestUploadRoute_Authorization(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		zipBytes := buildModuleZip(t, testModule, "v1.0.0")

		// A registry that does not exist, is not a UUID, or belongs to another
		// tenant is a 404; the tenant in the path must be the caller's.
		requireStatus(t, e.upload(t, router, "00000000-0000-4000-8000-0000000000ff", testModule, "v1.0.0", zipBytes), http.StatusNotFound)
		requireStatus(t, e.upload(t, router, "not-a-uuid", testModule, "v1.0.0", zipBytes), http.StatusNotFound)

		other := newUploadRequest(t, tokenOther, e.uploadPath(e.hosted), testModule, "v1.0.0", zipBytes)
		rec := serve(router, other)
		requireStatus(t, rec, http.StatusForbidden)

		reader := newUploadRequest(t, tokenReader, e.uploadPath(e.hosted), testModule, "v1.0.0", zipBytes)
		requireStatus(t, serve(router, reader), http.StatusForbidden)

		anon := newUploadRequest(t, "", e.uploadPath(e.hosted), testModule, "v1.0.0", zipBytes)
		anon.Header.Del("Authorization")
		requireStatus(t, serve(router, anon), http.StatusUnauthorized)

		// A mirror takes no uploads.
		rec = e.upload(t, router, e.mirror, testModule, "v1.0.0", zipBytes)
		requireStatus(t, rec, http.StatusConflict)
		if !strings.Contains(rec.Body.String(), "mirror") {
			t.Fatalf("body = %s, want the mirror named", rec.Body.String())
		}

		// A removed registry takes none either.
		e.removeRegistry()
		requireStatus(t, e.upload(t, router, e.hosted, testModule, "v1.0.0", zipBytes), http.StatusNotFound)

		// Nothing above stored anything.
		if _, _, err := e.packages.ListVersions(t.Context(), e.tenant, e.hosted, testModule); err == nil {
			t.Fatal("a refused upload stored a module")
		}
	})
}

// A registry id of another ecosystem is not a Go registry.
func TestUploadRoute_RegistryOfAnotherEcosystemIs404(t *testing.T) {
	e := newEnv(t)
	other := e.regs.add(registries.Registry{ID: "00000000-0000-4000-8000-0000000000aa", TenantID: "t1", Ecosystem: ecosystem.NPM, Kind: registries.KindHosted, Slug: "npm-corp"})
	rec := e.upload(t, e.router(), other.ID, testModule, "v1.0.0", buildModuleZip(t, testModule, "v1.0.0"))
	requireStatus(t, rec, http.StatusNotFound)
}

// Purging a registry deletes its rows through the hook, and only its own.
func TestPurgeHook_DeletesRegistryRows(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		e.mustUpload(t, router, testModule, "v1.0.0", buildModuleZip(t, testModule, "v1.0.0"))
		requireStatus(t, e.upload(t, router, e.second, testModule, "v1.0.0", buildModuleZip(t, testModule, "v1.0.0")), http.StatusCreated)

		hook := gomodpackage.NewPurgeHook(e.packages)
		if hook.Ecosystem() != string(ecosystem.Go) {
			t.Fatalf("hook ecosystem = %q", hook.Ecosystem())
		}
		reg := registries.Registry{ID: e.hosted, TenantID: e.tenant, Ecosystem: ecosystem.Go}
		for range 2 { // idempotent
			if err := hook.PurgeRegistry(t.Context(), reg); err != nil {
				t.Fatalf("PurgeRegistry: %v", err)
			}
		}

		requireStatus(t, get(router, moduleURL(hostedSlug, testModule, "v1.0.0.info")), http.StatusNotFound)
		requireStatus(t, get(router, moduleURL(otherSlug, testModule, "v1.0.0.info")), http.StatusOK)
	})
}
