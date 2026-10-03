package terraformhosted_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/registries"
)

// Releasing an ever-hosted module needs it purged in every hosted registry (or
// an explicit confirmation), and is audited; the purge question covers modules
// and providers. A reservation that still covers the namespace keeps the
// mirrors refusing it.
func TestEverHosted_ReleaseUsesThePurgeChecker(t *testing.T) {
	namespaceCases(t, func(t *testing.T, e *env) {
		s := newSigner(t, "release")
		e.registerKey(t, e.hosted.ID, s)
		e.mustUploadModule(t, "ghost", "pkg", "aws", "1.0.0", moduleArchive(t, "a"))

		// A live version holds the name.
		if code := e.release("ghost/pkg/aws", false); code != http.StatusConflict {
			t.Fatalf("release with a live version: %d, want 409", code)
		}
		body := adminBody{"namespace": "ghost", "name": "pkg", "system": "aws", "version": "1.0.0"}
		requireStatus(t, e.adminCallAt(e.adminPath(e.hosted.ID, "terraform-modules", "remove"), tokenAdmin, body), http.StatusOK)
		// Removed content is restorable, so it still holds the name.
		if code := e.release("ghost/pkg/aws", false); code != http.StatusConflict {
			t.Fatalf("release with removed content: %d, want 409", code)
		}
		requireStatus(t, e.adminCallAt(e.adminPath(e.hosted.ID, "terraform-modules", "purge"), tokenAdmin, body), http.StatusOK)
		if code := e.release("ghost/pkg/aws", false); code != http.StatusNoContent {
			t.Fatalf("release after the purge: %d, want 204", code)
		}
		if e.everHostedHas(t, "ghost/pkg/aws") {
			t.Fatal("the name is still recorded")
		}
		events := e.auditEvents(audit.ActionEverHostedRelease)
		if len(events) != 1 || !strings.Contains(events[0].Detail, "all_versions_purged=true") {
			t.Fatalf("release audit = %+v", events)
		}

		// A provider is a different name: its own versions decide.
		e.mustUploadProvider(t, "ghost", newRelease(t, s, "random", "1.0.0", "linux_amd64"), "5.0")
		if code := e.release("ghost/random", false); code != http.StatusConflict {
			t.Fatalf("release of a live provider: %d, want 409", code)
		}
		// With a live version anywhere, only a confirmation releases.
		if code := e.release("ghost/random", true); code != http.StatusNoContent {
			t.Fatalf("confirmed release: %d", code)
		}
		if ev := e.auditEvents(audit.ActionEverHostedRelease); len(ev) != 2 || !strings.Contains(ev[1].Detail, "confirmed=true") {
			t.Fatalf("confirmed release audit = %+v", ev)
		}

		// A reservation covering the namespace keeps the mirrors refusing it,
		// released or not.
		e.mustUploadModule(t, "held", "pkg", "aws", "1.0.0", moduleArchive(t, "b"))
		e.mustReserve(t, e.hosted.ID, "held")
		if code := e.release("held/pkg/aws", true); code != http.StatusNoContent {
			t.Fatalf("release of a reserved name: %d", code)
		}
		if rec := e.mirrorGet(versionsPath("held", "pkg", "aws")); rec.Code != http.StatusForbidden {
			t.Fatalf("mirror for a still-reserved namespace: %s, want the denial", describe(rec))
		}
	})
}

