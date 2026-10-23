package mavenhosted_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/registries"
)

func (e *env) release(router http.Handler, ga string, confirm bool) int {
	path := "/ever-hosted?ecosystem=maven&name=" + ga
	if confirm {
		path += "&confirm=true"
	}
	return e.apiCall(router, http.MethodDelete, path, tokenAdmin, nil).Code
}

// Releasing an ever-hosted artifact needs it purged in every hosted registry
// (or an explicit confirmation), is audited, and makes the mirror serve the
// public artifact again; a reservation that still covers its group keeps it
// denied.
func TestEverHosted_ReleaseUsesThePurgeChecker(t *testing.T) {
	namespaceCases(t, func(t *testing.T, e *env, router http.Handler) {
		mustDeploy(t, router, hostedSlug, "com.ghost", "pkg", "1.0.0")
		e.upstream.setPublic("com.ghost:pkg")
		if rec := e.mirrorMetadata(router, "com.ghost", "pkg"); rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "reserved") {
			t.Fatalf("mirror after the deploy: %d %s", rec.Code, rec.Body.String())
		}

		// A live version holds the name.
		if code := e.release(router, "com.ghost:pkg", false); code != http.StatusConflict {
			t.Fatalf("release with a live version: %d, want 409", code)
		}
		base := "/api/v1/tenants/" + e.tenant + "/registries/" + e.hosted + "/maven-packages/com.ghost/pkg/1.0.0"
		requireStatus(t, adminRequest(router, http.MethodDelete, base, tokenAdmin), http.StatusNoContent)
		// Removed content is restorable, so it still holds the name.
		if code := e.release(router, "com.ghost:pkg", false); code != http.StatusConflict {
			t.Fatalf("release with removed content: %d, want 409", code)
		}
		requireStatus(t, adminRequest(router, http.MethodPost, base+":purge", tokenAdmin), http.StatusOK)
		if code := e.release(router, "com.ghost:pkg", false); code != http.StatusNoContent {
			t.Fatalf("release after the purge: %d, want 204", code)
		}
		if everHostedHas(t, e, "com.ghost:pkg") {
			t.Fatal("the name is still recorded")
		}
		events := e.auditEvents(audit.ActionEverHostedRelease)
		if len(events) != 1 || !strings.Contains(events[0].Detail, "all_versions_purged=true") {
			t.Fatalf("release audit = %+v", events)
		}
		if rec := e.mirrorMetadata(router, "com.ghost", "pkg"); rec.Code != http.StatusOK {
			t.Fatalf("mirror after the release: %d, want the public artifact again", rec.Code)
		}

		// With a live version anywhere, only a confirmation releases.
		mustDeploy(t, router, hostedSlug, "com.stubborn", "pkg", "1.0.0")
		if code := e.release(router, "com.stubborn:pkg", true); code != http.StatusNoContent {
			t.Fatalf("confirmed release: %d", code)
		}
		if ev := e.auditEvents(audit.ActionEverHostedRelease); len(ev) != 2 || !strings.Contains(ev[1].Detail, "confirmed=true") {
			t.Fatalf("confirmed release audit = %+v", ev)
		}

		// A reservation covering the group keeps the mirrors refusing it.
		mustDeploy(t, router, hostedSlug, "com.held", "pkg", "1.0.0")
		mustReserve(t, e, router, e.hosted, "com.held")
		if code := e.release(router, "com.held:pkg", true); code != http.StatusNoContent {
			t.Fatalf("release of a reserved artifact: %d", code)
		}
		e.upstream.setPublic("com.held:pkg")
		if rec := e.mirrorMetadata(router, "com.held", "pkg"); rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "reserved") {
			t.Fatalf("mirror for a still-reserved group: %d %s, want the denial", rec.Code, rec.Body.String())
		}
	})
}

