package npmhosted_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/auth/authtest"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/storage"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

// routerAs is a router over env's registries and stores for another token.
func (e *npmEnv) routerAs(token string, p auth.Principal) http.Handler {
	deps := e.deps
	deps.Tokens = authtest.NewTokenStore(map[string]auth.Principal{token: p})
	return api.NewRouter(deps)
}

func member(tenantID string) auth.Principal {
	return auth.Principal{TenantID: tenantID, UserID: "user-" + tenantID, Role: tenancy.RolePublisher, RoleID: string(tenancy.RolePublisher)}
}

// currentRev is the "_rev" the registry reports for a package, read the way
// npm does before it writes: ?write=true with the abbreviated Accept.
func currentRev(t *testing.T, router http.Handler, name string) string {
	t.Helper()
	return currentRevIn(t, router, hostedSlug, name)
}

func currentRevIn(t *testing.T, router http.Handler, slug, name string) string {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "/npm/"+slug+"/"+name+"?write=true", nil)
	req.Header.Set("Authorization", "Bearer kurra_test")
	req.Header.Set("Accept", "application/vnd.npm.install-v1+json; q=1.0, application/json; q=0.8, */*")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	var doc struct {
		Rev string `json:"_rev"`
	}
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &doc) != nil || doc.Rev == "" {
		t.Fatalf("GET %s?write=true: status = %d, body = %s", name, rec.Code, rec.Body.String())
	}
	return doc.Rev
}

func getPackument(t *testing.T, router http.Handler, path, token string) map[string]any {
	t.Helper()
	rec := doNpmRequest(router, http.MethodGet, path, token, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET %s: status = %d, body = %s", path, rec.Code, rec.Body.String())
	}
	var doc map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &doc); err != nil {
		t.Fatalf("GET %s: invalid JSON: %v", path, err)
	}
	return doc
}

func tarballURL(t *testing.T, doc map[string]any, version string) string {
	t.Helper()
	dist := doc["versions"].(map[string]any)[version].(map[string]any)["dist"].(map[string]any)
	return dist["tarball"].(string)
}

// The same package name in two hosted registries of one tenant is two
// independent packages: different content, and removing one leaves the other.
func TestHostedRegistries_SameNameInTwoRegistriesIsIndependent(t *testing.T) {
	env := newNpmEnv(t)
	other := env.addHosted("t1", "other")
	router := api.NewRouter(env.deps)

	for path, body := range map[string]string{
		"/npm/main/left-pad":  "bytes-in-main",
		"/npm/other/left-pad": "bytes-in-other",
	} {
		rec := doNpmRequest(router, http.MethodPut, path, "kurra_test", buildNpmPublishBody("left-pad", "1.0.0", body))
		if rec.Code != http.StatusCreated {
			t.Fatalf("PUT %s: status = %d, body = %s", path, rec.Code, rec.Body.String())
		}
	}

	for path, want := range map[string]string{
		"/npm/main/left-pad/-/left-pad-1.0.0.tgz":  "bytes-in-main",
		"/npm/other/left-pad/-/left-pad-1.0.0.tgz": "bytes-in-other",
	} {
		rec := doNpmRequest(router, http.MethodGet, path, "kurra_test", nil)
		if rec.Code != http.StatusOK || rec.Body.String() != want {
			t.Fatalf("GET %s: status = %d, body = %q, want %q", path, rec.Code, rec.Body.String(), want)
		}
	}
	mainDoc := getPackument(t, router, "/npm/main/left-pad", "kurra_test")
	otherDoc := getPackument(t, router, "/npm/other/left-pad", "kurra_test")
	if tarballURL(t, mainDoc, "1.0.0") == tarballURL(t, otherDoc, "1.0.0") {
		t.Fatal("both registries advertise the same tarball URL")
	}

	// A dist-tag set in one registry does not appear in the other.
	rec := doNpmRequest(router, http.MethodPut, "/npm/other/-/package/left-pad/dist-tags/beta", "kurra_test", []byte(`"1.0.0"`))
	if rec.Code != http.StatusOK {
		t.Fatalf("dist-tag add: status = %d, body = %s", rec.Code, rec.Body.String())
	}
	if _, ok := getPackument(t, router, "/npm/main/left-pad", "kurra_test")["dist-tags"].(map[string]any)["beta"]; ok {
		t.Fatal("dist-tag set in registry other shows in registry main")
	}

	// Unpublishing in one leaves the other serving.
	rec = doNpmRequest(router, http.MethodDelete, "/npm/other/left-pad/-rev/"+currentRevIn(t, router, "other", "left-pad"), tokenAdmin, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("unpublish in other: status = %d, body = %s", rec.Code, rec.Body.String())
	}
	if rec := doNpmRequest(router, http.MethodGet, "/npm/other/left-pad", "kurra_test", nil); rec.Code != http.StatusNotFound {
		t.Fatalf("package still served from other after unpublish: %d", rec.Code)
	}
	if rec := doNpmRequest(router, http.MethodGet, "/npm/main/left-pad/-/left-pad-1.0.0.tgz", "kurra_test", nil); rec.Code != http.StatusOK || rec.Body.String() != "bytes-in-main" {
		t.Fatalf("main lost its package: %d %q", rec.Code, rec.Body.String())
	}
	if _, err := env.packages.GetVersion(t.Context(), "t1", other.ID, "left-pad", "1.0.0"); err == nil {
		t.Fatal("unpublished version is still ready in other")
	}
}

