package nugethosted_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/registries"
)

func (e *env) release(router http.Handler, id string, confirm bool) int {
	path := "/ever-hosted?ecosystem=nuget&name=" + id
	if confirm {
		path += "&confirm=true"
	}
	return e.apiCall(router, http.MethodDelete, path, tokenAdmin, nil).Code
}

// Releasing an ever-hosted id needs the package purged in every hosted
// registry (or an explicit confirmation), is audited, and makes the mirror
// serve the public package again; a reservation that still covers the id
// keeps it denied.
func TestEverHosted_ReleaseUsesThePurgeChecker(t *testing.T) {
	namespaceCases(t, func(t *testing.T, e *env, router http.Handler) {
		mustPushID(t, router, hostedSlug, "Ghost.Pkg", "1.0.0")
		e.upstream.setPublic("ghost.pkg")
		if rec := e.mirrorVersions(router, "ghost.pkg"); rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), "reserved") {
			t.Fatalf("mirror after the push: %d %s", rec.Code, rec.Body.String())
		}

		// A live version holds the id.
		if code := e.release(router, "ghost.pkg", false); code != http.StatusConflict {
			t.Fatalf("release with a live version: %d, want 409", code)
		}
		e.mustAdmin(t, http.StatusOK, "remove", tokenAdmin, adminBody{"package": "Ghost.Pkg"})
		// Removed content is restorable, so it still holds the id.
		if code := e.release(router, "ghost.pkg", false); code != http.StatusConflict {
			t.Fatalf("release with removed content: %d, want 409", code)
		}
		e.mustAdmin(t, http.StatusOK, "purge", tokenAdmin, adminBody{"package": "Ghost.Pkg"})
		if code := e.release(router, "Ghost.Pkg", false); code != http.StatusNoContent {
			t.Fatalf("release after the purge: %d, want 204", code)
		}
		if everHostedHas(t, e, "ghost.pkg") {
			t.Fatal("the id is still recorded")
		}
		events := e.auditEvents(audit.ActionEverHostedRelease)
		if len(events) != 1 || !strings.Contains(events[0].Detail, "all_versions_purged=true") {
			t.Fatalf("release audit = %+v", events)
		}
		if rec := e.mirrorVersions(router, "ghost.pkg"); rec.Code != http.StatusOK {
			t.Fatalf("mirror after the release: %d, want the public package again", rec.Code)
		}

		// With a live version anywhere, only a confirmation releases.
		mustPushID(t, router, hostedSlug, "Stubborn.Pkg", "1.0.0")
		if code := e.release(router, "stubborn.pkg", true); code != http.StatusNoContent {
			t.Fatalf("confirmed release: %d", code)
		}
		if ev := e.auditEvents(audit.ActionEverHostedRelease); len(ev) != 2 || !strings.Contains(ev[1].Detail, "confirmed=true") {
			t.Fatalf("confirmed release audit = %+v", ev)
		}

		// A reservation covering the id keeps the mirrors refusing it.
		mustPushID(t, router, hostedSlug, "Held.Pkg", "1.0.0")
		mustReserve(t, e, router, e.hosted, "Held")
		if code := e.release(router, "held.pkg", true); code != http.StatusNoContent {
			t.Fatalf("release of a reserved id: %d", code)
		}
		e.upstream.setPublic("held.pkg")
		if rec := e.mirrorVersions(router, "held.pkg"); rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), "reserved") {
			t.Fatalf("mirror for a still-reserved id: %d %s, want the denial", rec.Code, rec.Body.String())
		}
	})
}

