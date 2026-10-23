package gomodhosted_test

import (
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/registries"
)

func (e *env) release(router http.Handler, modulePath string, confirm bool) int {
	path := "/ever-hosted?ecosystem=go&name=" + url.QueryEscape(modulePath)
	if confirm {
		path += "&confirm=true"
	}
	return e.apiCall(router, http.MethodDelete, path, tokenAdmin, nil).Code
}

// Releasing an ever-hosted path needs the module purged in every hosted
// registry (or an explicit confirmation), is audited, and makes the mirror
// serve the public module again; a reservation that still covers the path
// keeps it denied.
func TestEverHosted_ReleaseUsesThePurgeChecker(t *testing.T) {
	namespaceCases(t, func(t *testing.T, e *env, router http.Handler) {
		e.uploadVersion(t, router, "example.com/ghost/lib", "v1.0.0")
		e.upstream.setPublic("example.com/ghost/lib")
		if rec := e.mirrorList(t, router, "example.com/ghost/lib"); rec.Code != http.StatusForbidden {
			t.Fatalf("mirror after the upload: %d", rec.Code)
		}

		// A live version holds the path.
		if code := e.release(router, "example.com/ghost/lib", false); code != http.StatusConflict {
			t.Fatalf("release with a live version: %d, want 409", code)
		}
		e.mustAdmin(t, http.StatusOK, "remove", tokenAdmin, adminBody{"module": "example.com/ghost/lib"})
		// Removed content is restorable, so it still holds the path.
		if code := e.release(router, "example.com/ghost/lib", false); code != http.StatusConflict {
			t.Fatalf("release with removed content: %d, want 409", code)
		}
		e.mustAdmin(t, http.StatusOK, "purge", tokenAdmin, adminBody{"module": "example.com/ghost/lib"})
		if code := e.release(router, "Example.com/Ghost/Lib", false); code != http.StatusNoContent {
			t.Fatalf("release after the purge: %d, want 204", code)
		}
		if everHostedHas(t, e, "example.com/ghost/lib") {
			t.Fatal("the path is still recorded")
		}
		events := e.auditEvents(audit.ActionEverHostedRelease)
		if len(events) != 1 || !strings.Contains(events[0].Detail, "all_versions_purged=true") {
			t.Fatalf("release audit = %+v", events)
		}
		if rec := e.mirrorList(t, router, "example.com/ghost/lib"); rec.Code != http.StatusOK {
			t.Fatalf("mirror after the release: %d, want the public module again", rec.Code)
		}

		// With a live version anywhere, only a confirmation releases.
		e.uploadVersion(t, router, "example.com/stubborn/lib", "v1.0.0")
		if code := e.release(router, "example.com/stubborn/lib", true); code != http.StatusNoContent {
			t.Fatalf("confirmed release: %d", code)
		}
		if ev := e.auditEvents(audit.ActionEverHostedRelease); len(ev) != 2 || !strings.Contains(ev[1].Detail, "confirmed=true") {
			t.Fatalf("confirmed release audit = %+v", ev)
		}

		// A reservation covering the path keeps the mirrors refusing it.
		e.uploadVersion(t, router, "example.com/held/lib", "v1.0.0")
		mustReserve(t, e, router, e.hosted, "example.com/held")
		if code := e.release(router, "example.com/held/lib", true); code != http.StatusNoContent {
			t.Fatalf("release of a reserved path: %d", code)
		}
		e.upstream.setPublic("example.com/held/lib")
		if rec := e.mirrorList(t, router, "example.com/held/lib"); rec.Code != http.StatusForbidden {
			t.Fatalf("mirror for a still-reserved path: %d, want 403", rec.Code)
		}
	})
}

