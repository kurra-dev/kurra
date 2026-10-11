package mavenhosted_test

import (
	"net/http"
	"strings"
	"testing"
)

// The unprefixed routes are gone: /maven/<group>/... is read as a registry
// slug, which does not exist, so nothing is served and nothing reaches an
// upstream.
func TestRouting_UnprefixedPathsAreNotServed(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		deployRelease(t, router, "1.0.0")
		for _, path := range []string{
			"/maven/" + filePath("1.0.0", "billing-1.0.0.jar"),
			"/maven/" + gaDir + "maven-metadata.xml",
			"/maven/org/public/lib/1.0/lib-1.0.jar",
		} {
			rec := get(router, path)
			requireStatus(t, rec, http.StatusNotFound)
			if !strings.Contains(rec.Body.String(), "registry not found") {
				t.Errorf("GET %s: body = %q", path, rec.Body.String())
			}
		}
		if rec := put(router, "/maven/"+filePath("2.0.0", "billing-2.0.0.jar"), tokenA, []byte("x")); rec.Code != http.StatusNotFound {
			t.Errorf("unprefixed PUT: status = %d, want 404", rec.Code)
		}
		if n := e.upstreamHits.Load(); n != 0 {
			t.Fatalf("%d requests reached the upstream", n)
		}
	})
}

// A hosted registry answers a path it does not have with a 404 and never asks
// an upstream, whether or not a mirror of the tenant has it.
func TestRouting_HostedMissNeverReachesAnUpstream(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		for _, path := range []string{
			"/org/public/lib/1.0/lib-1.0.jar",
			"/org/public/lib/maven-metadata.xml",
			"/org/public/lib/maven-metadata.xml.sha1",
			"/org/public/lib/1.0/lib-1.0.jar.sha1",
			"/.meta/prefixes.txt",
		} {
			requireStatus(t, get(router, hostedURL+path), http.StatusNotFound)
			requireStatus(t, request(router, http.MethodHead, hostedURL+path, tokenA, nil, nil), http.StatusNotFound)
		}
		if n := e.upstreamHits.Load(); n != 0 {
			t.Fatalf("%d requests reached the upstream", n)
		}
		// The mirror of the same tenant still reaches it.
		requireStatus(t, get(router, "/maven/"+mirrorSlug+"/org/public/lib/1.0/lib-1.0.jar"), http.StatusOK)
		if e.upstreamHits.Load() == 0 {
			t.Fatal("the mirror did not reach its upstream")
		}
	})
}

// Hosted content is invisible to the tenant's mirror, and the mirror's to the
// hosted registry: no fall-through in either direction.
func TestRouting_HostedAndMirrorAreSeparate(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		deployRelease(t, router, "1.0.0")
		before := e.upstreamHits.Load()
		rec := get(router, "/maven/"+mirrorSlug+"/"+filePath("1.0.0", "billing-1.0.0.jar"))
		if rec.Code == http.StatusOK && rec.Body.String() == "jar-1.0.0" {
			t.Fatal("the mirror served a hosted file")
		}
		if e.upstreamHits.Load() == before {
			t.Fatal("the mirror should have asked its upstream for the path")
		}
		requireStatus(t, get(router, hostedURL+"/org/public/lib/1.0/lib-1.0.jar"), http.StatusNotFound)
	})
}

// Slugs resolve per tenant; an unknown slug, another tenant's slug and a
// removed registry are all a plain 404.
func TestRouting_ResolutionAndIsolation(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		deployRelease(t, router, "1.0.0")
		path := "/" + filePath("1.0.0", "billing-1.0.0.jar")

		requireStatus(t, get(router, "/maven/nosuch"+path), http.StatusNotFound)
		rec := request(router, http.MethodGet, hostedURL+path, tokenOther, nil, nil)
		requireStatus(t, rec, http.StatusNotFound)
		if strings.Contains(rec.Body.String(), "jar-1.0.0") {
			t.Fatal("another tenant read this tenant's file")
		}
		if rec := request(router, http.MethodPut, hostedURL+path, tokenOther, []byte("x"), nil); rec.Code != http.StatusNotFound {
			t.Fatalf("another tenant's PUT: status = %d, want 404", rec.Code)
		}

		requireStatus(t, get(router, hostedURL+path), http.StatusOK)
		e.removeRegistry()
		requireStatus(t, get(router, hostedURL+path), http.StatusNotFound)
	})
}

// The same coordinates in two hosted registries are two independent artifacts.
func TestRouting_TwoRegistriesAreIndependent(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		deployRelease(t, router, "1.0.0")
		requireStatus(t, get(router, "/maven/"+secondSlug+"/"+filePath("1.0.0", "billing-1.0.0.jar")), http.StatusNotFound)
		requireStatus(t, get(router, "/maven/"+secondSlug+"/"+gaDir+"maven-metadata.xml"), http.StatusNotFound)

		// The same coordinates, different bytes, in the second registry.
		jar := filePath("1.0.0", "billing-1.0.0.jar")
		second := "/maven/" + secondSlug + "/"
		requireStatus(t, put(router, second+filePath("1.0.0", "billing-1.0.0.pom"), tokenA, []byte("<project/>")), http.StatusCreated)
		requireStatus(t, put(router, second+jar, tokenA, []byte("other-bytes")), http.StatusCreated)
		requireStatus(t, put(router, second+gaDir+"maven-metadata.xml", tokenA, artifactMetadata("1.0.0")), http.StatusCreated)
		if rec := get(router, "/maven/"+secondSlug+"/"+jar); rec.Body.String() != "other-bytes" {
			t.Fatalf("second registry serves %q", rec.Body.String())
		}
		if rec := get(router, hostedURL+"/"+jar); rec.Body.String() != "jar-1.0.0" {
			t.Fatalf("main registry serves %q", rec.Body.String())
		}
	})
}

