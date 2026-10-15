package nugethosted_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/kurra-dev/kurra/internal/hosted"
	"github.com/kurra-dev/kurra/internal/rbac"
)

type serviceIndex struct {
	Version   string `json:"version"`
	Resources []struct {
		ID   string `json:"@id"`
		Type string `json:"@type"`
	} `json:"resources"`
}

func decode[T any](t *testing.T, rec *httptest.ResponseRecorder) T {
	t.Helper()
	var v T
	if err := json.Unmarshal(rec.Body.Bytes(), &v); err != nil {
		t.Fatalf("invalid JSON: %v\n%s", err, rec.Body.String())
	}
	return v
}

func versionsOf(t *testing.T, rec *httptest.ResponseRecorder) []string {
	t.Helper()
	requireStatus(t, rec, http.StatusOK)
	return decode[struct {
		Versions []string `json:"versions"`
	}](t, rec).Versions
}

// A pushed package is served by the service index, the flat container and its
// nuspec, all under the registry's own prefix.
func TestPushThenRead(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		nupkg := buildNupkg(t, pkgOpts{id: "Acme.Widgets", version: "1.0.0"})
		mustPush(t, router, nupkg)

		idx := decode[serviceIndex](t, get(router, hostedURL+"/v3/index.json"))
		types := map[string]string{}
		for _, r := range idx.Resources {
			types[r.Type] = r.ID
			if !strings.HasPrefix(r.ID, publicBase+hostedURL+"/") {
				t.Errorf("resource %s = %q, want a URL under %s", r.Type, r.ID, publicBase+hostedURL)
			}
			if strings.HasPrefix(r.Type, "RepositorySignatures") {
				t.Errorf("the service index advertises %s, which makes .NET demand repository-signed packages", r.Type)
			}
		}
		for _, want := range []string{"PackagePublish/2.0.0", "PackageBaseAddress/3.0.0", "RegistrationsBaseUrl", "RegistrationsBaseUrl/3.6.0", "SearchQueryService", "SearchQueryService/3.5.0", "SearchAutocompleteService"} {
			if types[want] == "" {
				t.Errorf("the service index has no %s resource", want)
			}
		}
		if got := types["PackageBaseAddress/3.0.0"]; got != publicBase+hostedURL+"/v3-flatcontainer/" {
			t.Errorf("PackageBaseAddress = %q", got)
		}

		if got := versionsOf(t, get(router, hostedURL+"/v3-flatcontainer/acme.widgets/index.json")); len(got) != 1 || got[0] != "1.0.0" {
			t.Fatalf("versions = %v, want [1.0.0]", got)
		}
		rec := get(router, hostedURL+"/v3-flatcontainer/acme.widgets/1.0.0/acme.widgets.1.0.0.nupkg")
		requireStatus(t, rec, http.StatusOK)
		if !bytes.Equal(rec.Body.Bytes(), nupkg) {
			t.Fatal("the served .nupkg differs from the pushed bytes")
		}
		rec = get(router, hostedURL+"/v3-flatcontainer/acme.widgets/1.0.0/acme.widgets.nuspec")
		requireStatus(t, rec, http.StatusOK)
		if !strings.HasPrefix(rec.Body.String(), `<?xml version="1.0"?>`) || !strings.Contains(rec.Body.String(), "<id>Acme.Widgets</id>") {
			t.Fatalf("the served nuspec is not the pushed XML: %s", rec.Body.String())
		}
		if got := rec.Header().Get("Content-Type"); got != "text/plain; charset=utf-8" {
			t.Errorf("nuspec Content-Type = %q, want text/plain", got)
		}
		if got := rec.Header().Get("X-Content-Type-Options"); got != "nosniff" {
			t.Errorf("nuspec X-Content-Type-Options = %q", got)
		}
	})
}