// A lapsed license blocks uploading, adding a reservation, changing strict mode
// and recording an override; reading, removal, restore, purge, ever-hosted
// release and override removal keep working.
func TestLicenseLapse_BlocksNamespaceWritesButNotRemovalOrRelease(t *testing.T) {
	namespaceCases(t, func(t *testing.T, e *env) {
		e.setStrict(t, e.hosted.ID, true)
		e.mustReserve(t, e.hosted.ID, "lapse")
		e.mustUploadModule(t, "lapse", "one", "aws", "1.0.0", moduleArchive(t, "a"))
		e.mustUploadModule(t, "lapse", "one", "aws", "1.1.0", moduleArchive(t, "b"))
		e.mustUploadModule(t, "lapse", "two", "aws", "1.0.0", moduleArchive(t, "c"))
		if rec := e.setOverride(tokenAdmin, "lapse/old/aws"); rec.Code != http.StatusOK {
			t.Fatalf("override: %d", rec.Code)
		}

		e.ent.licensed.Store(false)

		rec := e.uploadModule(t, e.hosted.ID, "lapse", "three", "aws", "1.0.0", moduleArchive(t, "d"))
		if requireStatus(t, rec, http.StatusForbidden); !strings.Contains(rec.Body.String(), "not licensed") {
			t.Fatalf("upload in a lapse: %s", describe(rec))
		}
		if rec := e.reserveOn(e.hosted.ID, "other", nil); rec.Code != http.StatusForbidden {
			t.Fatalf("reservation in a lapse: %s", describe(rec))
		}
		if rec := e.apiCall(http.MethodPatch, "/registries/"+e.hosted.ID, tokenAdmin, map[string]any{"strict_mode": false}); rec.Code != http.StatusForbidden {
			t.Fatalf("strict mode change in a lapse: %s", describe(rec))
		}
		if rec := e.setOverride(tokenAdmin, "lapse/new/aws"); rec.Code != http.StatusForbidden {
			t.Fatalf("override in a lapse: %s", describe(rec))
		}

		// Reading and the rest keep working.
		requireStatus(t, e.get(e.hosted, versionsPath("lapse", "one", "aws"), tokenOwner), http.StatusOK)
		bodyOne := adminBody{"namespace": "lapse", "name": "one", "system": "aws", "version": "1.1.0"}
		bodyTwo := adminBody{"namespace": "lapse", "name": "two", "system": "aws", "version": "1.0.0"}
		for _, step := range []struct {
			name string
			do   func() *httptest.ResponseRecorder
		}{
			{"remove", func() *httptest.ResponseRecorder {
				return e.adminCallAt(e.adminPath(e.hosted.ID, "terraform-modules", "remove"), tokenAdmin, bodyOne)
			}},
			{"restore", func() *httptest.ResponseRecorder {
				return e.adminCallAt(e.adminPath(e.hosted.ID, "terraform-modules", "restore"), tokenAdmin, bodyOne)
			}},
			{"remove again", func() *httptest.ResponseRecorder {
				return e.adminCallAt(e.adminPath(e.hosted.ID, "terraform-modules", "remove"), tokenAdmin, bodyTwo)
			}},
			{"purge", func() *httptest.ResponseRecorder {
				return e.adminCallAt(e.adminPath(e.hosted.ID, "terraform-modules", "purge"), tokenAdmin, bodyTwo)
			}},
		} {
			if rec := step.do(); rec.Code != http.StatusOK && rec.Code != http.StatusNoContent {
				t.Fatalf("%s in a lapse: %s", step.name, describe(rec))
			}
		}
		if code := e.release("lapse/two/aws", false); code != http.StatusNoContent {
			t.Fatalf("release in a lapse: %d", code)
		}
		if rec := e.apiCall(http.MethodDelete, "/shadow-overrides?ecosystem=terraform&name=lapse/old/aws", tokenAdmin, nil); rec.Code != http.StatusNoContent {
			t.Fatalf("override removal in a lapse: %d", rec.Code)
		}
	})
}

// Everything is per tenant: another tenant's administrator cannot touch the
// reservations, overrides or ever-hosted record, and a name in one tenant's
// ever-hosted record is not in another tenant's.
func TestNamespace_IsPerTenant(t *testing.T) {
	namespaceCases(t, func(t *testing.T, e *env) {
		e.mustUploadModule(t, "mine", "pkg", "aws", "1.0.0", moduleArchive(t, "a"))
		e.mustReserve(t, e.hosted.ID, "mine")

		for _, token := range []string{tokenOther, tokenOtherAdmin} {
			for _, call := range []struct{ method, path string }{
				{http.MethodGet, "/registries/" + e.hosted.ID + "/reservations"},
				{http.MethodPost, "/registries/" + e.hosted.ID + "/reservations"},
				{http.MethodPut, "/shadow-overrides"},
				{http.MethodGet, "/shadow-overrides"},
				{http.MethodGet, "/ever-hosted"},
				{http.MethodDelete, "/ever-hosted?ecosystem=terraform&name=mine/pkg/aws&confirm=true"},
			} {
				rec := e.apiCall(call.method, call.path, token, map[string]string{"pattern": "intruder", "ecosystem": "terraform", "name": "mine/pkg/aws"})
				if rec.Code != http.StatusForbidden && rec.Code != http.StatusUnauthorized {
					t.Fatalf("%s %s as another tenant: %d, want 401 or 403", call.method, call.path, rec.Code)
				}
			}
			if rec := e.post(t, token, e.moduleUploadPath(e.hosted.ID), [][2]string{{"namespace", "mine"}}, nil); rec.Code != http.StatusForbidden && rec.Code != http.StatusUnauthorized {
				t.Fatalf("upload as another tenant: %d", rec.Code)
			}
		}
		if !e.everHostedHas(t, "mine/pkg/aws") {
			t.Fatal("another tenant changed the ever-hosted record")
		}
		if e.database == nil {
			if ok, _ := e.namespace.everHosted.Has(t.Context(), "t2", registries.Terraform, "mine/pkg/aws"); ok {
				t.Fatal("another tenant sees the ever-hosted record")
			}
		}
	})
}
