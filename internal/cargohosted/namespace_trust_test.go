package cargohosted_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/registries"
)

func (e *env) release(router http.Handler, name string, confirm bool) int {
	path := "/ever-hosted?ecosystem=cargo&name=" + name
	if confirm {
		path += "&confirm=true"
	}
	return e.apiCall(router, http.MethodDelete, path, tokenAdmin, nil).Code
}

// Releasing an ever-hosted name needs the crate purged in every hosted
// registry (or an explicit confirmation), is audited, and makes the mirror
// serve the public crate again; a reservation that still covers the name keeps
// it denied.
func TestEverHosted_ReleaseUsesThePurgeChecker(t *testing.T) {
	namespaceCases(t, func(t *testing.T, e *env, router http.Handler) {
		mustPublishTo(t, router, hostedSlug, "ghost", "1.0.0")
		e.upstream.setPublic("ghost")
		if rec := e.mirrorIndex(router, "ghost"); rec.Code != http.StatusForbidden {
			t.Fatalf("mirror after the publish: %d", rec.Code)
		}

		// A live version holds the name.
		if code := e.release(router, "ghost", false); code != http.StatusConflict {
			t.Fatalf("release with a live version: %d, want 409", code)
		}
		e.mustAdmin(t, http.StatusOK, http.MethodDelete, e.crateURL("ghost"), tokenAdmin)
		// Removed content is restorable, so it still holds the name.
		if code := e.release(router, "ghost", false); code != http.StatusConflict {
			t.Fatalf("release with removed content: %d, want 409", code)
		}
		e.mustAdmin(t, http.StatusOK, http.MethodPost, e.crateURL("ghost", "purge"), tokenAdmin)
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
		if rec := e.mirrorIndex(router, "ghost"); rec.Code != http.StatusOK {
			t.Fatalf("mirror after the release: %d, want the public crate again", rec.Code)
		}

		// With a live version anywhere, only a confirmation releases.
		mustPublishTo(t, router, hostedSlug, "stubborn", "1.0.0")
		if code := e.release(router, "stubborn", true); code != http.StatusNoContent {
			t.Fatalf("confirmed release: %d", code)
		}
		if ev := e.auditEvents(audit.ActionEverHostedRelease); len(ev) != 2 || !strings.Contains(ev[1].Detail, "confirmed=true") {
			t.Fatalf("confirmed release audit = %+v", ev)
		}

		// A reservation covering the name keeps the mirrors refusing it.
		mustPublishTo(t, router, hostedSlug, "held", "1.0.0")
		mustReserve(t, e, router, e.hosted, "held")
		if code := e.release(router, "held", true); code != http.StatusNoContent {
			t.Fatalf("release of a reserved name: %d", code)
		}
		e.upstream.setPublic("held")
		if rec := e.mirrorIndex(router, "held"); rec.Code != http.StatusForbidden {
			t.Fatalf("mirror for a still-reserved name: %d, want 403", rec.Code)
		}
	})
}