// HEAD is answered on the flat container, as NuGet.Client probes with it.
func TestFlatContainerHead(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		nupkg := simple(t, "Acme.Widgets", "1.0.0")
		mustPush(t, router, nupkg)
		// net/http drops the body of a JSON answer to a HEAD; the file routes
		// must not even read it.
		requireStatus(t, request(router, http.MethodHead, hostedURL+"/v3-flatcontainer/acme.widgets/index.json", "kurra_test", nil, nil), http.StatusOK)
		for _, path := range []string{
			"/v3-flatcontainer/acme.widgets/1.0.0/acme.widgets.1.0.0.nupkg",
			"/v3-flatcontainer/acme.widgets/1.0.0/acme.widgets.nuspec",
		} {
			rec := request(router, http.MethodHead, hostedURL+path, "kurra_test", nil, nil)
			requireStatus(t, rec, http.StatusOK)
			if rec.Body.Len() != 0 {
				t.Errorf("HEAD %s returned a body", path)
			}
			if rec.Header().Get("Content-Length") == "" {
				t.Errorf("HEAD %s has no Content-Length", path)
			}
		}
	})
}

// Versions are keyed as NuGet normalizes them, ids case-insensitively.
func TestCanonicalVersionsAndCaseInsensitiveIDs(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		mustPush(t, router, simple(t, "Acme.Widgets", "1.0"))
		if got := versionsOf(t, get(router, hostedURL+"/v3-flatcontainer/acme.widgets/index.json")); len(got) != 1 || got[0] != "1.0.0" {
			t.Fatalf("a push of 1.0 lists as %v, want [1.0.0]", got)
		}
		// Every other spelling of that version is a duplicate.
		for _, v := range []string{"1.0.0", "1.0.0.0", "01.0.0", "1.0.0+build.5", "1"} {
			rec := push(router, hostedURL, simple(t, "ACME.WIDGETS", v), t)
			if rec.Code != http.StatusConflict {
				t.Errorf("push of %s over 1.0: status = %d, want 409 (body: %s)", v, rec.Code, rec.Body.String())
			}
		}
		// A different case of the id is the same package; a prerelease label is
		// compared without case and listed in lowercase.
		mustPush(t, router, simple(t, "acme.widgets", "2.0.0-Beta.1"))
		if rec := push(router, hostedURL, simple(t, "Acme.Widgets", "2.0.0-beta.01"), t); rec.Code != http.StatusConflict {
			t.Fatalf("push of 2.0.0-beta.01 over 2.0.0-Beta.1: status = %d, want 409", rec.Code)
		}
		mustPush(t, router, simple(t, "Acme.Widgets", "1.2.3.4"))
		if got := versionsOf(t, get(router, hostedURL+"/v3-flatcontainer/ACME.Widgets/index.json")); strings.Join(got, ",") != "1.0.0,1.2.3.4,2.0.0-beta.1" {
			t.Fatalf("versions = %v, want 1.0.0, 1.2.3.4, 2.0.0-beta.1 in NuGet order", got)
		}

		// The client asks for the lowercase normalized version; any spelling
		// finds it.
		for _, v := range []string{"2.0.0-beta.1", "2.0.0-Beta.1", "2.0.0-BETA.1+meta"} {
			p := "/v3-flatcontainer/acme.widgets/" + v + "/acme.widgets." + v + ".nupkg"
			requireStatus(t, get(router, hostedURL+p), http.StatusOK)
		}
		requireStatus(t, get(router, hostedURL+"/v3-flatcontainer/acme.widgets/1.0/acme.widgets.1.0.nupkg"), http.StatusOK)
		// The file name must restate the version, and name the id.
		requireStatus(t, get(router, hostedURL+"/v3-flatcontainer/acme.widgets/1.0.0/acme.widgets.2.0.0-beta.1.nupkg"), http.StatusNotFound)
		requireStatus(t, get(router, hostedURL+"/v3-flatcontainer/acme.widgets/1.0.0/other.1.0.0.nupkg"), http.StatusNotFound)
		requireStatus(t, get(router, hostedURL+"/v3-flatcontainer/acme.widgets/not-a-version/acme.widgets.not-a-version.nupkg"), http.StatusNotFound)
	})
}

