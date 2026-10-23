package pypihosted_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/registries"
)

func (e *env) release(router http.Handler, name string, confirm bool) int {
	path := "/ever-hosted?ecosystem=pypi&name=" + name
	if confirm {
		path += "&confirm=true"
	}
	return e.apiCall(router, http.MethodDelete, path, tokenAdmin, nil).Code
}

// Releasing an ever-hosted name needs the project purged in every hosted
// registry (or an explicit confirmation), is audited, and makes the mirror
// serve the public project again; a reservation that still covers the name
// keeps it denied.
func TestEverHosted_ReleaseUsesThePurgeChecker(t *testing.T) {
	namespaceCases(t, func(t *testing.T, e *env, router http.Handler) {
		mustUploadTo(t, router, hostedSlug, "ghost", "1.0.0")
		e.upstream.setPublic("ghost")
		if rec := e.mirrorGet(router, "/simple/ghost/"); rec.Code != http.StatusForbidden {
			t.Fatalf("mirror after the upload: %d", rec.Code)
		}

		// A live release holds the name.
		if code := e.release(router, "ghost", false); code != http.StatusConflict {
			t.Fatalf("release with a live release: %d, want 409", code)
		}
		if rec := e.adminDo(http.MethodDelete, e.pkgURL("ghost"), tokenAdmin); rec.Code != http.StatusNoContent {
			t.Fatalf("remove: %d %s", rec.Code, rec.Body.String())
		}
		// Removed content is restorable, so it still holds the name.
		if code := e.release(router, "ghost", false); code != http.StatusConflict {
			t.Fatalf("release with removed content: %d, want 409", code)
		}
		if rec := e.adminDo(http.MethodPost, e.pkgURL("ghost", "purge"), tokenAdmin); rec.Code != http.StatusOK {
			t.Fatalf("purge: %d %s", rec.Code, rec.Body.String())
		}
		if code := e.release(router, "Ghost", false); code != http.StatusNoContent {
			t.Fatalf("release after the purge: %d, want 204", code)
		}
		if everHostedHas(t, e, "ghost") {
			t.Fatal("the name is still recorded")
		}
		events := e.auditEvents(audit.ActionEverHostedRelease)
		if len(events) != 1 || !strings.Contains(events[0].Detail, "all_versions_purged=true") {
			t.Fatalf("release audit = %+v", events)
		}
		if rec := e.mirrorGet(router, "/simple/ghost/"); rec.Code != http.StatusOK {
			t.Fatalf("mirror after the release: %d, want the public project again", rec.Code)
		}

		// With a live release anywhere, only a confirmation releases.
		mustUploadTo(t, router, hostedSlug, "stubborn", "1.0.0")
		if code := e.release(router, "stubborn", true); code != http.StatusNoContent {
			t.Fatalf("confirmed release: %d", code)
		}
		if ev := e.auditEvents(audit.ActionEverHostedRelease); len(ev) != 2 || !strings.Contains(ev[1].Detail, "confirmed=true") {
			t.Fatalf("confirmed release audit = %+v", ev)
		}

		// A reservation covering the name keeps the mirrors refusing it.
		mustUploadTo(t, router, hostedSlug, "held", "1.0.0")
		mustReserve(t, e, router, e.hosted, "held")
		if code := e.release(router, "held", true); code != http.StatusNoContent {
			t.Fatalf("release of a reserved name: %d", code)
		}
		if rec := e.mirrorGet(router, "/simple/held/"); rec.Code != http.StatusForbidden {
			t.Fatalf("mirror for a still-reserved name: %d, want 403", rec.Code)
		}
	})
}