// The same slug in another tenant is another registry: neither tenant can see
// or touch the other's packages.
func TestHostedRegistries_SameSlugInAnotherTenantIsIsolated(t *testing.T) {
	env := newNpmEnv(t)
	otherTenantReg := env.addHosted("t2", hostedSlug)
	t1 := api.NewRouter(env.deps)
	t2 := env.routerAs("tok2", member("t2"))

	rec := doNpmRequest(t1, http.MethodPut, "/npm/main/left-pad", "kurra_test", buildNpmPublishBody("left-pad", "1.0.0", "t1-bytes"))
	if rec.Code != http.StatusCreated {
		t.Fatalf("t1 publish: status = %d, body = %s", rec.Code, rec.Body.String())
	}
	if rec := doNpmRequest(t2, http.MethodGet, "/npm/main/left-pad", "tok2", nil); rec.Code != http.StatusNotFound {
		t.Fatalf("t2 sees t1's package: status = %d", rec.Code)
	}
	rec = doNpmRequest(t2, http.MethodPut, "/npm/main/left-pad", "tok2", buildNpmPublishBody("left-pad", "1.0.0", "t2-bytes"))
	if rec.Code != http.StatusCreated {
		t.Fatalf("t2 publishes the same name and version: status = %d, body = %s", rec.Code, rec.Body.String())
	}
	if rec := doNpmRequest(t1, http.MethodGet, "/npm/main/left-pad/-/left-pad-1.0.0.tgz", "kurra_test", nil); rec.Body.String() != "t1-bytes" {
		t.Fatalf("t1's tarball was replaced: %q", rec.Body.String())
	}
	if rec := doNpmRequest(t2, http.MethodGet, "/npm/main/left-pad/-/left-pad-1.0.0.tgz", "tok2", nil); rec.Body.String() != "t2-bytes" {
		t.Fatalf("t2's tarball: %q", rec.Body.String())
	}
	if _, err := env.packages.GetPackage(t.Context(), "t1", otherTenantReg.ID, "left-pad"); err == nil {
		t.Fatal("t1 can read a package through t2's registry id")
	}
}

// A removed registry answers 404 for reads and writes alike.
func TestHostedRegistries_RemovedRegistryIs404(t *testing.T) {
	env := newNpmEnv(t)
	router := api.NewRouter(env.deps)
	if rec := doNpmRequest(router, http.MethodPut, "/npm/main/left-pad", "kurra_test", buildNpmPublishBody("left-pad", "1.0.0", "v1")); rec.Code != http.StatusCreated {
		t.Fatalf("publish: status = %d", rec.Code)
	}
	env.resolver.Invalidate(env.regs.remove(hostedID))

	for _, tc := range []struct{ method, path string }{
		{http.MethodGet, "/npm/main/left-pad"},
		{http.MethodGet, "/npm/main/left-pad/-/left-pad-1.0.0.tgz"},
		{http.MethodPut, "/npm/main/left-pad"},
		{http.MethodDelete, "/npm/main/left-pad/-rev/1-kurra"},
	} {
		rec := doNpmRequest(router, tc.method, tc.path, "kurra_test", buildNpmPublishBody("left-pad", "1.1.0", "v2"))
		if rec.Code != http.StatusNotFound {
			t.Fatalf("%s %s: status = %d, want 404", tc.method, tc.path, rec.Code)
		}
		var body map[string]string
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || body["error"] == "" {
			t.Fatalf("%s %s: want the npm {\"error\": ...} body, got %q", tc.method, tc.path, rec.Body.String())
		}
	}
}