// A true duplicate answers 409 and the original package is untouched.
func TestDuplicatePushKeepsOriginal(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		original := buildNupkg(t, pkgOpts{id: "Acme.Widgets", version: "1.0.0", description: "original"})
		mustPush(t, router, original)

		rec := push(router, hostedURL, buildNupkg(t, pkgOpts{id: "Acme.Widgets", version: "1.0.0", description: "different bytes"}), t)
		requireStatus(t, rec, http.StatusConflict)
		// An identical re-push is a duplicate too: --skip-duplicate relies on it.
		requireStatus(t, push(router, hostedURL, original, t), http.StatusConflict)

		rec = get(router, hostedURL+"/v3-flatcontainer/acme.widgets/1.0.0/acme.widgets.1.0.0.nupkg")
		requireStatus(t, rec, http.StatusOK)
		if !bytes.Equal(rec.Body.Bytes(), original) {
			t.Fatal("the original .nupkg changed after a rejected re-push")
		}
	})
}

// Routes exist only under /nuget/<slug>/, and an unknown or removed slug is a
// 404 that never reaches nuget.org.
func TestRoutingAndNoFallthrough(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		mustPush(t, router, simple(t, "Acme.Widgets", "1.0.0"))

		for _, path := range []string{
			"/nuget/v3/index.json",
			"/nuget/v3-flatcontainer/acme.widgets/index.json",
			"/nuget/v3-flatcontainer/newtonsoft.json/index.json",
			"/nuget/v3-flatcontainer/acme.widgets/1.0.0/acme.widgets.1.0.0.nupkg",
			"/nuget/nope/v3/index.json",
			"/nuget/" + hostedSlug,
		} {
			requireStatus(t, get(router, path), http.StatusNotFound)
		}
		rec := request(router, http.MethodPut, "/nuget/v3/push", "kurra_test", nil, nil)
		requireStatus(t, rec, http.StatusNotFound)

		// A hosted miss is a 404, never an answer from the mirror.
		before := e.upstreamHits.Load()
		for _, path := range []string{
			hostedURL + "/v3-flatcontainer/newtonsoft.json/index.json",
			hostedURL + "/v3-flatcontainer/newtonsoft.json/13.0.3/newtonsoft.json.13.0.3.nupkg",
			hostedURL + "/v3-flatcontainer/acme.widgets/9.9.9/acme.widgets.9.9.9.nupkg",
			hostedURL + "/v3/registration/newtonsoft.json/index.json",
		} {
			requireStatus(t, get(router, path), http.StatusNotFound)
		}
		if got := e.upstreamHits.Load(); got != before {
			t.Fatalf("%d requests reached the upstream for hosted misses", got-before)
		}

		// A removed registry is a 404 everywhere.
		e.removeRegistry()
		requireStatus(t, get(router, hostedURL+"/v3/index.json"), http.StatusNotFound)
		requireStatus(t, get(router, hostedURL+"/v3-flatcontainer/acme.widgets/index.json"), http.StatusNotFound)
		requireStatus(t, push(router, hostedURL, simple(t, "Acme.Other", "1.0.0"), t), http.StatusNotFound)
	})
}

// A registry belongs to a tenant: another tenant's token finds nothing, and
// the same id in two registries is two packages.
func TestTenantAndRegistryIsolation(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		mustPush(t, router, simple(t, "Acme.Widgets", "1.0.0"))

		rec := request(router, http.MethodGet, hostedURL+"/v3-flatcontainer/acme.widgets/index.json", tokenOther, nil, nil)
		requireStatus(t, rec, http.StatusNotFound)
		req := newPush(t, hostedURL, tokenOther, simple(t, "Acme.Widgets", "9.0.0"))
		rec = httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		requireStatus(t, rec, http.StatusNotFound)

		secondURL := "/nuget/" + otherSlug
		requireStatus(t, get(router, secondURL+"/v3-flatcontainer/acme.widgets/index.json"), http.StatusNotFound)
		requireStatus(t, push(router, secondURL, simple(t, "Acme.Widgets", "2.0.0"), t), http.StatusCreated)
		// The first registry's 1.0.0 can be pushed to the second as well.
		requireStatus(t, push(router, secondURL, simple(t, "Acme.Widgets", "1.0.0"), t), http.StatusCreated)
		if got := versionsOf(t, get(router, hostedURL+"/v3-flatcontainer/acme.widgets/index.json")); len(got) != 1 {
			t.Fatalf("the first registry lists %v, want only its own 1.0.0", got)
		}
		if got := versionsOf(t, get(router, secondURL+"/v3-flatcontainer/acme.widgets/index.json")); len(got) != 2 {
			t.Fatalf("the second registry lists %v, want 1.0.0 and 2.0.0", got)
		}
	})
}