// A lapsed license blocks adding a reservation, changing strict mode,
// recording an override and publishing; removal, restore, purge, yank and
// unyank, ever-hosted release and override removal keep working.
func TestLicenseLapse_BlocksNamespaceWritesButNotRemovalOrRelease(t *testing.T) {
	namespaceCases(t, func(t *testing.T, e *env, router http.Handler) {
		e.setStrict(t, e.hosted, true)
		mustReserve(t, e, router, e.hosted, "lapse-*")
		mustPublishTo(t, router, hostedSlug, "lapse-one", "1.0.0")
		mustPublishTo(t, router, hostedSlug, "lapse-one", "1.1.0")
		mustPublishTo(t, router, hostedSlug, "lapse-two", "1.0.0")
		if rec := e.apiCall(router, http.MethodPut, "/shadow-overrides", tokenAdmin, map[string]string{"ecosystem": "cargo", "name": "lapse-old"}); rec.Code != http.StatusOK {
			t.Fatalf("override: %d", rec.Code)
		}

		e.ent.licensed.Store(false)

		if detail := requireCargoError(t, publishTo(t, router, hostedSlug, "lapse-three", "1.0.0"), http.StatusForbidden); !strings.Contains(detail, "not licensed") {
			t.Fatalf("publish in a lapse: %s", detail)
		}
		if rec := e.reserveOn(router, e.hosted, "other-name", nil); rec.Code != http.StatusForbidden {
			t.Fatalf("reservation in a lapse: %d %s", rec.Code, rec.Body.String())
		}
		if rec := e.apiCall(router, http.MethodPatch, "/registries/"+e.hosted, tokenAdmin, map[string]any{"strict_mode": false}); rec.Code != http.StatusForbidden {
			t.Fatalf("strict mode change in a lapse: %d %s", rec.Code, rec.Body.String())
		}
		if rec := e.apiCall(router, http.MethodPut, "/shadow-overrides", tokenAdmin, map[string]string{"ecosystem": "cargo", "name": "lapse-new"}); rec.Code != http.StatusForbidden {
			t.Fatalf("override in a lapse: %d %s", rec.Code, rec.Body.String())
		}

		// Reading and the rest keep working.
		requireStatus(t, get(router, indexPath("lapse-one"), "kurra_test"), http.StatusOK)
		yank := hostedURL + "/api/v1/crates/lapse-one/1.0.0/"
		for _, step := range []struct {
			name string
			do   func() *httptest.ResponseRecorder
		}{
			{"yank", func() *httptest.ResponseRecorder {
				return doCargoRequest(router, http.MethodDelete, yank+"yank", tokenAdmin, nil)
			}},
			{"unyank", func() *httptest.ResponseRecorder {
				return doCargoRequest(router, http.MethodPut, yank+"unyank", tokenAdmin, nil)
			}},
			{"remove", func() *httptest.ResponseRecorder {
				return e.adminDo(http.MethodDelete, e.crateURL("lapse-one", "1.0.0"), tokenAdmin)
			}},
			{"restore", func() *httptest.ResponseRecorder {
				return e.adminDo(http.MethodPost, e.crateURL("lapse-one", "1.0.0", "restore"), tokenAdmin)
			}},
			{"remove crate", func() *httptest.ResponseRecorder {
				return e.adminDo(http.MethodDelete, e.crateURL("lapse-two"), tokenAdmin)
			}},
			{"purge", func() *httptest.ResponseRecorder {
				return e.adminDo(http.MethodPost, e.crateURL("lapse-two", "purge"), tokenAdmin)
			}},
		} {
			if rec := step.do(); rec.Code != http.StatusOK {
				t.Fatalf("%s in a lapse: %d %s", step.name, rec.Code, rec.Body.String())
			}
		}
		if code := e.release(router, "lapse-two", false); code != http.StatusNoContent {
			t.Fatalf("release in a lapse: %d", code)
		}
		if rec := e.apiCall(router, http.MethodDelete, "/shadow-overrides?ecosystem=cargo&name=lapse-old", tokenAdmin, nil); rec.Code != http.StatusNoContent {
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
		mustPublishTo(t, router, hostedSlug, "mine", "1.0.0")

		for _, call := range []struct{ method, path string }{
			{http.MethodGet, "/registries/" + e.hosted + "/reservations"},
			{http.MethodPut, "/shadow-overrides"},
			{http.MethodGet, "/shadow-overrides"},
			{http.MethodGet, "/ever-hosted"},
		} {
			rec := e.apiCall(router, call.method, call.path, tokenOther, map[string]string{"ecosystem": "cargo", "name": "mine"})
			if rec.Code != http.StatusForbidden && rec.Code != http.StatusUnauthorized {
				t.Fatalf("%s %s as another tenant: %d, want 401 or 403", call.method, call.path, rec.Code)
			}
		}

		ctx := t.Context()
		if e.database == nil {
			if ok, _ := e.namespace.everHosted.Has(ctx, "t2", ecosystem.Cargo, "mine"); ok {
				t.Fatal("another tenant sees the ever-hosted record")
			}
			if d, err := e.namespace.denier.MirrorDenied(ctx, "t2", ecosystem.Cargo, "mine", registries.AddressingPath); err != nil || d.Denied {
				t.Fatalf("another tenant's mirror is denied %q: %+v %v", "mine", d, err)
			}
		}
		if d, err := e.namespace.denier.MirrorDenied(ctx, e.tenant, ecosystem.Cargo, "mine", registries.AddressingPath); err != nil || !d.Denied {
			t.Fatalf("the tenant's own mirror is not denied %q: %+v %v", "mine", d, err)
		}
	})
}