// A lapsed license blocks adding a reservation, changing strict mode,
// recording an override and deploying; removal, restore, purge, ever-hosted
// release and override removal keep working.
func TestLicenseLapse_BlocksNamespaceWritesButNotRemovalOrRelease(t *testing.T) {
	namespaceCases(t, func(t *testing.T, e *env, router http.Handler) {
		e.setStrict(t, e.hosted, true)
		mustReserve(t, e, router, e.hosted, "com.lapse")
		mustDeploy(t, router, hostedSlug, "com.lapse", "one", "1.0.0")
		mustDeploy(t, router, hostedSlug, "com.lapse", "one", "1.1.0")
		mustDeploy(t, router, hostedSlug, "com.lapse", "two", "1.0.0")
		if rec := e.setOverride(router, tokenAdmin, "com.lapse:old"); rec.Code != http.StatusOK {
			t.Fatalf("override: %d", rec.Code)
		}

		e.ent.licensed.Store(false)

		if body := requireText(t, deployTo(router, hostedSlug, "com.lapse", "three", "1.0.0"), http.StatusForbidden); !strings.Contains(body, "not licensed") {
			t.Fatalf("deploy in a lapse: %s", body)
		}
		if rec := e.reserveOn(router, e.hosted, "com.other", nil); rec.Code != http.StatusForbidden {
			t.Fatalf("reservation in a lapse: %d %s", rec.Code, rec.Body.String())
		}
		if rec := e.apiCall(router, http.MethodPatch, "/registries/"+e.hosted, tokenAdmin, map[string]any{"strict_mode": false}); rec.Code != http.StatusForbidden {
			t.Fatalf("strict mode change in a lapse: %d %s", rec.Code, rec.Body.String())
		}
		if rec := e.setOverride(router, tokenAdmin, "com.lapse:new"); rec.Code != http.StatusForbidden {
			t.Fatalf("override in a lapse: %d %s", rec.Code, rec.Body.String())
		}

		// Reading and the rest keep working.
		requireStatus(t, get(router, hostedURL+"/"+layoutDir("com.lapse", "one")+"maven-metadata.xml"), http.StatusOK)
		pkg := "/api/v1/tenants/" + e.tenant + "/registries/" + e.hosted + "/maven-packages/com.lapse/"
		for _, step := range []struct {
			name string
			do   func() *httptest.ResponseRecorder
		}{
			{"remove", func() *httptest.ResponseRecorder {
				return adminRequest(router, http.MethodDelete, pkg+"one/1.1.0", tokenAdmin)
			}},
			{"restore", func() *httptest.ResponseRecorder {
				return adminRequest(router, http.MethodPost, pkg+"one/1.1.0:restore", tokenAdmin)
			}},
			{"remove again", func() *httptest.ResponseRecorder {
				return adminRequest(router, http.MethodDelete, pkg+"two/1.0.0", tokenAdmin)
			}},
			{"purge", func() *httptest.ResponseRecorder {
				return adminRequest(router, http.MethodPost, pkg+"two/1.0.0:purge", tokenAdmin)
			}},
		} {
			if rec := step.do(); rec.Code != http.StatusOK && rec.Code != http.StatusNoContent {
				t.Fatalf("%s in a lapse: %d %s", step.name, rec.Code, rec.Body.String())
			}
		}
		if code := e.release(router, "com.lapse:two", false); code != http.StatusNoContent {
			t.Fatalf("release in a lapse: %d", code)
		}
		if rec := e.apiCall(router, http.MethodDelete, "/shadow-overrides?ecosystem=maven&name=com.lapse:old", tokenAdmin, nil); rec.Code != http.StatusNoContent {
			t.Fatalf("override removal in a lapse: %d", rec.Code)
		}
	})
}

// Everything is per tenant: another tenant's administrator cannot touch the
// reservations or overrides, and a name in one tenant's ever-hosted record does
// not deny another tenant's mirrors.
func TestNamespace_IsPerTenant(t *testing.T) {
	namespaceCases(t, func(t *testing.T, e *env, router http.Handler) {
		mustDeploy(t, router, hostedSlug, "com.mine", "pkg", "1.0.0")

		for _, call := range []struct{ method, path string }{
			{http.MethodGet, "/registries/" + e.hosted + "/reservations"},
			{http.MethodPut, "/shadow-overrides"},
			{http.MethodGet, "/shadow-overrides"},
			{http.MethodGet, "/ever-hosted"},
		} {
			rec := e.apiCall(router, call.method, call.path, tokenOther, map[string]string{"ecosystem": "maven", "name": "com.mine:pkg"})
			if rec.Code != http.StatusForbidden && rec.Code != http.StatusUnauthorized {
				t.Fatalf("%s %s as another tenant: %d, want 401 or 403", call.method, call.path, rec.Code)
			}
		}

		ctx := t.Context()
		if e.database == nil {
			if ok, _ := e.namespace.everHosted.Has(ctx, "t2", ecosystem.Maven, "com.mine:pkg"); ok {
				t.Fatal("another tenant sees the ever-hosted record")
			}
			if d, err := e.namespace.denier.MirrorDenied(ctx, "t2", ecosystem.Maven, "com.mine:pkg", registries.AddressingPath); err != nil || d.Denied {
				t.Fatalf("another tenant's mirror is denied %q: %+v %v", "com.mine:pkg", d, err)
			}
		}
		d, err := e.namespace.denier.MirrorDenied(ctx, e.tenant, ecosystem.Maven, "com.mine:pkg", registries.AddressingPath)
		if err != nil || !d.Denied || d.Status != http.StatusForbidden {
			t.Fatalf("the tenant's own mirror is not denied %q with a 403: %+v %v", "com.mine:pkg", d, err)
		}
	})
}
