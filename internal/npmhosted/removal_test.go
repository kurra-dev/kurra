package npmhosted_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/npmpackage"
	"github.com/kurra-dev/kurra/internal/registries"
)

// forEachStore runs fn against the in-memory store and, when a database is
// configured, the real one.
func forEachStore(t *testing.T, fn func(t *testing.T, env *npmEnv)) {
	t.Helper()
	t.Run("fake", func(t *testing.T) { fn(t, newNpmEnv(t)) })
	t.Run("postgres", func(t *testing.T) { fn(t, newPostgresNpmEnv(t)) })
}

func (e *npmEnv) tenant() string {
	if e.pgStore != nil {
		return e.tenantID
	}
	return "t1"
}

func (e *npmEnv) hostedRegID() string {
	if e.pgStore != nil {
		return e.registryID
	}
	return hostedID
}

// admin calls one of the npm admin routes of the hosted registry.
func (e *npmEnv) admin(router http.Handler, token, action string, body any) *httptest.ResponseRecorder {
	return e.adminAt(router, token, e.tenant(), e.hostedRegID(), action, body)
}

func (e *npmEnv) adminAt(router http.Handler, token, tenantID, registryID, action string, body any) *httptest.ResponseRecorder {
	var raw []byte
	switch b := body.(type) {
	case string:
		raw = []byte(b)
	default:
		raw, _ = json.Marshal(body)
	}
	req := httptest.NewRequest(http.MethodPost, "/api/v1/tenants/"+tenantID+"/registries/"+registryID+"/npm/"+action, bytes.NewReader(raw))
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	return rec
}

type adminResult struct {
	Name     string            `json:"name"`
	State    string            `json:"state"`
	Versions []string          `json:"versions"`
	DistTags map[string]string `json:"dist_tags"`
}

