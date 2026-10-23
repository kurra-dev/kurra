package composerhosted_test

import (
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/registries"
)

func (e *env) release(router http.Handler, name string, confirm bool) int {
	path := "/ever-hosted?ecosystem=composer&name=" + url.QueryEscape(name)
	if confirm {
		path += "&confirm=true"
	}
	return e.apiCall(router, http.MethodDelete, path, tokenAdmin, nil).Code
}

// Releasing an ever-hosted name needs the package purged in every hosted
// registry (or an explicit confirmation), is audited, and makes the mirror
// serve the public package again; a reservation that still covers the name's
// vendor keeps it denied.
func TestEverHosted_ReleaseUsesThePurgeChecker(t *testing.T) {
	namespaceCases(t, func(t *testing.T, e *env, router http.Handler) {
		e.mustUploadTo(t, router, e.hosted, "ghost/pkg", "1.0.0")
		e.upstream.setPublic("ghost/pkg")
		if rec := e.mirrorP2(router, "ghost/pkg"); rec.Code != http.StatusForbidden {
			t.Fatalf("mirror after the upload: %d", rec.Code)
		}

		// A live version holds the name.
		if code := e.release(router, "ghost/pkg", false); code != http.StatusConflict {
			t.Fatalf("release with a live version: %d, want 409", code)
		}
		e.mustAdmin(t, http.StatusOK, "remove", tokenAdmin, adminBody{"package": "ghost/pkg"})
		// Removed content is restorable, so it still holds the name.
		if code := e.release(router, "ghost/pkg", false); code != http.StatusConflict {
			t.Fatalf("release with removed content: %d, want 409", code)
		}
		e.mustAdmin(t, http.StatusOK, "purge", tokenAdmin, adminBody{"package": "ghost/pkg"})
		if code := e.release(router, "Ghost/Pkg", false); code != http.StatusNoContent {
			t.Fatalf("release after the purge: %d, want 204", code)
		}
		if everHostedHas(t, e, "ghost/pkg") {
			t.Fatal("the name is still recorded")
		}
		events := e.auditEvents(audit.ActionEverHostedRelease)
		if len(events) != 1 || !strings.Contains(events[0].Detail, "all_versions_purged=true") {
			t.Fatalf("release audit = %+v", events)
		}
		if rec := e.mirrorP2(router, "ghost/pkg"); rec.Code != http.StatusOK {
			t.Fatalf("mirror after the release: %d, want the public package again", rec.Code)
		}

		// With a live version anywhere, only a confirmation releases.
		e.mustUploadTo(t, router, e.hosted, "stubborn/pkg", "1.0.0")
		if code := e.release(router, "stubborn/pkg", true); code != http.StatusNoContent {
			t.Fatalf("confirmed release: %d", code)
		}
		if ev := e.auditEvents(audit.ActionEverHostedRelease); len(ev) != 2 || !strings.Contains(ev[1].Detail, "confirmed=true") {
			t.Fatalf("confirmed release audit = %+v", ev)
		}

		// A reservation covering the vendor keeps the mirrors refusing it.
		e.mustUploadTo(t, router, e.hosted, "held/pkg", "1.0.0")
		mustReserve(t, e, router, e.hosted, "held")
		if code := e.release(router, "held/pkg", true); code != http.StatusNoContent {
			t.Fatalf("release of a reserved name: %d", code)
		}
		e.upstream.setPublic("held/pkg")
		if rec := e.mirrorP2(router, "held/pkg"); rec.Code != http.StatusForbidden {
			t.Fatalf("mirror for a still-reserved vendor: %d, want 403", rec.Code)
		}
	})
}