// Maven and Gradle send credentials only after a challenge: a request without
// a valid token gets a 401 with a Basic challenge.
func TestAuth_ChallengeAndWrongCredentials(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		path := hostedURL + "/" + filePath("1.0.0", "billing-1.0.0.pom")
		for _, method := range []string{http.MethodGet, http.MethodHead, http.MethodPut} {
			rec := request(router, method, path, "", []byte("x"), nil)
			requireStatus(t, rec, http.StatusUnauthorized)
			if got := rec.Header().Get("WWW-Authenticate"); !strings.HasPrefix(got, "Basic ") {
				t.Errorf("%s: WWW-Authenticate = %q, want a Basic challenge", method, got)
			}
			rec = request(router, method, path, "kurra_wrong", []byte("x"), nil)
			requireStatus(t, rec, http.StatusUnauthorized)
			if strings.Contains(rec.Body.String(), "kurra_wrong") {
				t.Errorf("%s: the response echoes the presented token", method)
			}
		}
	})
}

// A reader token reads but cannot deploy; the refusal is a plain-text 403.
func TestAuth_ReaderCannotDeploy(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		deployRelease(t, router, "1.0.0")
		rec := request(router, http.MethodGet, hostedURL+"/"+filePath("1.0.0", "billing-1.0.0.jar"), tokenReader, nil, nil)
		requireStatus(t, rec, http.StatusOK)
		rec = request(router, http.MethodPut, hostedURL+"/"+filePath("2.0.0", "billing-2.0.0.jar"), tokenReader, []byte("x"), nil)
		requireStatus(t, rec, http.StatusForbidden)
		if strings.HasPrefix(rec.Body.String(), "{") {
			t.Fatalf("the refusal is not plain text: %s", rec.Body.String())
		}
	})
}

// A mirror takes no deploys: 405 for a token that may publish, 403 for one
// that may not. Methods the layout does not use are 405 on both kinds, with an
// Allow header.
func TestMethods_MirrorAndUnsupported(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		mirror := "/maven/" + mirrorSlug + "/org/public/lib/1.0/lib-1.0.jar"
		requireStatus(t, put(router, mirror, tokenA, []byte("x")), http.StatusMethodNotAllowed)
		requireStatus(t, put(router, mirror, tokenReader, []byte("x")), http.StatusForbidden)
		if n := e.upstreamHits.Load(); n != 0 {
			t.Fatalf("a refused PUT reached the upstream (%d)", n)
		}

		for _, method := range []string{http.MethodPost, http.MethodPatch, http.MethodDelete} {
			rec := request(router, method, hostedURL+"/"+filePath("1.0.0", "billing-1.0.0.jar"), tokenA, nil, nil)
			requireStatus(t, rec, http.StatusMethodNotAllowed)
			if got := rec.Header().Get("Allow"); got != "GET, HEAD, PUT" {
				t.Errorf("hosted %s: Allow = %q", method, got)
			}
			rec = request(router, method, mirror, tokenA, nil, nil)
			requireStatus(t, rec, http.StatusMethodNotAllowed)
			if got := rec.Header().Get("Allow"); got != "GET" {
				t.Errorf("mirror %s: Allow = %q", method, got)
			}
		}
	})
}

// A deploy needs the hosted-registry license; reads, the generated metadata
// and the admin removal keep working when it lapses.
func TestLicense_LapseKeepsReadsAndRemoval(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		deployRelease(t, router, "1.0.0")

		e.ent.licensed.Store(false)
		rec := put(router, hostedURL+"/"+filePath("2.0.0", "billing-2.0.0.jar"), tokenA, []byte("x"))
		requireStatus(t, rec, http.StatusForbidden)
		if !strings.Contains(rec.Body.String(), "not licensed") {
			t.Errorf("body = %q", rec.Body.String())
		}
		requireStatus(t, put(router, hostedURL+"/"+gaDir+"maven-metadata.xml", tokenA, artifactMetadata("1.0.0")), http.StatusForbidden)
		requireStatus(t, put(router, hostedURL+"/"+filePath("1.0.0", "billing-1.0.0.jar.sha1"), tokenA, []byte("x")), http.StatusForbidden)

		requireStatus(t, get(router, hostedURL+"/"+filePath("1.0.0", "billing-1.0.0.jar")), http.StatusOK)
		requireStatus(t, get(router, hostedURL+"/"+gaDir+"maven-metadata.xml"), http.StatusOK)
		rec = adminRequest(router, http.MethodDelete, adminPackages(e)+"/com.acme/billing/1.0.0", tokenAdmin)
		requireStatus(t, rec, http.StatusNoContent)
		requireStatus(t, get(router, hostedURL+"/"+filePath("1.0.0", "billing-1.0.0.jar")), http.StatusNotFound)
	})
}

// adminPackages is the admin-API prefix of the main hosted registry's
// packages.
func adminPackages(e *env) string {
	return "/api/v1/tenants/" + e.tenant + "/registries/" + e.hosted + "/maven-packages"
}