// Unlist, relist and admin removal need nuget:delete, which nuget:publish does
// not imply; a refused unlist is audited. Restore stays registries:admin.
func TestRemovalNeedsNuGetDelete(t *testing.T) {
	e := newEnv(t)
	router := e.router()
	mustPush(t, router, simple(t, "Acme.Widgets", "1.0.0"))
	path := hostedURL + "/v3/push/acme.widgets/1.0.0"

	for _, method := range []string{http.MethodDelete, http.MethodPost} {
		e.gov.reset()
		rec := request(router, method, path, "kurra_test", nil, nil)
		requireStatus(t, rec, http.StatusForbidden)
		if !strings.Contains(rec.Body.String(), string(rbac.PermissionNuGetDelete)) {
			t.Fatalf("%s body = %q", method, rec.Body.String())
		}
		if ev := e.gov.only(t); ev.Kind != hosted.EventRefused || ev.Outcome != hosted.OutcomeRefused || !strings.Contains(ev.Detail, string(rbac.PermissionNuGetDelete)) {
			t.Fatalf("refused %s event = %+v", method, ev)
		}
	}
	requireStatus(t, request(router, http.MethodDelete, path, tokenDeleter, nil, nil), http.StatusNoContent)
	requireStatus(t, request(router, http.MethodPost, path, tokenDeleter, nil, nil), http.StatusOK)

	body := adminBody{"package": widgets, "version": "1.0.0"}
	e.mustAdmin(t, http.StatusForbidden, "remove", "kurra_test", body)
	e.mustAdmin(t, http.StatusOK, "remove", tokenDeleter, body)
	e.mustAdmin(t, http.StatusForbidden, "restore", tokenDeleter, body)
	e.mustAdmin(t, http.StatusOK, "restore", tokenAdmin, body)
	e.mustAdmin(t, http.StatusOK, "remove", tokenAdmin, body)
}

// Writes need nuget:publish, and a mirror takes none.
func TestPermissionsAndMirrorWrites(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		mustPush(t, router, simple(t, "Acme.Widgets", "1.0.0"))

		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, newPush(t, hostedURL, tokenReader, simple(t, "Acme.Other", "1.0.0")))
		requireStatus(t, rec, http.StatusForbidden)
		requireStatus(t, request(router, http.MethodDelete, hostedURL+"/v3/push/acme.widgets/1.0.0", tokenReader, nil, nil), http.StatusForbidden)
		// The reader token reads.
		requireStatus(t, request(router, http.MethodGet, hostedURL+"/v3-flatcontainer/acme.widgets/index.json", tokenReader, nil, nil), http.StatusOK)

		mirrorURL := "/nuget/" + mirrorSlug
		rec = httptest.NewRecorder()
		router.ServeHTTP(rec, newPush(t, mirrorURL, "kurra_test", simple(t, "Acme.Other", "1.0.0")))
		requireStatus(t, rec, http.StatusMethodNotAllowed)
		requireStatus(t, request(router, http.MethodDelete, mirrorURL+"/v3/push/acme.widgets/1.0.0", tokenAdmin, nil, nil), http.StatusMethodNotAllowed)

		// No credentials: a Basic challenge, as NuGet.Client expects.
		rec = request(router, http.MethodGet, hostedURL+"/v3/index.json", "", nil, nil)
		requireStatus(t, rec, http.StatusUnauthorized)
		if got := rec.Header().Get("WWW-Authenticate"); !strings.HasPrefix(got, "Basic") {
			t.Fatalf("WWW-Authenticate = %q, want a Basic challenge", got)
		}
	})
}