// A lapsed license blocks adding a reservation, changing strict mode,
// recording an override and uploading; removal, restore, purge, ever-hosted
// release and override removal keep working.
func TestLicenseLapse_BlocksNamespaceWritesButNotRemovalOrRelease(t *testing.T) {
	namespaceCases(t, func(t *testing.T, e *env, router http.Handler) {
		e.setStrict(t, e.hosted, true)
		mustReserve(t, e, router, e.hosted, "lapse")
		e.mustUploadTo(t, router, e.hosted, "lapse/one", "1.0.0")
		e.mustUploadTo(t, router, e.hosted, "lapse/one", "1.1.0")
		e.mustUploadTo(t, router, e.hosted, "lapse/two", "1.0.0")
		if rec := e.apiCall(router, http.MethodPut, "/shadow-overrides", tokenAdmin, map[string]string{"ecosystem": "composer", "name": "lapse/old"}); rec.Code != http.StatusOK {
			t.Fatalf("override: %d", rec.Code)
		}

		e.ent.licensed.Store(false)

		if msg := requireError(t, e.uploadTo(t, router, e.hosted, "lapse/three", "1.0.0"), http.StatusForbidden); !strings.Contains(msg, "not licensed") {
			t.Fatalf("upload in a lapse: %s", msg)
		}
		if rec := e.reserveOn(router, e.hosted, "other", nil); rec.Code != http.StatusForbidden {
			t.Fatalf("reservation in a lapse: %d %s", rec.Code, rec.Body.String())
		}
		if rec := e.apiCall(router, http.MethodPatch, "/registries/"+e.hosted, tokenAdmin, map[string]any{"strict_mode": false}); rec.Code != http.StatusForbidden {
			t.Fatalf("strict mode change in a lapse: %d %s", rec.Code, rec.Body.String())
		}
		if rec := e.apiCall(router, http.MethodPut, "/shadow-overrides", tokenAdmin, map[string]string{"ecosystem": "composer", "name": "lapse/new"}); rec.Code != http.StatusForbidden {
			t.Fatalf("override in a lapse: %d %s", rec.Code, rec.Body.String())
		}

		// Reading and the rest keep working.
		requireStatus(t, get(router, composerPath(hostedSlug, "p2/lapse/one.json"), "kurra_test"), http.StatusOK)
		one := adminBody{"package": "lapse/one", "version": "1.1.0"}
		e.mustAdmin(t, http.StatusOK, "remove", tokenAdmin, one)
		e.mustAdmin(t, http.StatusOK, "restore", tokenAdmin, one)
		e.mustAdmin(t, http.StatusOK, "remove", tokenAdmin, adminBody{"package": "lapse/two"})
		e.mustAdmin(t, http.StatusOK, "purge", tokenAdmin, adminBody{"package": "lapse/two"})
		if code := e.release(router, "lapse/two", false); code != http.StatusNoContent {
			t.Fatalf("release in a lapse: %d", code)
		}
		if rec := e.apiCall(router, http.MethodDelete, "/shadow-overrides?ecosystem=composer&name=lapse/old", tokenAdmin, nil); rec.Code != http.StatusNoContent {
			t.Fatalf("override removal in a lapse: %d", rec.Code)
		}
	})
}

// Everything is per tenant: another tenant's administrator cannot touch the
// reservations or overrides, and a name in one tenant's ever-hosted record
// does not deny another tenant's mirrors (a reservation does, across the
// organisation).
func TestNamespace_IsPerTenant(t *testing.T) {
	namespaceCases(t, func(t *testing.T, e *env, router http.Handler) {
		e.mustUploadTo(t, router, e.hosted, "mine/pkg", "1.0.0")

		for _, call := range []struct{ method, path string }{
			{http.MethodGet, "/registries/" + e.hosted + "/reservations"},
			{http.MethodPut, "/shadow-overrides"},
			{http.MethodGet, "/shadow-overrides"},
			{http.MethodGet, "/ever-hosted"},
		} {
			rec := e.apiCall(router, call.method, call.path, tokenOther, map[string]string{"ecosystem": "composer", "name": "mine/pkg"})
			if rec.Code != http.StatusForbidden && rec.Code != http.StatusUnauthorized {
				t.Fatalf("%s %s as another tenant: %d, want 401 or 403", call.method, call.path, rec.Code)
			}
		}
		// Another tenant's upload to this tenant's registry is refused too.
		if rec := e.apiCall(router, http.MethodDelete, "/ever-hosted?ecosystem=composer&name=mine/pkg", tokenOther, nil); rec.Code != http.StatusForbidden && rec.Code != http.StatusUnauthorized {
			t.Fatalf("release as another tenant: %d", rec.Code)
		}

		ctx := t.Context()
		if e.database == nil {
			if ok, _ := e.namespace.everHosted.Has(ctx, "t2", ecosystem.Composer, "mine/pkg"); ok {
				t.Fatal("another tenant sees the ever-hosted record")
			}
			if d, err := e.namespace.denier.MirrorDenied(ctx, "t2", ecosystem.Composer, "mine/pkg", registries.AddressingPath); err != nil || d.Denied {
				t.Fatalf("another tenant's mirror is denied the name: %+v %v", d, err)
			}
		}
		if d, err := e.namespace.denier.MirrorDenied(ctx, e.tenant, ecosystem.Composer, "mine/pkg", registries.AddressingPath); err != nil || !d.Denied {
			t.Fatalf("the tenant's own mirror is not denied the name: %+v %v", d, err)
		}
	})
}