// A hosted registry never falls through to the public mirror, even for a
// name the mirror has, and even when a hosted lookup finds nothing.
func TestHostedRegistries_NeverFallsThroughToTheMirror(t *testing.T) {
	var hits atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		_, _ = w.Write([]byte(`{"name":"lodash","versions":{}}`))
	}))
	defer upstream.Close()

	env := newNpmEnv(t)
	env.regs.add(registries.Registry{TenantID: "t1", Ecosystem: ecosystem.NPM, Kind: registries.KindMirror, Slug: "local-mirror", DisplayName: "local", UpstreamURL: upstream.URL})
	router := api.NewRouter(env.deps)

	for _, path := range []string{
		"/npm/main/lodash",
		"/npm/main/lodash/-/lodash-4.17.21.tgz",
		"/npm/main/-/package/lodash/dist-tags",
	} {
		rec := doNpmRequest(router, http.MethodGet, path, "kurra_test", nil)
		if rec.Code != http.StatusNotFound {
			t.Fatalf("GET %s: status = %d, want 404 (body: %s)", path, rec.Code, rec.Body.String())
		}
	}
	// The mirror registry of the same tenant does reach it.
	if rec := doNpmRequest(router, http.MethodGet, "/npm/local-mirror/lodash", "kurra_test", nil); rec.Code != http.StatusOK {
		t.Fatalf("mirror registry: status = %d, body = %s", rec.Code, rec.Body.String())
	}
	if got := hits.Load(); got != 1 {
		t.Fatalf("upstream hits = %d, want 1 (the mirror request only)", got)
	}
}

// Generated tarball URLs carry the registry prefix and the configured public
// base URL, whatever Host the request came with.
func TestHostedRegistries_TarballURLHasRegistryPrefix(t *testing.T) {
	env := newNpmEnv(t)
	router := api.NewRouter(env.deps)

	for _, tc := range []struct{ name, escaped, want string }{
		{"left-pad", "left-pad", "https://kurra.example.com/npm/main/left-pad/-/left-pad-1.0.0.tgz"},
		{"@acme/bar", "@acme%2fbar", "https://kurra.example.com/npm/main/@acme/bar/-/bar-1.0.0.tgz"},
	} {
		rec := doNpmRequest(router, http.MethodPut, "/npm/main/"+tc.escaped, "kurra_test", buildNpmPublishBody(tc.name, "1.0.0", "bytes"))
		if rec.Code != http.StatusCreated {
			t.Fatalf("publish %s: status = %d, body = %s", tc.name, rec.Code, rec.Body.String())
		}

		req := httptest.NewRequest(http.MethodGet, "/npm/main/"+tc.escaped, nil)
		req.Host = "evil.example"
		req.Header.Set("Authorization", "Bearer kurra_test")
		req.Header.Set("X-Forwarded-Proto", "http")
		rec = httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		var doc map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &doc); err != nil {
			t.Fatalf("packument of %s: %v (%s)", tc.name, err, rec.Body.String())
		}
		got := tarballURL(t, doc, "1.0.0")
		if got != tc.want {
			t.Fatalf("tarball URL of %s = %q, want %q", tc.name, got, tc.want)
		}

		// The advertised URL, taken back to a path, downloads the tarball.
		path := strings.TrimPrefix(got, "https://kurra.example.com")
		rec = doNpmRequest(router, http.MethodGet, path, "kurra_test", nil)
		if rec.Code != http.StatusOK || rec.Body.String() != "bytes" {
			t.Fatalf("GET %s: status = %d, body = %q", path, rec.Code, rec.Body.String())
		}
	}
}