// The mirror is a registry too: its service index points at its own prefix
// and drops the publish and signature resources, and it keeps serving the
// upstream's version lists.
func TestMirrorServiceIndexAndVersions(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		mirrorURL := "/nuget/" + mirrorSlug
		idx := decode[serviceIndex](t, get(router, mirrorURL+"/v3/index.json"))
		var base string
		for _, r := range idx.Resources {
			switch {
			case strings.HasPrefix(r.Type, "PackageBaseAddress"):
				base = r.ID
			case strings.HasPrefix(r.Type, "PackagePublish"), strings.HasPrefix(r.Type, "RepositorySignatures"):
				t.Errorf("the mirror's service index has %s", r.Type)
			}
		}
		if base != publicBase+mirrorURL+"/v3-flatcontainer/" {
			t.Fatalf("PackageBaseAddress = %q, want the mirror's own prefix", base)
		}
		if got := versionsOf(t, get(router, mirrorURL+"/v3-flatcontainer/Newtonsoft.Json/index.json")); len(got) != 1 || got[0] != "13.0.3" {
			t.Fatalf("mirror versions = %v", got)
		}
		// A mirror serves only what its upstream's index has: this one has
		// no plain registration hive and no search service.
		requireStatus(t, get(router, mirrorURL+"/v3/search?q=x"), http.StatusNotFound)
		requireStatus(t, get(router, mirrorURL+"/v3/registration/x/index.json"), http.StatusNotFound)
	})
}

// Generated URLs use the configured base URL, never the request's Host.
func TestGeneratedURLsUseBaseURL(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		mustPush(t, router, simple(t, "Acme.Widgets", "1.0.0"))
		req := httptest.NewRequest(http.MethodGet, hostedURL+"/v3/registration/acme.widgets/index.json", nil)
		req.Host = "evil.example.net"
		req.Header.Set("X-Forwarded-Proto", "http")
		req.Header.Set("X-Forwarded-Host", "evil.example.net")
		req.Header.Set("Authorization", "Bearer kurra_test")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		requireStatus(t, rec, http.StatusOK)
		if strings.Contains(rec.Body.String(), "evil.example.net") || !strings.Contains(rec.Body.String(), publicBase+hostedURL+"/v3/registration/acme.widgets/1.0.0.json") {
			t.Fatalf("registration URLs are not built on the base URL: %s", rec.Body.String())
		}
		for _, path := range []string{"/v3/index.json", "/v3/search"} {
			req := httptest.NewRequest(http.MethodGet, hostedURL+path, nil)
			req.Host = "evil.example.net"
			req.Header.Set("Authorization", "Bearer kurra_test")
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, req)
			if strings.Contains(rec.Body.String(), "evil.example.net") {
				t.Fatalf("%s names the request's Host: %s", path, rec.Body.String())
			}
		}
	})
}

// A version removed earlier is never pushed again, in any spelling, and the
// refusal is not a 409, which --skip-duplicate would treat as success.
func TestTombstonedVersionIsRefused(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		e.tombstone("Acme.Widgets", "1.0.0")
		for _, v := range []string{"1.0.0", "1.0", "1.0.0.0+x"} {
			rec := push(router, hostedURL, simple(t, "ACME.WIDGETS", v), t)
			requireStatus(t, rec, http.StatusForbidden)
			if !strings.Contains(rec.Body.String(), "removed") {
				t.Errorf("the refusal does not say the version was removed: %s", rec.Body.String())
			}
		}
		requireStatus(t, get(router, hostedURL+"/v3-flatcontainer/acme.widgets/index.json"), http.StatusNotFound)
		requireStatus(t, push(router, hostedURL, simple(t, "Acme.Widgets", "1.0.1"), t), http.StatusCreated)
	})
}

