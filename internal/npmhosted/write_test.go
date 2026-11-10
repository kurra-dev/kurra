package npmhosted_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/npmpackage"
	"github.com/kurra-dev/kurra/internal/rbac"
)

// publishVersions publishes each version of name through the router.
func publishVersions(t *testing.T, router http.Handler, name string, versions ...string) {
	t.Helper()
	path := "/npm/main/" + strings.ReplaceAll(name, "/", "%2f")
	for _, v := range versions {
		if rec := doNpmRequest(router, http.MethodPut, path, "kurra_test", buildNpmPublishBody(name, v, "bytes-"+v)); rec.Code != http.StatusCreated {
			t.Fatalf("publish %s@%s: status = %d, body = %s", name, v, rec.Code, rec.Body.String())
		}
	}
}

// packumentBody is the body npm PUTs back for an update: the packument with
// versions as given.
func packumentBody(name, rev string, tags map[string]string, versions ...string) []byte {
	vs := map[string]any{}
	for _, v := range versions {
		vs[v] = map[string]any{"name": name, "version": v}
	}
	body, _ := json.Marshal(map[string]any{"_id": name, "name": name, "_rev": rev, "dist-tags": tags, "versions": vs})
	return body
}

func errorBody(t *testing.T, rec *httptest.ResponseRecorder) string {
	t.Helper()
	var body struct {
		Error string `json:"error"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || body.Error == "" {
		t.Fatalf("want a JSON {\"error\": ...} body, got %q (%v)", rec.Body.String(), err)
	}
	return body.Error
}

// versionsOf lists the versions the registry serves for name.
func versionsOf(t *testing.T, env *npmEnv, name string) []string {
	t.Helper()
	store, tenantID, registryID := env.store()
	vs, err := store.ListVersions(t.Context(), tenantID, registryID, name)
	if err == npmpackage.ErrNotFound {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, v := range vs {
		out = append(out, v.Version)
	}
	return out
}

// The packument's _rev reads back as the stored revision, changes with every
// write, and ?write=true returns the full document with it whatever Accept
// says (npm sends the abbreviated one).
func TestWrite_RevRoundTripsAndWriteTrueIsFull(t *testing.T) {
	env := newNpmEnv(t)
	router := api.NewRouter(env.deps)
	publishVersions(t, router, "left-pad", "1.0.0")

	seen := map[string]bool{}
	check := func(step string, wantRev int64) {
		t.Helper()
		rev := currentRev(t, router, "left-pad")
		n, ok := npmpackage.ParseRev(rev)
		if !ok || n != wantRev {
			t.Fatalf("after %s: _rev = %q, want revision %d", step, rev, wantRev)
		}
		if seen[rev] {
			t.Fatalf("after %s: _rev %q repeats", step, rev)
		}
		seen[rev] = true
	}
	check("first publish", 1)

	publishVersions(t, router, "left-pad", "1.1.0")
	check("second publish", 2)

	if rec := doNpmRequest(router, http.MethodPut, "/npm/main/-/package/left-pad/dist-tags/beta", "kurra_test", []byte(`"1.0.0"`)); rec.Code != http.StatusOK {
		t.Fatalf("dist-tag: %d %s", rec.Code, rec.Body.String())
	}
	check("dist-tag add", 3)

	body, _ := json.Marshal(map[string]any{"_rev": currentRev(t, router, "left-pad"), "name": "left-pad", "versions": map[string]any{"1.0.0": map[string]any{"deprecated": "old"}}})
	if rec := doNpmRequest(router, http.MethodPut, "/npm/main/left-pad", "kurra_test", body); rec.Code != http.StatusOK {
		t.Fatalf("deprecate: %d %s", rec.Code, rec.Body.String())
	}
	check("deprecate", 4)

	for _, accept := range []string{"application/vnd.npm.install-v1+json", "application/vnd.npm.install-v1+json; q=1.0, application/json; q=0.8, */*", "application/json", ""} {
		req := httptest.NewRequest(http.MethodGet, "/npm/main/left-pad?write=true", nil)
		req.Header.Set("Authorization", "Bearer kurra_test")
		if accept != "" {
			req.Header.Set("Accept", accept)
		}
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		var doc map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &doc); err != nil {
			t.Fatalf("Accept %q: %v", accept, err)
		}
		versions, _ := doc["versions"].(map[string]any)
		if doc["_rev"] == nil || len(versions) != 2 || doc["dist-tags"] == nil {
			t.Fatalf("Accept %q: ?write=true did not return the full document: %s", accept, rec.Body.String())
		}
		v1 := versions["1.0.0"].(map[string]any)
		if v1["deprecated"] != "old" || v1["dist"] == nil {
			t.Fatalf("Accept %q: version document is not the full manifest: %v", accept, v1)
		}
	}
}

// Writes that carry _rev are compare-and-swap: a stale one is a 409 with a
// JSON error and changes nothing; publish carries none and is not refused.
func TestWrite_StaleRevisionIsConflict(t *testing.T) {
	env := newNpmEnv(t)
	router := api.NewRouter(env.deps)
	publishVersions(t, router, "left-pad", "1.0.0", "1.1.0")
	stale := currentRev(t, router, "left-pad")
	// A write after the client read the packument makes its _rev stale.
	publishVersions(t, router, "left-pad", "1.2.0")

	t.Run("deprecate", func(t *testing.T) {
		body, _ := json.Marshal(map[string]any{"_rev": stale, "versions": map[string]any{"1.0.0": map[string]any{"deprecated": "old"}}})
		rec := doNpmRequest(router, http.MethodPut, "/npm/main/left-pad", "kurra_test", body)
		if rec.Code != http.StatusConflict {
			t.Fatalf("status = %d, want 409 (%s)", rec.Code, rec.Body.String())
		}
		errorBody(t, rec)
	})
	t.Run("unpublish one version", func(t *testing.T) {
		rec := doNpmRequest(router, http.MethodPut, "/npm/main/left-pad/-rev/"+stale, tokenAdmin, packumentBody("left-pad", stale, map[string]string{"latest": "1.1.0"}, "1.1.0", "1.2.0"))
		if rec.Code != http.StatusConflict {
			t.Fatalf("status = %d, want 409 (%s)", rec.Code, rec.Body.String())
		}
		errorBody(t, rec)
	})
	t.Run("unpublish the whole package", func(t *testing.T) {
		rec := doNpmRequest(router, http.MethodDelete, "/npm/main/left-pad/-rev/"+stale, tokenAdmin, nil)
		if rec.Code != http.StatusConflict {
			t.Fatalf("status = %d, want 409 (%s)", rec.Code, rec.Body.String())
		}
		errorBody(t, rec)
	})

	if got := versionsOf(t, env, "left-pad"); len(got) != 3 {
		t.Fatalf("versions after the refused writes = %v, want all three", got)
	}
	v, _ := env.packages.GetVersion(t.Context(), "t1", hostedID, "left-pad", "1.0.0")
	if v.Deprecated != "" {
		t.Fatal("a refused deprecate changed the version")
	}
	if rec := doNpmRequest(router, http.MethodGet, "/npm/main/left-pad/-/left-pad-1.0.0.tgz", "kurra_test", nil); rec.Code != http.StatusOK {
		t.Fatalf("a refused unpublish removed the tarball: %d", rec.Code)
	}

	// With the current revision the same writes go through.
	fresh := currentRev(t, router, "left-pad")
	if rec := doNpmRequest(router, http.MethodPut, "/npm/main/left-pad/-rev/"+fresh, tokenAdmin, packumentBody("left-pad", fresh, map[string]string{"latest": "1.2.0"}, "1.1.0", "1.2.0")); rec.Code != http.StatusOK {
		t.Fatalf("unpublish at the current rev: %d %s", rec.Code, rec.Body.String())
	}
	if got := versionsOf(t, env, "left-pad"); len(got) != 2 {
		t.Fatalf("versions = %v, want 1.1.0 and 1.2.0", got)
	}
}

// A malformed _rev is a 400, and deprecate needs one.
func TestWrite_MalformedOrMissingRev(t *testing.T) {
	env := newNpmEnv(t)
	router := api.NewRouter(env.deps)
	publishVersions(t, router, "left-pad", "1.0.0", "1.1.0")

	for _, rev := range []string{"nonsense", "0-abc", "x-abc"} {
		rec := doNpmRequest(router, http.MethodDelete, "/npm/main/left-pad/-rev/"+rev, tokenAdmin, nil)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("DELETE at _rev %q: status = %d, want 400", rev, rec.Code)
		}
	}
	body, _ := json.Marshal(map[string]any{"versions": map[string]any{"1.0.0": map[string]any{"deprecated": "old"}}})
	if rec := doNpmRequest(router, http.MethodPut, "/npm/main/left-pad", "kurra_test", body); rec.Code != http.StatusBadRequest {
		t.Fatalf("deprecate without _rev: status = %d, want 400", rec.Code)
	}
	if got := versionsOf(t, env, "left-pad"); len(got) != 2 {
		t.Fatalf("versions = %v", got)
	}
}

// A -rev PUT must remove exactly one version and add nothing: removing two,
// removing none, or listing a version the registry does not have (published
// since the client read it) is a 409 that changes nothing.
func TestWrite_UnpublishVersionMustRemoveExactlyOne(t *testing.T) {
	env := newNpmEnv(t)
	router := api.NewRouter(env.deps)
	publishVersions(t, router, "left-pad", "1.0.0", "1.1.0", "1.2.0")
	rev := currentRev(t, router, "left-pad")
	tags := map[string]string{"latest": "1.2.0"}

	for name, versions := range map[string][]string{
		"two removed":                  {"1.2.0"},
		"all removed":                  {},
		"none removed":                 {"1.0.0", "1.1.0", "1.2.0"},
		"one removed and an unknown":   {"1.1.0", "1.2.0", "9.9.9"},
		"one swapped for an unknown":   {"1.1.0", "9.9.9"},
		"only unknown versions listed": {"9.9.9"},
	} {
		t.Run(name, func(t *testing.T) {
			rec := doNpmRequest(router, http.MethodPut, "/npm/main/left-pad/-rev/"+rev, tokenAdmin, packumentBody("left-pad", rev, tags, versions...))
			if rec.Code != http.StatusConflict {
				t.Fatalf("status = %d, want 409 (%s)", rec.Code, rec.Body.String())
			}
			errorBody(t, rec)
			if got := versionsOf(t, env, "left-pad"); len(got) != 3 {
				t.Fatalf("versions = %v, want all three", got)
			}
			if currentRev(t, router, "left-pad") != rev {
				t.Fatal("a refused unpublish changed the revision")
			}
		})
	}

	// The versions key is required: without it the body is not an unpublish.
	body, _ := json.Marshal(map[string]any{"_id": "left-pad", "_rev": rev, "name": "left-pad"})
	if rec := doNpmRequest(router, http.MethodPut, "/npm/main/left-pad/-rev/"+rev, tokenAdmin, body); rec.Code != http.StatusBadRequest {
		t.Fatalf("body without versions: status = %d, want 400 (%s)", rec.Code, rec.Body.String())
	}
	if got := versionsOf(t, env, "left-pad"); len(got) != 3 {
		t.Fatalf("versions = %v, want all three", got)
	}
}

// Unpublishing one version drops the dist-tags the client dropped and keeps
// the ones it kept, in the same write that removes the version.
func TestWrite_UnpublishVersionAppliesClientTags(t *testing.T) {
	env := newNpmEnv(t)
	router := api.NewRouter(env.deps)
	publishVersions(t, router, "left-pad", "1.0.0", "1.1.0")
	if rec := doNpmRequest(router, http.MethodPut, "/npm/main/-/package/left-pad/dist-tags/stable", "kurra_test", []byte(`"1.0.0"`)); rec.Code != http.StatusOK {
		t.Fatal(rec.Body.String())
	}
	rev := currentRev(t, router, "left-pad")

	// A tag left pointing at the removed version is refused as a whole.
	rec := doNpmRequest(router, http.MethodPut, "/npm/main/left-pad/-rev/"+rev, tokenAdmin, packumentBody("left-pad", rev, map[string]string{"latest": "1.1.0", "stable": "1.0.0"}, "1.1.0"))
	if rec.Code != http.StatusConflict {
		t.Fatalf("dangling tag: status = %d, want 409 (%s)", rec.Code, rec.Body.String())
	}
	if got := versionsOf(t, env, "left-pad"); len(got) != 2 {
		t.Fatalf("versions = %v", got)
	}

	rec = doNpmRequest(router, http.MethodPut, "/npm/main/left-pad/-rev/"+rev, tokenAdmin, packumentBody("left-pad", rev, map[string]string{"latest": "1.1.0"}, "1.1.0"))
	if rec.Code != http.StatusOK {
		t.Fatalf("unpublish: status = %d, body = %s", rec.Code, rec.Body.String())
	}
	pkg, _ := env.packages.GetPackage(t.Context(), "t1", hostedID, "left-pad")
	if len(pkg.DistTags) != 1 || pkg.DistTags["latest"] != "1.1.0" {
		t.Fatalf("dist-tags = %v, want only latest -> 1.1.0", pkg.DistTags)
	}
}

// The tarball DELETE npm sends after a version unpublish is acknowledged
// without removing anything, whatever prefix the client cut from the URL.
func TestWrite_TarballDeleteIsAnAcknowledgement(t *testing.T) {
	env := newNpmEnv(t)
	router := api.NewRouter(env.deps)
	publishVersions(t, router, "@acme/widget", "1.0.0", "1.1.0")
	rev := currentRev(t, router, "@acme%2fwidget")

	for _, path := range []string{
		"/npm/main/@acme%2fwidget/-/widget-1.0.0.tgz/-rev/" + rev,
		"/npm/main/@acme/widget/-/widget-1.0.0.tgz/-rev/" + rev,
		"/npm/main/npm/main/@acme/widget/-/widget-1.0.0.tgz/-rev/" + rev,
	} {
		rec := doNpmRequest(router, http.MethodDelete, path, tokenAdmin, nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("DELETE %s: status = %d, body = %s", path, rec.Code, rec.Body.String())
		}
	}
	if got := versionsOf(t, env, "@acme/widget"); len(got) != 2 {
		t.Fatalf("the acknowledgement removed versions: %v", got)
	}
	if rec := doNpmRequest(router, http.MethodGet, "/npm/main/@acme%2fwidget/-/widget-1.0.0.tgz", "kurra_test", nil); rec.Code != http.StatusOK {
		t.Fatalf("the acknowledgement removed the tarball: %d", rec.Code)
	}
}

// Owner, star, access and stage are refused with a JSON 501 saying so, and
// change nothing (an owner PUT used to unpublish every version).
func TestWrite_UnsupportedCommandsAreRefusedAndChangeNothing(t *testing.T) {
	env := newNpmEnv(t)
	router := api.NewRouter(env.deps)
	publishVersions(t, router, "left-pad", "1.0.0", "1.1.0")
	publishVersions(t, router, "@acme/widget", "1.0.0")
	wantRev := currentRev(t, router, "left-pad")

	owner := []byte(`{"_id":"NAME","_rev":"1-x","maintainers":[{"name":"alice","email":"a@example.com"}]}`)
	star := []byte(`{"_id":"NAME","_rev":"1-x","users":{"alice":true}}`)
	tests := []struct {
		name, method, path string
		body               []byte
		wantInError        string
	}{
		{"owner add", http.MethodPut, "/npm/main/left-pad/-rev/" + wantRev, owner, "owner"},
		{"owner add scoped", http.MethodPut, "/npm/main/@acme%2fwidget/-rev/" + wantRev, owner, "owner"},
		{"owner add scoped, plain slash", http.MethodPut, "/npm/main/@acme/widget/-rev/" + wantRev, owner, "owner"},
		{"owner on the package path", http.MethodPut, "/npm/main/left-pad", owner, "owner"},
		{"star", http.MethodPut, "/npm/main/left-pad", star, "star"},
		{"star scoped", http.MethodPut, "/npm/main/@acme%2fwidget", star, "star"},
		{"star on a -rev path", http.MethodPut, "/npm/main/left-pad/-rev/" + wantRev, star, "star"},
		{"access", http.MethodPost, "/npm/main/-/package/left-pad/access", []byte(`{"access":"public"}`), "access"},
		{"access scoped", http.MethodPost, "/npm/main/-/package/@acme%2fwidget/access", []byte(`{"access":"public"}`), "access"},
		{"access grant", http.MethodPut, "/npm/main/-/team/acme/devs/package", []byte(`{"package":"left-pad","permissions":"read-only"}`), "access"},
		{"access revoke", http.MethodDelete, "/npm/main/-/team/acme/devs/package", []byte(`{"package":"left-pad"}`), "access"},
		{"stage", http.MethodPost, "/npm/main/-/stage/package/left-pad", []byte(`{}`), "stage"},
		{"stage scoped", http.MethodPost, "/npm/main/-/stage/package/@acme%2fwidget", []byte(`{}`), "stage"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// The strongest token: the refusal is not about permission.
			rec := doNpmRequest(router, tc.method, tc.path, tokenAdmin, tc.body)
			if rec.Code != http.StatusNotImplemented {
				t.Fatalf("status = %d, want 501 (%s)", rec.Code, rec.Body.String())
			}
			if msg := errorBody(t, rec); !strings.Contains(msg, tc.wantInError) || !strings.Contains(msg, "not supported") {
				t.Fatalf("error %q does not say %s is not supported", msg, tc.wantInError)
			}
		})
	}
	if got := versionsOf(t, env, "left-pad"); len(got) != 2 {
		t.Fatalf("versions = %v: an unsupported command removed content", got)
	}
	if got := versionsOf(t, env, "@acme/widget"); len(got) != 1 {
		t.Fatalf("scoped versions = %v", got)
	}
	if currentRev(t, router, "left-pad") != wantRev {
		t.Fatal("an unsupported command changed the revision")
	}
}

// The user lookup `npm owner add` starts with says owners are not supported
// (as a 400: npm retries a 5xx for over a minute before printing it).
func TestWrite_OwnerUserLookupExplainsNotSupported(t *testing.T) {
	env := newNpmEnv(t)
	router := api.NewRouter(env.deps)
	rec := doNpmRequest(router, http.MethodGet, "/npm/main/-/user/org.couchdb.user:alice", "kurra_test", nil)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400 (%s)", rec.Code, rec.Body.String())
	}
	if msg := errorBody(t, rec); !strings.Contains(msg, "owner") || !strings.Contains(msg, "not supported") {
		t.Fatalf("error = %q", msg)
	}
}

// The permission each write needs, for a token with publish only, with
// unpublish only, with neither (read only) and for an administrator. A
// refusal is a 403 whose JSON error names the permission, never a 404 (npm
// reports a 404 on unpublish as success), and nothing changes.
func TestWrite_PermissionMatrix(t *testing.T) {
	type route struct {
		name string
		// do sends the request for the env as token and returns the response.
		do func(t *testing.T, env *npmEnv, router http.Handler, token string) *httptest.ResponseRecorder
		// want is the status per token; wantPerm names the permission a 403
		// reports.
		want     map[string]int
		wantPerm rbac.Permission
		// destructive routes must leave every version in place when refused.
		destructive bool
	}
	pubOnly, unpubOnly, readOnly, admin := "kurra_test", tokenUnpublish, tokenReadOnly, tokenAdmin
	routes := []route{
		{"publish", func(t *testing.T, env *npmEnv, r http.Handler, tok string) *httptest.ResponseRecorder {
			return doNpmRequest(r, http.MethodPut, "/npm/main/left-pad", tok, buildNpmPublishBody("left-pad", "2.0.0", "v"))
		}, map[string]int{pubOnly: 201, unpubOnly: 403, readOnly: 403, admin: 201}, rbac.PermissionNPMPublish, false},
		{"deprecate", func(t *testing.T, env *npmEnv, r http.Handler, tok string) *httptest.ResponseRecorder {
			body, _ := json.Marshal(map[string]any{"_rev": currentRev(t, r, "left-pad"), "versions": map[string]any{"1.0.0": map[string]any{"deprecated": "x"}}})
			return doNpmRequest(r, http.MethodPut, "/npm/main/left-pad", tok, body)
		}, map[string]int{pubOnly: 200, unpubOnly: 403, readOnly: 403, admin: 200}, rbac.PermissionNPMPublish, false},
		{"dist-tag add", func(t *testing.T, env *npmEnv, r http.Handler, tok string) *httptest.ResponseRecorder {
			return doNpmRequest(r, http.MethodPut, "/npm/main/-/package/left-pad/dist-tags/beta", tok, []byte(`"1.0.0"`))
		}, map[string]int{pubOnly: 200, unpubOnly: 403, readOnly: 403, admin: 200}, rbac.PermissionNPMPublish, false},
		{"dist-tag rm", func(t *testing.T, env *npmEnv, r http.Handler, tok string) *httptest.ResponseRecorder {
			return doNpmRequest(r, http.MethodDelete, "/npm/main/-/package/left-pad/dist-tags/latest", tok, nil)
		}, map[string]int{pubOnly: 200, unpubOnly: 403, readOnly: 403, admin: 200}, rbac.PermissionNPMPublish, false},
		{"unpublish one version", func(t *testing.T, env *npmEnv, r http.Handler, tok string) *httptest.ResponseRecorder {
			rev := currentRev(t, r, "left-pad")
			return doNpmRequest(r, http.MethodPut, "/npm/main/left-pad/-rev/"+rev, tok, packumentBody("left-pad", rev, map[string]string{"latest": "1.1.0"}, "1.1.0"))
		}, map[string]int{pubOnly: 403, unpubOnly: 200, readOnly: 403, admin: 200}, rbac.PermissionNPMDelete, true},
		{"unpublish the package", func(t *testing.T, env *npmEnv, r http.Handler, tok string) *httptest.ResponseRecorder {
			return doNpmRequest(r, http.MethodDelete, "/npm/main/left-pad/-rev/"+currentRev(t, r, "left-pad"), tok, nil)
		}, map[string]int{pubOnly: 403, unpubOnly: 200, readOnly: 403, admin: 200}, rbac.PermissionNPMDelete, true},
		{"unpublish tarball acknowledgement", func(t *testing.T, env *npmEnv, r http.Handler, tok string) *httptest.ResponseRecorder {
			return doNpmRequest(r, http.MethodDelete, "/npm/main/left-pad/-/left-pad-1.0.0.tgz/-rev/"+currentRev(t, r, "left-pad"), tok, nil)
		}, map[string]int{pubOnly: 403, unpubOnly: 200, readOnly: 403, admin: 200}, rbac.PermissionNPMDelete, true},
		{"owner", func(t *testing.T, env *npmEnv, r http.Handler, tok string) *httptest.ResponseRecorder {
			return doNpmRequest(r, http.MethodPut, "/npm/main/left-pad/-rev/"+currentRev(t, r, "left-pad"), tok, []byte(`{"_id":"left-pad","maintainers":[{"name":"a"}]}`))
		}, map[string]int{pubOnly: 501, unpubOnly: 403, readOnly: 403, admin: 501}, rbac.PermissionNPMPublish, true},
		{"star", func(t *testing.T, env *npmEnv, r http.Handler, tok string) *httptest.ResponseRecorder {
			return doNpmRequest(r, http.MethodPut, "/npm/main/left-pad", tok, []byte(`{"_id":"left-pad","users":{"a":true}}`))
		}, map[string]int{pubOnly: 501, unpubOnly: 403, readOnly: 403, admin: 501}, rbac.PermissionNPMPublish, true},
		{"access", func(t *testing.T, env *npmEnv, r http.Handler, tok string) *httptest.ResponseRecorder {
			return doNpmRequest(r, http.MethodPost, "/npm/main/-/package/left-pad/access", tok, []byte(`{"access":"public"}`))
		}, map[string]int{pubOnly: 501, unpubOnly: 403, readOnly: 403, admin: 501}, rbac.PermissionNPMPublish, true},
		{"stage", func(t *testing.T, env *npmEnv, r http.Handler, tok string) *httptest.ResponseRecorder {
			return doNpmRequest(r, http.MethodPost, "/npm/main/-/stage/package/left-pad", tok, []byte(`{}`))
		}, map[string]int{pubOnly: 501, unpubOnly: 403, readOnly: 403, admin: 501}, rbac.PermissionNPMPublish, true},
	}
	tokens := map[string]string{pubOnly: "publish only", unpubOnly: "unpublish only", readOnly: "read only", admin: "admin"}

	for _, rt := range routes {
		for token, label := range tokens {
			t.Run(rt.name+"/"+label, func(t *testing.T) {
				env := newNpmEnv(t)
				router := api.NewRouter(env.deps)
				publishVersions(t, router, "left-pad", "1.0.0", "1.1.0")
				before := currentRev(t, router, "left-pad")

				rec := rt.do(t, env, router, token)
				want := rt.want[token]
				if rec.Code != want {
					t.Fatalf("status = %d, want %d (%s)", rec.Code, want, rec.Body.String())
				}
				if want == http.StatusForbidden {
					if msg := errorBody(t, rec); !strings.Contains(msg, string(rt.wantPerm)) {
						t.Fatalf("403 error %q does not name %s", msg, rt.wantPerm)
					}
					if got := versionsOf(t, env, "left-pad"); len(got) != 2 {
						t.Fatalf("a refused request changed the versions: %v", got)
					}
					if currentRev(t, router, "left-pad") != before {
						t.Fatal("a refused request changed the revision")
					}
					pkg, _ := env.packages.GetPackage(t.Context(), "t1", hostedID, "left-pad")
					if len(pkg.DistTags) != 1 || pkg.DistTags["latest"] != "1.1.0" {
						t.Fatalf("a refused request changed the dist-tags: %v", pkg.DistTags)
					}
				}
			})
		}
	}
}

// A token that may only unpublish still reads (any valid token reads).
func TestWrite_ReadsNeedThePullPermission(t *testing.T) {
	env := newNpmEnv(t)
	router := api.NewRouter(env.deps)
	publishVersions(t, router, "left-pad", "1.0.0")
	for _, path := range []string{"/npm/main/left-pad", "/npm/main/left-pad/-/left-pad-1.0.0.tgz", "/npm/main/-/package/left-pad/dist-tags"} {
		for _, tok := range []string{"kurra_test", tokenUnpublish, tokenReadOnly, tokenAdmin} {
			if rec := doNpmRequest(router, http.MethodGet, path, tok, nil); rec.Code != http.StatusOK {
				t.Fatalf("GET %s with %s: status = %d", path, tok, rec.Code)
			}
		}
		// Publishing is no licence to read.
		if rec := doNpmRequest(router, http.MethodGet, path, tokenNoPull, nil); rec.Code != http.StatusForbidden {
			t.Fatalf("GET %s without %s: status = %d, want 403", path, rbac.PermissionNPMPull, rec.Code)
		}
	}
	if rec := doNpmRequest(router, http.MethodGet, "/npm/main/left-pad", "bogus", nil); rec.Code != http.StatusUnauthorized {
		t.Fatalf("invalid token: status = %d, want 401", rec.Code)
	}
	for _, method := range []string{http.MethodPut, http.MethodDelete} {
		if rec := doNpmRequest(router, method, "/npm/main/left-pad/-rev/1-x", "bogus", nil); rec.Code != http.StatusUnauthorized {
			t.Fatalf("%s with an invalid token: status = %d, want 401", method, rec.Code)
		}
	}
}

// Every route that names a package works for a scoped one, whether npm
// encodes the slash ("@acme%2fwidget") or not.
func TestWrite_ScopedNamesOnEveryRoute(t *testing.T) {
	for _, tc := range []struct{ label, escape string }{
		{"encoded slash", "@acme%2fwidget"},
		{"plain slash", "@acme/widget"},
	} {
		t.Run(tc.label, func(t *testing.T) {
			env := newNpmEnv(t)
			router := api.NewRouter(env.deps)
			base := "/npm/main/" + tc.escape
			tagBase := "/npm/main/-/package/" + tc.escape + "/dist-tags"
			do := func(method, path, token string, body []byte, want int) *httptest.ResponseRecorder {
				t.Helper()
				rec := doNpmRequest(router, method, path, token, body)
				if rec.Code != want {
					t.Fatalf("%s %s: status = %d, want %d (%s)", method, path, rec.Code, want, rec.Body.String())
				}
				return rec
			}
			rev := func() string { return currentRevIn(t, router, "main", tc.escape) }

			for _, v := range []string{"1.0.0", "1.1.0", "1.2.0"} {
				do(http.MethodPut, base, "kurra_test", buildNpmPublishBody("@acme/widget", v, "b-"+v), 201)
			}
			do(http.MethodGet, base, "kurra_test", nil, 200)
			do(http.MethodGet, tagBase, "kurra_test", nil, 200)
			do(http.MethodPut, tagBase+"/beta", "kurra_test", []byte(`"1.0.0"`), 200)
			do(http.MethodDelete, tagBase+"/beta", "kurra_test", nil, 200)

			dep, _ := json.Marshal(map[string]any{"_rev": rev(), "versions": map[string]any{"1.0.0": map[string]any{"deprecated": "old"}}})
			do(http.MethodPut, base, "kurra_test", dep, 200)
			v, err := env.packages.GetVersion(t.Context(), "t1", hostedID, "@acme/widget", "1.0.0")
			if err != nil || v.Deprecated != "old" {
				t.Fatalf("deprecate did not reach @acme/widget: %+v, %v", v, err)
			}

			do(http.MethodPut, base+"/-rev/"+rev(), "kurra_test", []byte(`{"_id":"@acme/widget","maintainers":[]}`), 501)
			do(http.MethodPost, "/npm/main/-/package/"+tc.escape+"/access", "kurra_test", []byte(`{}`), 501)
			do(http.MethodPost, "/npm/main/-/stage/package/"+tc.escape, "kurra_test", []byte(`{}`), 501)
			do(http.MethodPut, base, "kurra_test", []byte(`{"_id":"@acme/widget","users":{"a":true}}`), 501)
			if got := versionsOf(t, env, "@acme/widget"); len(got) != 3 {
				t.Fatalf("versions = %v after the refused commands", got)
			}

			// Unpublish one version, then acknowledge its tarball.
			r := rev()
			do(http.MethodPut, base+"/-rev/"+r, tokenUnpublish, packumentBody("@acme/widget", r, map[string]string{"latest": "1.2.0"}, "1.1.0", "1.2.0"), 200)
			if got := versionsOf(t, env, "@acme/widget"); len(got) != 2 {
				t.Fatalf("versions = %v, want 1.1.0 and 1.2.0", got)
			}
			do(http.MethodDelete, base+"/-/widget-1.0.0.tgz/-rev/"+rev(), tokenUnpublish, nil, 200)
			if got := versionsOf(t, env, "@acme/widget"); len(got) != 2 {
				t.Fatalf("the acknowledgement changed the versions: %v", got)
			}

			do(http.MethodDelete, base+"/-rev/"+rev(), tokenUnpublish, nil, 200)
			if got := versionsOf(t, env, "@acme/widget"); got != nil {
				t.Fatalf("versions = %v after the whole-package unpublish", got)
			}
		})
	}
}

// Audit events record every write through the governance seam, refused
// attempts included, with the registry, package, version, actor and outcome.
func TestWrite_AuditEvents(t *testing.T) {
	env := newNpmEnv(t)
	router := api.NewRouter(env.deps)
	publishVersions(t, router, "@acme/widget", "1.0.0", "1.1.0")

	do := func(method, path, token string, body []byte) {
		doNpmRequest(router, method, path, token, body)
	}
	rev := func() string { return currentRev(t, router, "@acme%2fwidget") }

	dep, _ := json.Marshal(map[string]any{"_rev": rev(), "versions": map[string]any{"1.0.0": map[string]any{"deprecated": "old"}}})
	do(http.MethodPut, "/npm/main/@acme%2fwidget", "kurra_test", dep)
	do(http.MethodPut, "/npm/main/-/package/@acme%2fwidget/dist-tags/beta", "kurra_test", []byte(`"1.0.0"`))
	do(http.MethodDelete, "/npm/main/-/package/@acme%2fwidget/dist-tags/beta", "kurra_test", nil)

	// Refused: owner, star, access, stage, no permission, stale revision.
	r := rev()
	do(http.MethodPut, "/npm/main/@acme%2fwidget/-rev/"+r, "kurra_test", []byte(`{"_id":"@acme/widget","maintainers":[]}`))
	do(http.MethodPut, "/npm/main/@acme%2fwidget", "kurra_test", []byte(`{"_id":"@acme/widget","users":{"a":true}}`))
	do(http.MethodPost, "/npm/main/-/package/@acme%2fwidget/access", "kurra_test", []byte(`{}`))
	do(http.MethodPost, "/npm/main/-/stage/package/@acme%2fwidget", "kurra_test", []byte(`{}`))
	do(http.MethodDelete, "/npm/main/@acme%2fwidget/-rev/"+r, "kurra_test", nil)
	do(http.MethodPut, "/npm/main/@acme%2fwidget/-rev/"+r, tokenReadOnly, packumentBody("@acme/widget", r, nil, "1.1.0"))
	do(http.MethodDelete, "/npm/main/@acme%2fwidget/-rev/1-stale", tokenAdmin, nil)
	stale := "1-0000"
	do(http.MethodPut, "/npm/main/@acme%2fwidget/-rev/"+stale, tokenAdmin, packumentBody("@acme/widget", stale, nil, "1.1.0"))

	// Removals.
	r = rev()
	do(http.MethodPut, "/npm/main/@acme%2fwidget/-rev/"+r, tokenAdmin, packumentBody("@acme/widget", r, map[string]string{"latest": "1.1.0"}, "1.1.0"))
	do(http.MethodDelete, "/npm/main/@acme%2fwidget/-rev/"+rev(), tokenAdmin, nil)

	type want struct {
		action string
		meta   map[string]any
		reason string
	}
	events := env.audits.all()
	for _, w := range []want{
		{action: audit.ActionHostedPublish, meta: map[string]any{"version": "1.0.0", "outcome": "success"}},
		{action: audit.ActionHostedPublish, meta: map[string]any{"version": "1.1.0", "outcome": "success"}},
		{action: audit.ActionHostedDeprecate, meta: map[string]any{"outcome": "success"}},
		{action: audit.ActionHostedDistTag, meta: map[string]any{"outcome": "success", "change": "add", "tag": "beta"}},
		{action: audit.ActionHostedDistTag, meta: map[string]any{"outcome": "success", "change": "remove", "tag": "beta"}},
		{action: audit.ActionHostedRefused, meta: map[string]any{"outcome": "unsupported", "operation": "owner"}},
		{action: audit.ActionHostedRefused, meta: map[string]any{"outcome": "unsupported", "operation": "star"}},
		{action: audit.ActionHostedRefused, meta: map[string]any{"outcome": "unsupported", "operation": "access"}},
		{action: audit.ActionHostedRefused, meta: map[string]any{"outcome": "unsupported", "operation": "stage"}},
		{
			action: audit.ActionHostedRefused, meta: map[string]any{"outcome": "refused", "operation": "unpublish package", "status": 403},
			reason: "this action needs the " + string(rbac.PermissionNPMDelete) + " permission",
		},
		{action: audit.ActionHostedRefused, meta: map[string]any{"outcome": "conflict", "operation": "unpublish package", "status": 409}},
		{action: audit.ActionHostedRefused, meta: map[string]any{"outcome": "conflict", "operation": "unpublish version", "status": 409}},
		{action: audit.ActionHostedDelete, meta: map[string]any{"version": "1.0.0", "outcome": "success", "scope": "version", "state": "removed"}},
		{action: audit.ActionHostedDelete, meta: map[string]any{"outcome": "success", "scope": "package", "state": "removed", "versions": []string{"1.1.0"}}},
	} {
		found := false
		for _, e := range events {
			if e.Action == w.action && metaHas(e, w.meta) && (w.reason == "" || metaContains(e, "reason", w.reason)) {
				found = true
				if !metaHas(e, map[string]any{"registry_id": hostedID, "name": "@acme/widget"}) || e.TenantID != "t1" || e.Actor == "" {
					t.Errorf("event %+v lacks the registry id, package, tenant or actor", e)
				}
				if !strings.HasPrefix(e.Artifact, "npm/main/@acme/widget") {
					t.Errorf("event artifact = %q", e.Artifact)
				}
			}
		}
		if !found {
			t.Errorf("no %s event with %v in:\n%s", w.action, w.meta, dumpEvents(events))
		}
	}

	// The refused unpublish for a missing permission is attributed to the
	// publisher; the reader token's attempt is attributed to it.
	for _, actor := range []string{"user-member", "user-reader", "user-admin"} {
		found := false
		for _, e := range events {
			found = found || e.Actor == actor
		}
		if !found {
			t.Errorf("no event for actor %s", actor)
		}
	}
}

func dumpEvents(events []audit.Event) string {
	var b strings.Builder
	for _, e := range events {
		meta, _ := json.Marshal(e.Metadata)
		b.WriteString(e.Actor + " " + e.Action + " " + string(meta) + "\n")
	}
	return b.String()
}

// Concurrent first publishes of different versions of one new package all
// succeed against the real store (the second used to hit an untranslated
// unique violation and answer 502), and a publish whose dist-tag cannot be
// applied leaves no version behind: tags and version are one transaction.
func TestWrite_PostgresPublishDistTagsAndFirstPublishRace(t *testing.T) {
	env := newPostgresNpmEnv(t)
	router := api.NewRouter(env.deps)

	const n = 6
	codes := make([]int, n)
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			version := "1.0." + string(rune('0'+i))
			<-start
			codes[i] = doNpmRequest(router, http.MethodPut, "/npm/main/race-pad", "kurra_test", buildNpmPublishBody("race-pad", version, "bytes-"+version)).Code
		}()
	}
	close(start)
	wg.Wait()
	for i, c := range codes {
		if c != http.StatusCreated {
			t.Fatalf("publisher %d: status = %d, want 201 (all codes %v)", i, c, codes)
		}
	}
	store, tenantID, registryID := env.store()
	if pkg, err := store.GetPackage(t.Context(), tenantID, registryID, "race-pad"); err != nil || pkg.Rev != n || pkg.DistTags["latest"] == "" {
		t.Fatalf("package = %+v, %v; want rev %d and a latest tag", pkg, err, n)
	}

	// A dist-tag naming a version that does not exist fails the publish.
	publishVersions(t, router, "left-pad", "1.0.0")
	before := currentRev(t, router, "left-pad")
	body := buildNpmPublishBodyTags("left-pad", "1.1.0", "bytes", map[string]string{"latest": "1.1.0", "next": "9.9.9"})
	rec := doNpmRequest(router, http.MethodPut, "/npm/main/left-pad", "kurra_test", body)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("publish with a dangling dist-tag: status = %d, want 400 (%s)", rec.Code, rec.Body.String())
	}
	errorBody(t, rec)
	if got := versionsOf(t, env, "left-pad"); len(got) != 1 {
		t.Fatalf("versions = %v: the failed publish left a version", got)
	}
	if currentRev(t, router, "left-pad") != before {
		t.Fatal("the failed publish changed the revision")
	}
	if rec := doNpmRequest(router, http.MethodGet, "/npm/main/left-pad/-/left-pad-1.1.0.tgz", "kurra_test", nil); rec.Code != http.StatusNotFound {
		t.Fatalf("the failed publish left a servable tarball: %d", rec.Code)
	}
}

func buildNpmPublishBodyTags(name, version, content string, tags map[string]string) []byte {
	var doc map[string]any
	_ = json.Unmarshal(buildNpmPublishBody(name, version, content), &doc)
	doc["dist-tags"] = tags
	out, _ := json.Marshal(doc)
	return out
}