type purgeStore struct{ regs *fakeRegistries }

func (p purgeStore) MarkPurged(_ context.Context, _, id string) (registries.Registry, error) {
	return p.regs.remove(id), nil
}

func (purgeStore) MarkContentDeleted(context.Context, string, string) (registries.Registry, error) {
	return registries.Registry{}, nil
}

// Tarballs live under the registry's storage prefix, so the registry purge
// deletes them and touches nothing of another registry.
func TestHostedRegistries_TarballsLiveUnderRegistryPrefixAndPurgeDeletesThem(t *testing.T) {
	env := newNpmEnv(t)
	other := env.addHosted("t1", "other")
	router := api.NewRouter(env.deps)
	for _, path := range []string{"/npm/main/left-pad", "/npm/other/left-pad"} {
		if rec := doNpmRequest(router, http.MethodPut, path, "kurra_test", buildNpmPublishBody("left-pad", "1.0.0", "bytes")); rec.Code != http.StatusCreated {
			t.Fatalf("PUT %s: status = %d", path, rec.Code)
		}
	}
	mainKey := registries.StoragePrefix(hostedID) + "npm/left-pad/left-pad-1.0.0.tgz"
	otherKey := registries.StoragePrefix(other.ID) + "npm/left-pad/left-pad-1.0.0.tgz"
	for _, key := range []string{mainKey, otherKey} {
		if ok, err := env.blobs.Exists(t.Context(), key); err != nil || !ok {
			t.Fatalf("object %s missing: exists=%v err=%v", key, ok, err)
		}
	}
	if env.blobs.Len() != 2 {
		t.Fatalf("stored objects = %d, want 2 (nothing outside the registry prefixes)", env.blobs.Len())
	}

	main, _ := env.regs.FindBySlug(t.Context(), "t1", ecosystem.NPM, hostedSlug)
	purger := registries.Purger{
		Store:   purgeStore{env.regs},
		Content: func(context.Context, string) (storage.Store, error) { return env.blobs, nil },
	}
	if _, deleted, err := purger.Purge(t.Context(), main); err != nil || deleted != 1 {
		t.Fatalf("Purge: deleted=%d err=%v, want 1 object deleted", deleted, err)
	}
	if ok, _ := env.blobs.Exists(t.Context(), mainKey); ok {
		t.Fatal("purge left the registry's tarball behind")
	}
	if ok, _ := env.blobs.Exists(t.Context(), otherKey); !ok {
		t.Fatal("purge deleted another registry's tarball")
	}
}

// Token permissions are enforced on every route: a reader token reads but
// can neither publish, deprecate, tag nor unpublish.
func TestHostedRegistries_ReaderTokenCanReadButNotWrite(t *testing.T) {
	env := newNpmEnv(t)
	router := api.NewRouter(env.deps)
	if rec := doNpmRequest(router, http.MethodPut, "/npm/main/left-pad", "kurra_test", buildNpmPublishBody("left-pad", "1.0.0", "v1")); rec.Code != http.StatusCreated {
		t.Fatalf("publish: status = %d", rec.Code)
	}
	reader := env.routerAs("tok-ro", auth.Principal{TenantID: "t1", Role: tenancy.RoleReader, RoleID: string(tenancy.RoleReader)})

	for _, path := range []string{"/npm/main/left-pad", "/npm/main/left-pad/-/left-pad-1.0.0.tgz", "/npm/main/-/package/left-pad/dist-tags"} {
		if rec := doNpmRequest(reader, http.MethodGet, path, "tok-ro", nil); rec.Code != http.StatusOK {
			t.Fatalf("reader GET %s: status = %d, want 200", path, rec.Code)
		}
	}
	for _, tc := range []struct{ method, path string }{
		{http.MethodPut, "/npm/main/left-pad"},
		{http.MethodPut, "/npm/main/-/package/left-pad/dist-tags/beta"},
		{http.MethodDelete, "/npm/main/-/package/left-pad/dist-tags/latest"},
		{http.MethodDelete, "/npm/main/left-pad/-rev/1-kurra"},
		{http.MethodPut, "/npm/main/left-pad/-rev/1-kurra"},
	} {
		rec := doNpmRequest(reader, tc.method, tc.path, "tok-ro", buildNpmPublishBody("left-pad", "1.1.0", "v2"))
		if rec.Code != http.StatusForbidden {
			t.Fatalf("reader %s %s: status = %d, want 403", tc.method, tc.path, rec.Code)
		}
	}
	if rec := doNpmRequest(router, http.MethodGet, "/npm/main/left-pad", "kurra_test", nil); rec.Code != http.StatusOK {
		t.Fatalf("package changed by refused writes: %d", rec.Code)
	}
}