// A lapsed license blocks adding a reservation, changing strict mode,
// recording an override and pushing; unlist, removal, restore, purge,
// ever-hosted release and override removal keep working.
func TestLicenseLapse_BlocksNamespaceWritesButNotRemovalOrRelease(t *testing.T) {
	namespaceCases(t, func(t *testing.T, e *env, router http.Handler) {
		e.setStrict(t, e.hosted, true)
		mustReserve(t, e, router, e.hosted, "Lapse")
		mustPushID(t, router, hostedSlug, "Lapse.One", "1.0.0")
		mustPushID(t, router, hostedSlug, "Lapse.One", "1.1.0")
		mustPushID(t, router, hostedSlug, "Lapse.One", "1.2.0")
		mustPushID(t, router, hostedSlug, "Lapse.Two", "1.0.0")
		if rec := e.apiCall(router, http.MethodPut, "/shadow-overrides", tokenAdmin, map[string]string{"ecosystem": "nuget", "name": "Lapse.Old"}); rec.Code != http.StatusOK {
			t.Fatalf("override: %d", rec.Code)
		}

		e.ent.licensed.Store(false)

		if body := requireText(t, pushTo(t, router, hostedSlug, "Lapse.Three", "1.0.0"), http.StatusForbidden); !strings.Contains(body, "not licensed") {
			t.Fatalf("push in a lapse: %s", body)
		}
		if rec := e.reserveOn(router, e.hosted, "Other.Name", nil); rec.Code != http.StatusForbidden {
			t.Fatalf("reservation in a lapse: %d %s", rec.Code, rec.Body.String())
		}
		if rec := e.apiCall(router, http.MethodPatch, "/registries/"+e.hosted, tokenAdmin, map[string]any{"strict_mode": false}); rec.Code != http.StatusForbidden {
			t.Fatalf("strict mode change in a lapse: %d %s", rec.Code, rec.Body.String())
		}
		if rec := e.apiCall(router, http.MethodPut, "/shadow-overrides", tokenAdmin, map[string]string{"ecosystem": "nuget", "name": "Lapse.New"}); rec.Code != http.StatusForbidden {
			t.Fatalf("override in a lapse: %d %s", rec.Code, rec.Body.String())
		}

		// Reading and the rest keep working.
		requireStatus(t, get(router, hostedURL+"/v3-flatcontainer/lapse.one/index.json"), http.StatusOK)
		for _, step := range []struct {
			name string
			do   func() *httptest.ResponseRecorder
		}{
			{"unlist", func() *httptest.ResponseRecorder {
				return request(router, http.MethodDelete, hostedURL+"/v3/push/Lapse.One/1.0.0", tokenAdmin, nil, nil)
			}},
			{"remove", func() *httptest.ResponseRecorder {
				return e.adminCall("remove", tokenAdmin, adminBody{"package": "Lapse.One", "version": "1.1.0"})
			}},
			{"restore", func() *httptest.ResponseRecorder {
				return e.adminCall("restore", tokenAdmin, adminBody{"package": "Lapse.One", "version": "1.1.0"})
			}},
			{"remove package", func() *httptest.ResponseRecorder {
				return e.adminCall("remove", tokenAdmin, adminBody{"package": "Lapse.Two"})
			}},
			{"purge", func() *httptest.ResponseRecorder {
				return e.adminCall("purge", tokenAdmin, adminBody{"package": "Lapse.Two"})
			}},
		} {
			if rec := step.do(); rec.Code != http.StatusOK && rec.Code != http.StatusNoContent {
				t.Fatalf("%s in a lapse: %d %s", step.name, rec.Code, rec.Body.String())
			}
		}
		if code := e.release(router, "lapse.two", false); code != http.StatusNoContent {
			t.Fatalf("release in a lapse: %d", code)
		}
		if rec := e.apiCall(router, http.MethodDelete, "/shadow-overrides?ecosystem=nuget&name=lapse.old", tokenAdmin, nil); rec.Code != http.StatusNoContent {
			t.Fatalf("override removal in a lapse: %d", rec.Code)
		}
	})
}

// Everything is per tenant: another tenant's administrator cannot touch the
// reservations or overrides, and an id in one tenant's ever-hosted record does
// not deny another tenant's mirrors (a reservation does, across the
// organisation).
func TestNamespace_IsPerTenant(t *testing.T) {
	namespaceCases(t, func(t *testing.T, e *env, router http.Handler) {
		mustPushID(t, router, hostedSlug, "Mine.Pkg", "1.0.0")

		for _, call := range []struct{ method, path string }{
			{http.MethodGet, "/registries/" + e.hosted + "/reservations"},
			{http.MethodPut, "/shadow-overrides"},
			{http.MethodGet, "/shadow-overrides"},
			{http.MethodGet, "/ever-hosted"},
		} {
			rec := e.apiCall(router, call.method, call.path, tokenOther, map[string]string{"ecosystem": "nuget", "name": "mine.pkg"})
			if rec.Code != http.StatusForbidden && rec.Code != http.StatusUnauthorized {
				t.Fatalf("%s %s as another tenant: %d, want 401 or 403", call.method, call.path, rec.Code)
			}
		}

		ctx := t.Context()
		if e.database == nil {
			if ok, _ := e.namespace.everHosted.Has(ctx, "t2", ecosystem.NuGet, "mine.pkg"); ok {
				t.Fatal("another tenant sees the ever-hosted record")
			}
			if d, err := e.namespace.denier.MirrorDenied(ctx, "t2", ecosystem.NuGet, "mine.pkg", registries.AddressingPath); err != nil || d.Denied {
				t.Fatalf("another tenant's mirror is denied %q: %+v %v", "mine.pkg", d, err)
			}
		}
		d, err := e.namespace.denier.MirrorDenied(ctx, e.tenant, ecosystem.NuGet, "mine.pkg", registries.AddressingPath)
		if err != nil || !d.Denied || d.Status != http.StatusNotFound {
			t.Fatalf("the tenant's own mirror is not denied %q with a 404: %+v %v", "mine.pkg", d, err)
		}
	})
}