// A lapsed license refuses pushes but keeps the registry readable and the
// unlist and relist calls working.
func TestLapsedLicense(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		nupkg := simple(t, "Acme.Widgets", "1.0.0")
		mustPush(t, router, nupkg)

		e.ent.licensed.Store(false)
		rec := push(router, hostedURL, simple(t, "Acme.Widgets", "2.0.0"), t)
		if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "not licensed") {
			t.Fatalf("push in a lapse: status = %d, body = %q", rec.Code, rec.Body.String())
		}
		requireStatus(t, get(router, hostedURL+"/v3/index.json"), http.StatusOK)
		rec = get(router, hostedURL+"/v3-flatcontainer/acme.widgets/1.0.0/acme.widgets.1.0.0.nupkg")
		requireStatus(t, rec, http.StatusOK)
		if !bytes.Equal(rec.Body.Bytes(), nupkg) {
			t.Fatal("the package is not served in a lapse")
		}
		requireStatus(t, request(router, http.MethodDelete, hostedURL+"/v3/push/acme.widgets/1.0.0", tokenAdmin, nil, nil), http.StatusNoContent)
		requireStatus(t, request(router, http.MethodPost, hostedURL+"/v3/push/acme.widgets/1.0.0", tokenAdmin, nil, nil), http.StatusOK)
	})
}

// Unlisting keeps the version downloadable and in the flat container but
// marks it unlisted; relisting reverses it.
func TestUnlistAndRelist(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		nupkg := simple(t, "Acme.Widgets", "1.0.0")
		mustPush(t, router, nupkg)
		mustPush(t, router, simple(t, "Acme.Widgets", "2.0.0"))

		// The client sends the version as the user typed it.
		requireStatus(t, request(router, http.MethodDelete, hostedURL+"/v3/push/ACME.Widgets/1.0", tokenAdmin, nil, nil), http.StatusNoContent)
		requireStatus(t, request(router, http.MethodDelete, hostedURL+"/v3/push/acme.widgets/1.0.0", tokenAdmin, nil, nil), http.StatusNoContent)

		if got := versionsOf(t, get(router, hostedURL+"/v3-flatcontainer/acme.widgets/index.json")); len(got) != 2 {
			t.Fatalf("an unlisted version left the flat container: %v", got)
		}
		rec := get(router, hostedURL+"/v3-flatcontainer/acme.widgets/1.0.0/acme.widgets.1.0.0.nupkg")
		requireStatus(t, rec, http.StatusOK)
		if !bytes.Equal(rec.Body.Bytes(), nupkg) {
			t.Fatal("an unlisted version is not downloadable")
		}
		// Pushing it again is still a duplicate.
		requireStatus(t, push(router, hostedURL, nupkg, t), http.StatusConflict)

		requireStatus(t, request(router, http.MethodDelete, hostedURL+"/v3/push/acme.widgets/9.9.9", tokenAdmin, nil, nil), http.StatusNotFound)
		requireStatus(t, request(router, http.MethodDelete, hostedURL+"/v3/push/nope/1.0.0", tokenAdmin, nil, nil), http.StatusNotFound)
		requireStatus(t, request(router, http.MethodDelete, hostedURL+"/v3/push/acme.widgets/not-a-version", tokenAdmin, nil, nil), http.StatusNotFound)
		requireStatus(t, request(router, http.MethodPost, hostedURL+"/v3/push/acme.widgets/9.9.9", tokenAdmin, nil, nil), http.StatusNotFound)

		requireStatus(t, request(router, http.MethodPost, hostedURL+"/v3/push/acme.widgets/1.0.0", tokenAdmin, nil, nil), http.StatusOK)
		// Relisting a listed version succeeds.
		requireStatus(t, request(router, http.MethodPost, hostedURL+"/v3/push/acme.widgets/1.0.0", tokenAdmin, nil, nil), http.StatusOK)
	})
}