// A lapsed license blocks adding a reservation, changing strict mode,
// recording an override and uploading; removal, restore, purge, ever-hosted
// release and override removal keep working, and so do reads.
func TestLicenseLapse_BlocksNamespaceWritesButNotRemovalOrRelease(t *testing.T) {
	namespaceCases(t, func(t *testing.T, e *env, router http.Handler) {
		e.setStrict(t, e.hosted, true)
		mustReserve(t, e, router, e.hosted, "example.com/lapse")
		e.mustUploadTo(t, router, e.hosted, "example.com/lapse/one", "v1.0.0")
		e.mustUploadTo(t, router, e.hosted, "example.com/lapse/one", "v1.1.0")
		e.mustUploadTo(t, router, e.hosted, "example.com/lapse/two", "v1.0.0")
		if rec := e.apiCall(router, http.MethodPut, "/shadow-overrides", tokenAdmin, map[string]string{"ecosystem": "go", "name": "example.com/lapse/old"}); rec.Code != http.StatusOK {
			t.Fatalf("override: %d", rec.Code)
		}

		e.ent.licensed.Store(false)

		rec := e.uploadTo(t, router, e.hosted, "example.com/lapse/three", "v1.0.0")
		requireStatus(t, rec, http.StatusForbidden)
		if msg := errMessage(t, rec); !strings.Contains(msg, "not licensed") {
			t.Fatalf("upload in a lapse: %s", msg)
		}
		if rec := e.reserveOn(router, e.hosted, "example.com/other", nil); rec.Code != http.StatusForbidden {
			t.Fatalf("reservation in a lapse: %d %s", rec.Code, rec.Body.String())
		}
		if rec := e.apiCall(router, http.MethodPatch, "/registries/"+e.hosted, tokenAdmin, map[string]any{"strict_mode": false}); rec.Code != http.StatusForbidden {
			t.Fatalf("strict mode change in a lapse: %d %s", rec.Code, rec.Body.String())
		}
		if rec := e.apiCall(router, http.MethodPut, "/shadow-overrides", tokenAdmin, map[string]string{"ecosystem": "go", "name": "example.com/lapse/new"}); rec.Code != http.StatusForbidden {
			t.Fatalf("override in a lapse: %d %s", rec.Code, rec.Body.String())
		}

		// Reading and the rest keep working.
		requireStatus(t, get(router, goPath(hostedSlug, "example.com/lapse/one/@v/list")), http.StatusOK)
		for _, step := range []struct {
			name, action string
			body         adminBody
		}{
			{"remove version", "remove", adminBody{"module": "example.com/lapse/one", "version": "v1.1.0"}},
			{"restore", "restore", adminBody{"module": "example.com/lapse/one", "version": "v1.1.0"}},
			{"remove module", "remove", adminBody{"module": "example.com/lapse/two"}},
			{"purge", "purge", adminBody{"module": "example.com/lapse/two"}},
		} {
			if rec := e.adminDo(step.action, tokenAdmin, step.body); rec.Code != http.StatusOK {
				t.Fatalf("%s in a lapse: %d %s", step.name, rec.Code, rec.Body.String())
			}
		}
		if code := e.release(router, "example.com/lapse/two", false); code != http.StatusNoContent {
			t.Fatalf("release in a lapse: %d", code)
		}
		removal := "/shadow-overrides?ecosystem=go&name=" + url.QueryEscape("example.com/lapse/old")
		if rec := e.apiCall(router, http.MethodDelete, removal, tokenAdmin, nil); rec.Code != http.StatusNoContent {
			t.Fatalf("override removal in a lapse: %d", rec.Code)
		}
	})
}

// Everything is per tenant: another tenant's administrator cannot touch the
// reservations or overrides, and a path in one tenant's ever-hosted record does
// not deny another tenant's mirrors (a reservation does, across the
// organisation).
func TestNamespace_IsPerTenant(t *testing.T) {
	namespaceCases(t, func(t *testing.T, e *env, router http.Handler) {
		e.mustUploadTo(t, router, e.hosted, "example.com/mine/lib", "v1.0.0")

		for _, call := range []struct{ method, path string }{
			{http.MethodGet, "/registries/" + e.hosted + "/reservations"},
			{http.MethodPut, "/shadow-overrides"},
			{http.MethodGet, "/shadow-overrides"},
			{http.MethodGet, "/ever-hosted"},
		} {
			rec := e.apiCall(router, call.method, call.path, tokenOther, map[string]string{"ecosystem": "go", "name": "example.com/mine/lib"})
			if rec.Code != http.StatusForbidden && rec.Code != http.StatusUnauthorized {
				t.Fatalf("%s %s as another tenant: %d, want 401 or 403", call.method, call.path, rec.Code)
			}
		}

		ctx := t.Context()
		if e.database == nil {
			if ok, _ := e.namespace.everHosted.Has(ctx, "t2", ecosystem.Go, "example.com/mine/lib"); ok {
				t.Fatal("another tenant sees the ever-hosted record")
			}
			if d, err := e.namespace.denier.MirrorDenied(ctx, "t2", ecosystem.Go, "example.com/mine/lib", registries.AddressingPath); err != nil || d.Denied {
				t.Fatalf("another tenant's mirror is denied the path: %+v %v", d, err)
			}
		}
		if d, err := e.namespace.denier.MirrorDenied(ctx, e.tenant, ecosystem.Go, "example.com/mine/lib", registries.AddressingPath); err != nil || !d.Denied {
			t.Fatalf("the tenant's own mirror is not denied the path: %+v %v", d, err)
		}
	})
}