func mustAdmin(t *testing.T, rec *httptest.ResponseRecorder, wantState string) adminResult {
	t.Helper()
	if rec.Code != http.StatusOK {
		t.Fatalf("admin call: status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var res adminResult
	if err := json.Unmarshal(rec.Body.Bytes(), &res); err != nil || res.State != wantState {
		t.Fatalf("admin result = %s (err %v), want state %s", rec.Body.String(), err, wantState)
	}
	return res
}

func publishV(t *testing.T, router http.Handler, name, version string) {
	t.Helper()
	if rec := doNpmRequest(router, http.MethodPut, "/npm/main/"+name, "kurra_test", buildNpmPublishBody(name, version, "bytes-"+version)); rec.Code != http.StatusCreated {
		t.Fatalf("publish %s@%s: status = %d, body = %s", name, version, rec.Code, rec.Body.String())
	}
}

func tarballPath(name, version string) string {
	return "/npm/main/" + name + "/-/" + npmpackage.TarballFilename(name, version)
}

func status(router http.Handler, path string) int {
	return doNpmRequest(router, http.MethodGet, path, "kurra_test", nil).Code
}

// servedPackument is the versions and dist-tags the registry serves for name.
func servedPackument(t *testing.T, router http.Handler, name string, abbreviated bool) (map[string]any, map[string]any) {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "/npm/main/"+name, nil)
	req.Header.Set("Authorization", "Bearer kurra_test")
	if abbreviated {
		req.Header.Set("Accept", "application/vnd.npm.install-v1+json")
	}
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET %s: status = %d, body = %s", name, rec.Code, rec.Body.String())
	}
	var doc struct {
		Versions map[string]any `json:"versions"`
		DistTags map[string]any `json:"dist-tags"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &doc); err != nil {
		t.Fatal(err)
	}
	return doc.Versions, doc.DistTags
}

// unpublishVersionWire is what `npm unpublish name@version` sends: the
// packument minus that version at the current revision.
func unpublishVersionWire(t *testing.T, router http.Handler, name string, remaining []string, latest string) *httptest.ResponseRecorder {
	t.Helper()
	versions := map[string]any{}
	for _, v := range remaining {
		versions[v] = map[string]any{"name": name, "version": v}
	}
	body, _ := json.Marshal(map[string]any{
		"_id": name, "name": name, "dist-tags": map[string]string{"latest": latest}, "versions": versions,
	})
	return doNpmRequest(router, http.MethodPut, "/npm/main/"+name+"/-rev/"+currentRev(t, router, name), tokenAdmin, body)
}

// An unpublished version is gone at once: not in the packument (either
// variant), not at its own route, its tarball is a 404 although the blob is
// kept, and latest never points at it. The same release cannot be published
// again in any spelling, with a JSON 409.
func TestRemoval_UnpublishedVersionIsGoneAndStaysGone(t *testing.T) {
	forEachStore(t, func(t *testing.T, env *npmEnv) {
		router := api.NewRouter(env.deps)
		publishV(t, router, "left-pad", "1.0.0")
		publishV(t, router, "left-pad", "1.1.0")

		if rec := unpublishVersionWire(t, router, "left-pad", []string{"1.0.0"}, "1.0.0"); rec.Code != http.StatusOK {
			t.Fatalf("unpublish: status = %d, body = %s", rec.Code, rec.Body.String())
		}

		for _, abbreviated := range []bool{false, true} {
			versions, tags := servedPackument(t, router, "left-pad", abbreviated)
			if _, ok := versions["1.1.0"]; ok || len(versions) != 1 || tags["latest"] != "1.0.0" {
				t.Fatalf("packument (abbreviated=%v): versions %v tags %v", abbreviated, versions, tags)
			}
		}
		if got := status(router, "/npm/main/left-pad/1.1.0"); got != http.StatusNotFound {
			t.Fatalf("GET /left-pad/1.1.0 = %d, want 404", got)
		}
		if got := status(router, tarballPath("left-pad", "1.1.0")); got != http.StatusNotFound {
			t.Fatalf("tarball of the removed version = %d, want 404", got)
		}
		if got := status(router, tarballPath("left-pad", "1.0.0")); got != http.StatusOK {
			t.Fatalf("tarball of the remaining version = %d, want 200", got)
		}
		// Removal is soft: the blob is still in storage.
		if ok, _ := env.blobs.Exists(t.Context(), npmpackage.TarballKey(env.hostedRegID(), "left-pad", "1.1.0")); !ok {
			t.Fatal("unpublish deleted the tarball")
		}

		for _, spelling := range []string{"1.1.0", "v1.1.0", "1.1.0+build.7"} {
			rec := doNpmRequest(router, http.MethodPut, "/npm/main/left-pad", "kurra_test", buildNpmPublishBody("left-pad", spelling, "other-bytes"))
			if rec.Code != http.StatusConflict {
				t.Fatalf("republish of 1.1.0 as %q: status = %d, want 409 (body %s)", spelling, rec.Code, rec.Body.String())
			}
			if msg := errorBody(t, rec); !strings.Contains(msg, "removed") {
				t.Fatalf("republish of 1.1.0 as %q: error = %q, want it to say the version was removed", spelling, msg)
			}
		}
		// The refused republishes did not bring the version back or replace its blob.
		if got := status(router, tarballPath("left-pad", "1.1.0")); got != http.StatusNotFound {
			t.Fatalf("tarball after refused republishes = %d, want 404", got)
		}
		// Another release is accepted.
		publishV(t, router, "left-pad", "1.1.1")
	})
}

// A tarball is served only for a version row that is ready: a blob in storage
// with no row (a pending claim's, an orphan) or under a name no version maps
// to is a 404.
func TestRemoval_TarballNeedsAReadyVersionRow(t *testing.T) {
	forEachStore(t, func(t *testing.T, env *npmEnv) {
		router := api.NewRouter(env.deps)
		publishV(t, router, "left-pad", "1.0.0")
		for _, version := range []string{"9.9.9", "v1.0.0"} {
			key := npmpackage.TarballKey(env.hostedRegID(), "left-pad", version)
			if _, err := env.blobs.Put(t.Context(), key, strings.NewReader("stray bytes")); err != nil {
				t.Fatal(err)
			}
			if got := status(router, tarballPath("left-pad", version)); got != http.StatusNotFound {
				t.Fatalf("tarball %s with no version row = %d, want 404", version, got)
			}
		}
		for _, file := range []string{"left-pad-1.0.0.tgz.bak", "left-pad-.tgz", "other-1.0.0.tgz", "1.0.0.tgz"} {
			if got := status(router, "/npm/main/left-pad/-/"+file); got != http.StatusNotFound {
				t.Fatalf("GET %s = %d, want 404", file, got)
			}
		}
		if got := status(router, tarballPath("left-pad", "1.0.0")); got != http.StatusOK {
			t.Fatalf("the published tarball = %d, want 200", got)
		}
	})
}

// A whole-package unpublish removes every version, keeps the name with the
// registry, and a new version publishes at once; a removed one cannot.
func TestRemoval_WholePackageUnpublishThenNewVersion(t *testing.T) {
	forEachStore(t, func(t *testing.T, env *npmEnv) {
		router := api.NewRouter(env.deps)
		publishV(t, router, "left-pad", "1.0.0")
		publishV(t, router, "left-pad", "1.1.0")

		rec := doNpmRequest(router, http.MethodDelete, "/npm/main/left-pad/-rev/"+currentRev(t, router, "left-pad"), tokenAdmin, nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("unpublish package: status = %d, body = %s", rec.Code, rec.Body.String())
		}
		for _, path := range []string{"/npm/main/left-pad", "/npm/main/left-pad/1.0.0", tarballPath("left-pad", "1.0.0"), tarballPath("left-pad", "1.1.0")} {
			if got := status(router, path); got != http.StatusNotFound {
				t.Fatalf("GET %s after the unpublish = %d, want 404", path, got)
			}
		}
		// The name stays the hosted registry's.
		store, tenantID, _ := env.store()
		if names, err := store.HostedNames(t.Context(), tenantID, []string{"left-pad"}); err != nil || !names["left-pad"] {
			t.Fatalf("HostedNames = %v, %v; the name must stay owned", names, err)
		}

		publishV(t, router, "left-pad", "2.0.0")
		versions, tags := servedPackument(t, router, "left-pad", false)
		if len(versions) != 1 || tags["latest"] != "2.0.0" {
			t.Fatalf("after the new publish: versions %v tags %v", versions, tags)
		}
		for _, v := range []string{"1.0.0", "1.1.0"} {
			if rec := doNpmRequest(router, http.MethodPut, "/npm/main/left-pad", "kurra_test", buildNpmPublishBody("left-pad", v, "again")); rec.Code != http.StatusConflict {
				t.Fatalf("republish of removed %s: status = %d, want 409", v, rec.Code)
			}
		}
	})
}

// The admin API removes, restores and purges, with the audit trail, and
// restore brings latest back only when the restored version is the highest.
func TestRemoval_AdminRemoveRestorePurge(t *testing.T) {
	forEachStore(t, func(t *testing.T, env *npmEnv) {
		router := api.NewRouter(env.deps)
		publishV(t, router, "left-pad", "1.0.0")
		publishV(t, router, "left-pad", "1.1.0")
		rev := func() string { return currentRev(t, router, "left-pad") }
		revBefore := rev()

		// Another spelling of the release is the same release.
		res := mustAdmin(t, env.admin(router, tokenAdmin, "remove", map[string]string{"name": "left-pad", "version": "v1.1.0", "reason": "broken build"}), "removed")
		if len(res.Versions) != 1 || res.Versions[0] != "1.1.0" || res.DistTags["latest"] != "1.0.0" {
			t.Fatalf("remove result = %+v", res)
		}
		if got := status(router, tarballPath("left-pad", "1.1.0")); got != http.StatusNotFound {
			t.Fatalf("tarball after the admin removal = %d, want 404", got)
		}
		if versions, tags := servedPackument(t, router, "left-pad", true); len(versions) != 1 || tags["latest"] != "1.0.0" {
			t.Fatalf("packument after removal: %v %v", versions, tags)
		}
		if rev() == revBefore {
			t.Fatal("removal did not change the package revision")
		}

		// A ready version cannot be purged.
		if rec := env.admin(router, tokenAdmin, "purge", map[string]string{"name": "left-pad", "version": "1.0.0"}); rec.Code != http.StatusConflict {
			t.Fatalf("purge of a ready version: status = %d, want 409", rec.Code)
		}

		removedRev := rev()
		res = mustAdmin(t, env.admin(router, tokenAdmin, "restore", map[string]string{"name": "left-pad", "version": "1.1.0"}), "ready")
		if res.DistTags["latest"] != "1.1.0" {
			t.Fatalf("restore result = %+v, want latest back at the restored highest version", res)
		}
		if got := status(router, tarballPath("left-pad", "1.1.0")); got != http.StatusOK {
			t.Fatalf("tarball after restore = %d, want 200", got)
		}
		if versions, _ := servedPackument(t, router, "left-pad", false); len(versions) != 2 {
			t.Fatalf("packument after restore: %v", versions)
		}
		if rev() == removedRev {
			t.Fatal("restore did not bump the package revision")
		}
		// A restored version stays published: its removal tombstone is gone, but
		// it is a normal published version now.
		if rec := doNpmRequest(router, http.MethodPut, "/npm/main/left-pad", "kurra_test", buildNpmPublishBody("left-pad", "1.1.0", "x")); rec.Code != http.StatusConflict {
			t.Fatalf("republish of a restored version: status = %d, want 409", rec.Code)
		}
		if rec := env.admin(router, tokenAdmin, "restore", map[string]string{"name": "left-pad", "version": "1.1.0"}); rec.Code != http.StatusConflict {
			t.Fatalf("restore of a ready version: status = %d, want 409", rec.Code)
		}

		// Remove again, then purge: the blob goes, the tombstone and the 404 stay.
		mustAdmin(t, env.admin(router, tokenAdmin, "remove", map[string]string{"name": "left-pad", "version": "1.1.0"}), "removed")
		res = mustAdmin(t, env.admin(router, tokenAdmin, "purge", map[string]string{"name": "left-pad", "version": "1.1.0"}), "purged")
		if len(res.Versions) != 1 {
			t.Fatalf("purge result = %+v", res)
		}
		key := npmpackage.TarballKey(env.hostedRegID(), "left-pad", "1.1.0")
		if ok, _ := env.blobs.Exists(t.Context(), key); ok {
			t.Fatal("purge left the tarball behind")
		}
		if ok, _ := env.blobs.Exists(t.Context(), npmpackage.TarballKey(env.hostedRegID(), "left-pad", "1.0.0")); !ok {
			t.Fatal("purge deleted another version's tarball")
		}
		if rec := env.admin(router, tokenAdmin, "restore", map[string]string{"name": "left-pad", "version": "1.1.0"}); rec.Code != http.StatusConflict {
			t.Fatalf("restore of a purged version: status = %d, want 409 (body %s)", rec.Code, rec.Body.String())
		}
		if rec := doNpmRequest(router, http.MethodPut, "/npm/main/left-pad", "kurra_test", buildNpmPublishBody("left-pad", "1.1.0", "x")); rec.Code != http.StatusConflict {
			t.Fatalf("republish of a purged version: status = %d, want 409", rec.Code)
		}
		// Purging again is allowed (it repeats the delete).
		mustAdmin(t, env.admin(router, tokenAdmin, "purge", map[string]string{"name": "left-pad", "version": "1.1.0"}), "purged")

		// A whole package: remove, then purge everything.
		res = mustAdmin(t, env.admin(router, tokenAdmin, "remove", map[string]string{"name": "left-pad"}), "removed")
		if len(res.Versions) != 1 || res.Versions[0] != "1.0.0" {
			t.Fatalf("package remove result = %+v", res)
		}
		if got := status(router, "/npm/main/left-pad"); got != http.StatusNotFound {
			t.Fatalf("packument after removing the package = %d", got)
		}
		mustAdmin(t, env.admin(router, tokenAdmin, "purge", map[string]string{"name": "left-pad"}), "purged")
		if ok, _ := env.blobs.Exists(t.Context(), npmpackage.TarballKey(env.hostedRegID(), "left-pad", "1.0.0")); ok {
			t.Fatal("the package purge left a tarball behind")
		}

		want := map[string]string{
			audit.ActionHostedDelete:  "via=admin",
			audit.ActionHostedRestore: "via=admin",
			audit.ActionHostedPurge:   "via=admin",
		}
		for _, e := range env.audits.all() {
			if sub, ok := want[e.Action]; ok && strings.Contains(e.Detail, sub) && strings.Contains(e.Detail, "outcome=success") {
				delete(want, e.Action)
			}
		}
		if len(want) != 0 {
			t.Fatalf("missing audit events: %v", want)
		}
	})
}

// Removal needs npm:delete, restore registries:admin and purge
// registries:hard_delete: publishing and plain membership are not enough.
func TestRemoval_AdminRoutesNeedTheirPermissions(t *testing.T) {
	env := newNpmEnv(t)
	router := api.NewRouter(env.deps)
	publishV(t, router, "left-pad", "1.0.0")
	body := map[string]string{"name": "left-pad", "version": "1.0.0"}

	for _, token := range []string{"kurra_test", tokenUnpublish, tokenReadOnly} {
		for _, action := range []string{"remove", "restore", "purge"} {
			if token == tokenUnpublish && action == "remove" {
				continue // npm:delete removes, below
			}
			if rec := env.admin(router, token, action, body); rec.Code != http.StatusForbidden {
				t.Fatalf("%s as %s: status = %d, want 403", action, token, rec.Code)
			}
		}
	}
	if got := status(router, tarballPath("left-pad", "1.0.0")); got != http.StatusOK {
		t.Fatalf("refused calls changed something: tarball = %d", got)
	}
	// npm:delete is what removal needs; restoring stays registries:admin.
	mustAdmin(t, env.admin(router, tokenUnpublish, "remove", body), "removed")
	if rec := env.admin(router, tokenUnpublish, "restore", body); rec.Code != http.StatusForbidden {
		t.Fatalf("restore as %s: status = %d, want 403", tokenUnpublish, rec.Code)
	}
	mustAdmin(t, env.admin(router, tokenAdmin, "restore", body), "ready")
}

// Removal, restore and purge ignore the license; publishing does not.
func TestRemoval_LicenseLapseStillAllowsRemovalRestoreAndPurge(t *testing.T) {
	forEachStore(t, func(t *testing.T, env *npmEnv) {
		router := api.NewRouter(env.deps)
		publishV(t, router, "left-pad", "1.0.0")
		publishV(t, router, "left-pad", "1.1.0")
		publishV(t, router, "left-pad", "1.2.0")
		lapse(env.deps)

		if rec := doNpmRequest(router, http.MethodPut, "/npm/main/left-pad", "kurra_test", buildNpmPublishBody("left-pad", "1.3.0", "x")); rec.Code != http.StatusForbidden {
			t.Fatalf("publish while lapsed: status = %d, want 403", rec.Code)
		}
		if rec := unpublishVersionWire(t, router, "left-pad", []string{"1.0.0", "1.1.0"}, "1.1.0"); rec.Code != http.StatusOK {
			t.Fatalf("npm unpublish while lapsed: status = %d, body = %s", rec.Code, rec.Body.String())
		}
		mustAdmin(t, env.admin(router, tokenAdmin, "remove", map[string]string{"name": "left-pad", "version": "1.1.0"}), "removed")
		mustAdmin(t, env.admin(router, tokenAdmin, "restore", map[string]string{"name": "left-pad", "version": "1.1.0"}), "ready")
		mustAdmin(t, env.admin(router, tokenAdmin, "remove", map[string]string{"name": "left-pad", "version": "1.1.0"}), "removed")
		mustAdmin(t, env.admin(router, tokenAdmin, "purge", map[string]string{"name": "left-pad", "version": "1.1.0"}), "purged")
		mustAdmin(t, env.admin(router, tokenAdmin, "purge", map[string]string{"name": "left-pad", "version": "1.2.0"}), "purged")
	})
}

// A version removed longer ago than the registry's retention cannot be
// restored; one inside the window can.
func TestRemoval_RestoreOutsideRetentionIsRefused(t *testing.T) {
	env := newNpmEnv(t)
	router := api.NewRouter(env.deps)
	publishV(t, router, "left-pad", "1.0.0")
	publishV(t, router, "left-pad", "1.1.0")
	mustAdmin(t, env.admin(router, tokenAdmin, "remove", map[string]string{"name": "left-pad", "version": "1.0.0"}), "removed")
	mustAdmin(t, env.admin(router, tokenAdmin, "remove", map[string]string{"name": "left-pad", "version": "1.1.0"}), "removed")

	// 1.0.0 was removed 31 days ago, 1.1.0 29 days ago, with 30 days of retention.
	env.packages.backdateRemoval("t1", hostedID, "left-pad", "1.0.0", 31*24*time.Hour)
	env.packages.backdateRemoval("t1", hostedID, "left-pad", "1.1.0", 29*24*time.Hour)

	rec := env.admin(router, tokenAdmin, "restore", map[string]string{"name": "left-pad", "version": "1.0.0"})
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "retention") {
		t.Fatalf("restore after retention: status = %d, body = %s", rec.Code, rec.Body.String())
	}
	if got := status(router, tarballPath("left-pad", "1.0.0")); got != http.StatusNotFound {
		t.Fatalf("tarball after the refused restore = %d, want 404", got)
	}
	mustAdmin(t, env.admin(router, tokenAdmin, "restore", map[string]string{"name": "left-pad", "version": "1.1.0"}), "ready")
	// Past retention it can still be purged.
	mustAdmin(t, env.admin(router, tokenAdmin, "purge", map[string]string{"name": "left-pad", "version": "1.0.0"}), "purged")
}

// The admin routes are tenant-scoped and validate their input.
func TestRemoval_AdminRoutesAreScopedAndValidated(t *testing.T) {
	env := newNpmEnv(t)
	router := api.NewRouter(env.deps)
	publishV(t, router, "left-pad", "1.0.0")
	otherTenant := env.regs.add(registryRow("t2", "main", "npm"))
	mirror, _ := env.regs.FindBySlug(t.Context(), "t1", "npm", mirrorSlug)
	body := map[string]string{"name": "left-pad", "version": "1.0.0"}

	// The path's tenant must be the caller's.
	if rec := env.adminAt(router, tokenAdmin, "t2", otherTenant.ID, "remove", body); rec.Code != http.StatusForbidden {
		t.Fatalf("another tenant's path: status = %d, want 403", rec.Code)
	}
	// Another tenant's registry id under the caller's own tenant finds nothing.
	if rec := env.adminAt(router, tokenAdmin, "t1", otherTenant.ID, "remove", body); rec.Code != http.StatusNotFound {
		t.Fatalf("another tenant's registry: status = %d, want 404", rec.Code)
	}
	if rec := env.adminAt(router, tokenAdmin, "t1", "no-such-registry", "purge", body); rec.Code != http.StatusNotFound {
		t.Fatalf("unknown registry: status = %d, want 404", rec.Code)
	}
	if rec := env.adminAt(router, tokenAdmin, "t1", mirror.ID, "remove", body); rec.Code != http.StatusConflict {
		t.Fatalf("a mirror registry: status = %d, want 409", rec.Code)
	}
	for name, tc := range map[string]struct {
		action string
		body   any
		want   int
	}{
		"missing name":            {"remove", map[string]string{"version": "1.0.0"}, http.StatusUnprocessableEntity},
		"restore without version": {"restore", map[string]string{"name": "left-pad"}, http.StatusUnprocessableEntity},
		"not json":                {"purge", "{", http.StatusBadRequest},
		"unknown package":         {"remove", map[string]string{"name": "nothing-here"}, http.StatusNotFound},
		"unknown version":         {"remove", map[string]string{"name": "left-pad", "version": "9.9.9"}, http.StatusNotFound},
		"unparsable version":      {"remove", map[string]string{"name": "left-pad", "version": "latest"}, http.StatusNotFound},
	} {
		if rec := env.admin(router, tokenAdmin, tc.action, tc.body); rec.Code != tc.want {
			t.Fatalf("%s: status = %d, want %d (body %s)", name, rec.Code, tc.want, rec.Body.String())
		}
	}
	if got := status(router, tarballPath("left-pad", "1.0.0")); got != http.StatusOK {
		t.Fatalf("refused calls removed something: tarball = %d", got)
	}
}

// An unpublish racing a publish of another version of the same package
// leaves a consistent package: the new version published, the old one
// removed, latest on the new one.
func TestRemoval_ConcurrentUnpublishAndPublish(t *testing.T) {
	env := newPostgresNpmEnv(t)
	router := api.NewRouter(env.deps)
	publishV(t, router, "left-pad", "1.0.0")

	var wg sync.WaitGroup
	start := make(chan struct{})
	codes := make([]int, 2)
	wg.Add(2)
	go func() {
		defer wg.Done()
		<-start
		codes[0] = env.admin(router, tokenAdmin, "remove", map[string]string{"name": "left-pad", "version": "1.0.0"}).Code
	}()
	go func() {
		defer wg.Done()
		<-start
		codes[1] = doNpmRequest(router, http.MethodPut, "/npm/main/left-pad", "kurra_test", buildNpmPublishBody("left-pad", "1.1.0", "bytes-1.1.0")).Code
	}()
	close(start)
	wg.Wait()
	if codes[0] != http.StatusOK || codes[1] != http.StatusCreated {
		t.Fatalf("remove = %d, publish = %d", codes[0], codes[1])
	}
	versions, tags := servedPackument(t, router, "left-pad", false)
	if _, ok := versions["1.0.0"]; ok || len(versions) != 1 || tags["latest"] != "1.1.0" {
		t.Fatalf("after the race: versions %v tags %v", versions, tags)
	}
	if got := status(router, tarballPath("left-pad", "1.1.0")); got != http.StatusOK {
		t.Fatalf("published tarball = %d", got)
	}
	if got := status(router, tarballPath("left-pad", "1.0.0")); got != http.StatusNotFound {
		t.Fatalf("removed tarball = %d", got)
	}
}

// registryRow is a hosted registry row of the tenant, for the fake store.
func registryRow(tenantID, slug, eco string) registries.Registry {
	return registries.Registry{TenantID: tenantID, Ecosystem: ecosystem.Ecosystem(eco), Kind: registries.KindHosted, Slug: slug, DisplayName: slug}
}

// backdateRemoval moves a removed version's removal time into the past, to
// test retention without waiting.
func (f *fakeNpmPackageStore) backdateRemoval(tenantID, registryID, name, version string, age time.Duration) {
	f.mu.Lock()
	defer f.mu.Unlock()
	key := npmPkgKey(tenantID, registryID, name)
	v := f.versions[key][version]
	at := time.Now().Add(-age)
	v.RemovedAt = &at
	f.versions[key][version] = v
}