// The store records who published, and the canonical version key a later
// publish of another spelling would collide with.
func TestHostedRegistries_PublishRecordsPublisherAndVersionKey(t *testing.T) {
	env := newNpmEnv(t)
	router := env.routerAs("kurra_test", member("t1"))
	if rec := doNpmRequest(router, http.MethodPut, "/npm/main/left-pad", "kurra_test", buildNpmPublishBody("left-pad", "1.0.0-beta.1", "v1")); rec.Code != http.StatusCreated {
		t.Fatalf("publish: status = %d, body = %s", rec.Code, rec.Body.String())
	}
	v, err := env.packages.GetVersion(t.Context(), "t1", hostedID, "left-pad", "1.0.0-beta.1")
	if err != nil {
		t.Fatal(err)
	}
	if v.PublishedBy != "user-t1" || v.VersionKey == "" {
		t.Fatalf("version = %+v, want PublishedBy user-t1 and a version key", v)
	}

	rec := doNpmRequest(router, http.MethodPut, "/npm/main/left-pad", "kurra_test", buildNpmPublishBody("left-pad", "not-a-version", "v2"))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("publish of a non-semver version: status = %d, want 400 (body: %s)", rec.Code, rec.Body.String())
	}
}

// Unpublishing a scoped package arrives with the scope's slash in the path
// ("@acme/widget/-rev/..."), whether npm encodes it or not.
func TestHostedRegistries_ScopedUnpublish(t *testing.T) {
	env := newNpmEnv(t)
	router := api.NewRouter(env.deps)
	for _, v := range []string{"1.0.0", "1.1.0"} {
		if rec := doNpmRequest(router, http.MethodPut, "/npm/main/@acme%2fwidget", "kurra_test", buildNpmPublishBody("@acme/widget", v, "bytes-"+v)); rec.Code != http.StatusCreated {
			t.Fatalf("publish %s: status = %d, body = %s", v, rec.Code, rec.Body.String())
		}
	}

	body, _ := json.Marshal(map[string]any{
		"_id": "@acme/widget", "name": "@acme/widget",
		"dist-tags": map[string]string{"latest": "1.0.0"},
		"versions":  map[string]any{"1.0.0": map[string]any{"name": "@acme/widget", "version": "1.0.0"}},
	})
	if rec := doNpmRequest(router, http.MethodPut, "/npm/main/@acme%2fwidget/-rev/"+currentRev(t, router, "@acme%2fwidget"), tokenAdmin, body); rec.Code != http.StatusOK {
		t.Fatalf("scoped unpublish: status = %d, body = %s", rec.Code, rec.Body.String())
	}
	if _, err := env.packages.GetVersion(t.Context(), "t1", hostedID, "@acme/widget", "1.1.0"); err == nil {
		t.Fatal("1.1.0 still exists after the unpublish")
	}
	if _, err := env.packages.GetVersion(t.Context(), "t1", hostedID, "@acme/widget", "1.0.0"); err != nil {
		t.Fatalf("1.0.0 lost: %v", err)
	}

	if rec := doNpmRequest(router, http.MethodDelete, "/npm/main/@acme/widget/-rev/"+currentRev(t, router, "@acme/widget"), tokenAdmin, nil); rec.Code != http.StatusOK {
		t.Fatalf("scoped whole-package DELETE: status = %d, body = %s", rec.Code, rec.Body.String())
	}
	if rec := doNpmRequest(router, http.MethodGet, "/npm/main/@acme%2fwidget", "kurra_test", nil); rec.Code != http.StatusNotFound {
		t.Fatalf("packument after its last version was unpublished: status = %d, want 404", rec.Code)
	}
}