// A lapsed license blocks adding a reservation, changing strict mode,
// recording an override and uploading; removal, restore, purge, yank and
// unyank, ever-hosted release and override removal keep working.
func TestLicenseLapse_BlocksNamespaceWritesButNotRemovalOrRelease(t *testing.T) {
	namespaceCases(t, func(t *testing.T, e *env, router http.Handler) {
		e.setStrict(t, e.hosted, true)
		mustReserve(t, e, router, e.hosted, "lapse-*")
		mustUploadTo(t, router, hostedSlug, "lapse-one", "1.0.0")
		mustUploadTo(t, router, hostedSlug, "lapse-one", "1.1.0")
		mustUploadTo(t, router, hostedSlug, "lapse-two", "1.0.0")
		if rec := e.apiCall(router, http.MethodPut, "/shadow-overrides", tokenAdmin, map[string]string{"ecosystem": "pypi", "name": "lapse-old"}); rec.Code != http.StatusOK {
			t.Fatalf("override: %d", rec.Code)
		}

		e.ent.licensed = false

		if rec := uploadTo(router, t, hostedSlug, "lapse-three", "1.0.0"); rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "not licensed") {
			t.Fatalf("upload in a lapse: %d %s", rec.Code, rec.Body.String())
		}
		if rec := e.reserveOn(router, e.hosted, "other-name", nil); rec.Code != http.StatusForbidden {
			t.Fatalf("reservation in a lapse: %d %s", rec.Code, rec.Body.String())
		}
		if rec := e.apiCall(router, http.MethodPatch, "/registries/"+e.hosted, tokenAdmin, map[string]any{"strict_mode": false}); rec.Code != http.StatusForbidden {
			t.Fatalf("strict mode change in a lapse: %d %s", rec.Code, rec.Body.String())
		}
		if rec := e.apiCall(router, http.MethodPut, "/shadow-overrides", tokenAdmin, map[string]string{"ecosystem": "pypi", "name": "lapse-new"}); rec.Code != http.StatusForbidden {
			t.Fatalf("override in a lapse: %d %s", rec.Code, rec.Body.String())
		}

		// Reading and the rest keep working.
		if rec := get(router, "/pypi/main/simple/lapse-one/", "kurra_test"); rec.Code != http.StatusOK {
			t.Fatalf("read in a lapse: %d", rec.Code)
		}
		for _, step := range []struct {
			method, path string
			want         int
		}{
			{http.MethodPost, e.pkgURL("lapse-one", "1.0.0", "yank"), http.StatusOK},
			{http.MethodPost, e.pkgURL("lapse-one", "1.0.0", "unyank"), http.StatusOK},
			{http.MethodDelete, e.pkgURL("lapse-one", "1.0.0"), http.StatusNoContent},
			{http.MethodPost, e.pkgURL("lapse-one", "1.0.0", "restore"), http.StatusOK},
			{http.MethodDelete, e.pkgURL("lapse-two"), http.StatusNoContent},
			{http.MethodPost, e.pkgURL("lapse-two", "purge"), http.StatusOK},
		} {
			if rec := e.adminDo(step.method, step.path, tokenAdmin); rec.Code != step.want {
				t.Fatalf("%s %s in a lapse: %d %s, want %d", step.method, step.path, rec.Code, rec.Body.String(), step.want)
			}
		}
		if code := e.release(router, "lapse-two", false); code != http.StatusNoContent {
			t.Fatalf("release in a lapse: %d", code)
		}
		if rec := e.apiCall(router, http.MethodDelete, "/shadow-overrides?ecosystem=pypi&name=lapse-old", tokenAdmin, nil); rec.Code != http.StatusNoContent {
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
		mustUploadTo(t, router, hostedSlug, "mine", "1.0.0")

		for _, call := range []struct{ method, path string }{
			{http.MethodGet, "/registries/" + e.hosted + "/reservations"},
			{http.MethodPut, "/shadow-overrides"},
			{http.MethodGet, "/shadow-overrides"},
			{http.MethodGet, "/ever-hosted"},
		} {
			rec := e.apiCall(router, call.method, call.path, tokenOther, map[string]string{"ecosystem": "pypi", "name": "mine"})
			if rec.Code != http.StatusForbidden && rec.Code != http.StatusUnauthorized {
				t.Fatalf("%s %s as another tenant: %d, want 401 or 403", call.method, call.path, rec.Code)
			}
		}

		ctx := t.Context()
		if e.database == nil {
			if ok, _ := e.namespace.everHosted.Has(ctx, "t2", ecosystem.PyPI, "mine"); ok {
				t.Fatal("another tenant sees the ever-hosted record")
			}
			if d, err := e.namespace.denier.MirrorDenied(ctx, "t2", ecosystem.PyPI, "mine", registries.AddressingPath); err != nil || d.Denied {
				t.Fatalf("another tenant's mirror is denied %q: %+v %v", "mine", d, err)
			}
		}
		if d, err := e.namespace.denier.MirrorDenied(ctx, e.tenant, ecosystem.PyPI, "mine", registries.AddressingPath); err != nil || !d.Denied {
			t.Fatalf("the tenant's own mirror is not denied %q: %+v %v", "mine", d, err)
		}
	})
}
