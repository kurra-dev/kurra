package mavenhosted_test

import (
	"bytes"
	"context"
	"crypto/sha1" //nolint:gosec // verifying kurra's own server-computed checksum, not doing anything security-sensitive
	"encoding/hex"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/entitlement"
	"github.com/kurra-dev/kurra/internal/mavenhosted"
	"github.com/kurra-dev/kurra/internal/mavenpackage"
	"github.com/kurra-dev/kurra/internal/ratelimit"
	"github.com/kurra-dev/kurra/internal/rbac/rbactest"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/registry/maven"
	"github.com/kurra-dev/kurra/internal/storage/memstore"
	"github.com/kurra-dev/kurra/internal/tenancy"
	"github.com/kurra-dev/kurra/internal/usage"
)

// fakeMavenPackageStore is an in-memory mavenpackage.Store, keyed by
// tenantID+groupID+artifactID.
type fakeMavenPackageStore struct {
	mu       sync.Mutex
	packages map[string]*mavenpackage.Package
	versions map[string]map[string]time.Time         // pkgKey -> version -> createdAt
	files    map[string]map[string]mavenpackage.File // pkgKey -> path -> File
}

func newFakeMavenPackageStore() *fakeMavenPackageStore {
	return &fakeMavenPackageStore{
		packages: make(map[string]*mavenpackage.Package),
		versions: make(map[string]map[string]time.Time),
		files:    make(map[string]map[string]mavenpackage.File),
	}
}

func mavenPkgKey(tenantID, groupID, artifactID string) string {
	return tenantID + "/" + groupID + ":" + artifactID
}

func (f *fakeMavenPackageStore) GetPackage(ctx context.Context, tenantID, groupID, artifactID string) (mavenpackage.Package, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	p, ok := f.packages[mavenPkgKey(tenantID, groupID, artifactID)]
	if !ok {
		return mavenpackage.Package{}, mavenpackage.ErrNotFound
	}
	return *p, nil
}

func (f *fakeMavenPackageStore) ListVersions(ctx context.Context, tenantID, groupID, artifactID string) ([]mavenpackage.Version, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	key := mavenPkgKey(tenantID, groupID, artifactID)
	if _, ok := f.packages[key]; !ok {
		return nil, mavenpackage.ErrNotFound
	}
	var out []mavenpackage.Version
	for v, createdAt := range f.versions[key] {
		out = append(out, mavenpackage.Version{Version: v, CreatedAt: createdAt})
	}
	return out, nil
}

func (f *fakeMavenPackageStore) GetFile(ctx context.Context, tenantID, groupID, artifactID, version, path string) (mavenpackage.File, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	key := mavenPkgKey(tenantID, groupID, artifactID)
	file, ok := f.files[key][path]
	if !ok {
		return mavenpackage.File{}, mavenpackage.ErrNotFound
	}
	return file, nil
}

func (f *fakeMavenPackageStore) PutFile(ctx context.Context, tenantID, groupID, artifactID, version string, file mavenpackage.File, store func(ctx context.Context) error) (mavenpackage.Package, mavenpackage.File, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	key := mavenPkgKey(tenantID, groupID, artifactID)
	if _, exists := f.files[key][file.Path]; exists {
		return mavenpackage.Package{}, mavenpackage.File{}, mavenpackage.ErrFileExists
	}
	// Holding f.mu across store stands in for the claim's row lock.
	if err := store(ctx); err != nil {
		return mavenpackage.Package{}, mavenpackage.File{}, err
	}
	p, ok := f.packages[key]
	if !ok {
		p = &mavenpackage.Package{ID: key, TenantID: tenantID, GroupID: groupID, ArtifactID: artifactID, CreatedAt: time.Now()}
		f.packages[key] = p
		f.versions[key] = map[string]time.Time{}
		f.files[key] = map[string]mavenpackage.File{}
	}
	if _, exists := f.versions[key][version]; !exists {
		f.versions[key][version] = time.Now()
	}
	file.CreatedAt = time.Now()
	f.files[key][file.Path] = file
	p.UpdatedAt = time.Now()
	return *p, file, nil
}

func (f *fakeMavenPackageStore) DeleteVersion(ctx context.Context, tenantID, groupID, artifactID, version string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	key := mavenPkgKey(tenantID, groupID, artifactID)
	if _, ok := f.versions[key][version]; !ok {
		return mavenpackage.ErrNotFound
	}
	delete(f.versions[key], version)
	// File.Path carries the version as one of its own "/"-separated
	// segments (mavenParsePath's own layout) — match on that rather than
	// tracking a separate version->paths index just for this fake.
	for path := range f.files[key] {
		if strings.Contains(path, "/"+version+"/") {
			delete(f.files[key], path)
		}
	}
	if len(f.versions[key]) == 0 {
		delete(f.packages, key)
	}
	return nil
}

var _ mavenpackage.Store = (*fakeMavenPackageStore)(nil)

type fakeTokenStore struct {
	validToken string
	principal  auth.Principal
}

func (f *fakeTokenStore) CreateToken(ctx context.Context, tenantID, name string, role tenancy.Role, createdBy string) (auth.Token, error) {
	return auth.Token{}, nil
}
func (f *fakeTokenStore) VerifyToken(ctx context.Context, plaintext string) (auth.Principal, error) {
	if plaintext != f.validToken {
		return auth.Principal{}, auth.ErrInvalidToken
	}
	return f.principal, nil
}
func (f *fakeTokenStore) RevokeToken(ctx context.Context, tenantID, id string) error { return nil }
func (f *fakeTokenStore) ListTokens(ctx context.Context, tenantID string, filter auth.TokenListFilter) (auth.TokenPage, error) {
	return auth.TokenPage{}, nil
}

type fakeUsageStore struct{}

func (f *fakeUsageStore) RecordRequest(ctx context.Context, tenantID, ecosystem string, bytes int64, hit bool) error {
	return nil
}
func (f *fakeUsageStore) TenantUsage(ctx context.Context, tenantID string) ([]usage.Counters, error) {
	return nil, nil
}

type fakeEntitlement struct{ licensed bool }

func (f *fakeEntitlement) LimitsFor(ctx context.Context, organizationID string) (entitlement.Limits, error) {
	return entitlement.Limits{}, nil
}
func (f *fakeEntitlement) HasFeature(ctx context.Context, organizationID string, feature entitlement.Feature) (bool, error) {
	return f.licensed, nil
}

// newMavenHostedTestDeps builds api.Deps for a member-role principal
// against Maven's write path, plus the admin-API delete route wired via
// ExtendRoutes the way cmd/kurra does in production.
func newMavenHostedTestDeps(t *testing.T, licensed bool) (api.Deps, *fakeMavenPackageStore) {
	t.Helper()
	store := memstore.New()
	reg := registry.NewManager()
	reg.Register(maven.New())
	packages := newFakeMavenPackageStore()
	gw := cache.New(reg, store)
	ent := &fakeEntitlement{licensed: licensed}

	deps := api.Deps{
		Registry: reg,
		Gateway:  gw,
		Tokens: &fakeTokenStore{
			validToken: "cg_test",
			principal:  auth.Principal{TenantID: "t1", OrganizationID: "org1", Role: tenancy.RoleMember, RoleID: string(tenancy.RoleMember)},
		},
		PermissionResolver:   api.NewPermissionResolver(rbactest.NewStore(), nil),
		MavenHosted:          &mavenhosted.Handler{Store: packages, Gateway: gw, Usage: &fakeUsageStore{}, Entitlement: ent},
		Usage:                &fakeUsageStore{},
		RateLimitTokens:      ratelimit.NewTokenBucket(),
		RateLimitConcurrency: ratelimit.NewConcurrencyLimiter(),
		ExtendRoutes: func(engine *gin.Engine, admin *gin.RouterGroup, d api.Deps) {
			mavenhosted.RegisterRoutes(admin, packages)
		},
	}
	return deps, packages
}

// doMavenRequest authenticates the way a real ~/.m2/settings.xml
// <server> credential does — HTTP Basic, token as the password,
// username ignored (see withMavenAuth's doc) — not Bearer, unlike npm.
func doMavenRequest(router http.Handler, method, path, token string, body []byte) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, bytes.NewReader(body))
	req.SetBasicAuth("ignored", token)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	return rec
}

// doAdminRequest hits an /api/v1 admin route — Bearer, not Basic
// (withAdminAuth's own convention, distinct from the ecosystem route
// above).
func doAdminRequest(router http.Handler, method, path, token string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, nil)
	req.Header.Set("Authorization", "Bearer "+token)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	return rec
}

func TestMavenDeploy_JarThenGet(t *testing.T) {
	deps, _ := newMavenHostedTestDeps(t, true)
	router := api.NewRouter(deps)

	path := "/maven/com/acme/foo/1.0.0/foo-1.0.0.jar"
	rec := doMavenRequest(router, http.MethodPut, path, "cg_test", []byte("jar-bytes"))
	if rec.Code != http.StatusCreated {
		t.Fatalf("deploy status = %d, body = %s", rec.Code, rec.Body.String())
	}

	rec = doMavenRequest(router, http.MethodGet, path, "cg_test", nil)
	if rec.Code != http.StatusOK || rec.Body.String() != "jar-bytes" {
		t.Fatalf("GET jar: status = %d, body = %q", rec.Code, rec.Body.String())
	}
}

func TestMavenDeploy_ChecksumSidecar_AcceptedButServerComputed(t *testing.T) {
	deps, _ := newMavenHostedTestDeps(t, true)
	router := api.NewRouter(deps)

	content := []byte("jar-bytes")
	path := "/maven/com/acme/foo/1.0.0/foo-1.0.0.jar"
	if rec := doMavenRequest(router, http.MethodPut, path, "cg_test", content); rec.Code != http.StatusCreated {
		t.Fatalf("deploy jar: status = %d", rec.Code)
	}
	// A client's own (here deliberately wrong) checksum PUT is discarded.
	if rec := doMavenRequest(router, http.MethodPut, path+".sha1", "cg_test", []byte("not-the-real-checksum")); rec.Code != http.StatusCreated {
		t.Fatalf("deploy checksum sidecar: status = %d, body = %s", rec.Code, rec.Body.String())
	}

	want := sha1.Sum(content) //nolint:gosec // see the crypto/sha1 import comment
	rec := doMavenRequest(router, http.MethodGet, path+".sha1", "cg_test", nil)
	if rec.Code != http.StatusOK || rec.Body.String() != hex.EncodeToString(want[:]) {
		t.Fatalf("GET .sha1: status = %d, body = %q, want %q", rec.Code, rec.Body.String(), hex.EncodeToString(want[:]))
	}
}

func TestMavenDeploy_DuplicatePath_Returns409(t *testing.T) {
	deps, _ := newMavenHostedTestDeps(t, true)
	router := api.NewRouter(deps)

	path := "/maven/com/acme/foo/1.0.0/foo-1.0.0.jar"
	if rec := doMavenRequest(router, http.MethodPut, path, "cg_test", []byte("v1")); rec.Code != http.StatusCreated {
		t.Fatalf("first deploy: status = %d", rec.Code)
	}
	rec := doMavenRequest(router, http.MethodPut, path, "cg_test", []byte("v2-different-bytes"))
	if rec.Code != http.StatusConflict {
		t.Fatalf("re-deploy same path: status = %d, want 409", rec.Code)
	}

	// The rejected re-deploy must not touch the original file.
	rec = doMavenRequest(router, http.MethodGet, path, "cg_test", nil)
	if rec.Code != http.StatusOK || rec.Body.String() != "v1" {
		t.Fatalf("original jar after rejected re-deploy: status = %d, body = %q, want 200 %q", rec.Code, rec.Body.String(), "v1")
	}
}

// A client's maven-metadata.xml PUT (A-level for a
// release, V-level for a SNAPSHOT) and its checksum siblings are accepted
// on every deploy, never stored as a bogus-coordinate file, and never
// disturb the server-built version listing.
func TestMavenDeploy_MetadataPut_AcceptedEveryTimeAndNotStored(t *testing.T) {
	deps, packages := newMavenHostedTestDeps(t, true)
	router := api.NewRouter(deps)

	put := func(path string, body []byte) {
		t.Helper()
		if rec := doMavenRequest(router, http.MethodPut, "/maven/"+path, "cg_test", body); rec.Code != http.StatusCreated {
			t.Fatalf("PUT %s: status = %d, body = %s", path, rec.Code, rec.Body.String())
		}
	}
	for _, v := range []string{"1.0.0", "1.0.1"} {
		put("com/acme/foo/"+v+"/foo-"+v+".pom", []byte("pom-"+v))
		put("com/acme/foo/"+v+"/foo-"+v+".jar", []byte("jar-"+v))
		// Each deploy ends with the A-level metadata PUT and its sidecars.
		for _, suffix := range []string{"", ".sha1", ".md5", ".sha256", ".asc"} {
			put("com/acme/foo/maven-metadata.xml"+suffix, []byte("<metadata>client-generated</metadata>"))
		}
	}
	// SNAPSHOT: V-level metadata too.
	put("com/acme/foo/2.0.0-SNAPSHOT/foo-2.0.0-20260101.000000-1.jar", []byte("snap"))
	put("com/acme/foo/2.0.0-SNAPSHOT/maven-metadata.xml", []byte("<metadata/>"))

	packages.mu.Lock()
	for _, f := range packages.files[mavenPkgKey("t1", "com.acme", "foo")] {
		if strings.HasSuffix(f.Path, "maven-metadata.xml") {
			t.Errorf("metadata PUT stored as a file: %s", f.Path)
		}
	}
	_, bogus := packages.packages[mavenPkgKey("t1", "com", "acme")]
	_, bogusVersion := packages.versions[mavenPkgKey("t1", "com.acme", "foo")]["foo"]
	packages.mu.Unlock()
	if bogus || bogusVersion {
		t.Fatalf("metadata PUT created a bogus package or version row")
	}

	rec := doMavenRequest(router, http.MethodGet, "/maven/com/acme/foo/maven-metadata.xml", "cg_test", nil)
	body := rec.Body.String()
	if rec.Code != http.StatusOK || strings.Contains(body, "client-generated") ||
		!strings.Contains(body, "<version>1.0.0</version>") || !strings.Contains(body, "<version>1.0.1</version>") {
		t.Fatalf("server-built metadata: status = %d, body = %s", rec.Code, body)
	}
}

// failingPutFileStore fails every PutFile with a non-duplicate error.
type failingPutFileStore struct{ *fakeMavenPackageStore }

var errPutFileFailed = errors.New("database unavailable")

func (f failingPutFileStore) PutFile(ctx context.Context, tenantID, groupID, artifactID, version string, file mavenpackage.File, store func(ctx context.Context) error) (mavenpackage.Package, mavenpackage.File, error) {
	return mavenpackage.Package{}, mavenpackage.File{}, errPutFileFailed
}

// A deploy that fails for any reason other than a duplicate must not
// overwrite or delete the file already stored at that path.
func TestMavenDeploy_FailedDeployKeepsOriginalFile(t *testing.T) {
	deps, packages := newMavenHostedTestDeps(t, true)
	router := api.NewRouter(deps)
	ext := deps.MavenHosted.(*mavenhosted.Handler)

	path := "/maven/com/acme/foo/1.0.0/foo-1.0.0.jar"
	if rec := doMavenRequest(router, http.MethodPut, path, "cg_test", []byte("v1")); rec.Code != http.StatusCreated {
		t.Fatalf("first deploy: status = %d", rec.Code)
	}

	ext.Store = failingPutFileStore{packages}
	if rec := doMavenRequest(router, http.MethodPut, path, "cg_test", []byte("v2-different-bytes")); rec.Code != http.StatusBadGateway {
		t.Fatalf("failing re-deploy: status = %d, want 502, body = %s", rec.Code, rec.Body.String())
	}
	ext.Store = packages

	rec := doMavenRequest(router, http.MethodGet, path, "cg_test", nil)
	if rec.Code != http.StatusOK || rec.Body.String() != "v1" {
		t.Fatalf("original jar after failed re-deploy: status = %d, body = %q, want 200 %q", rec.Code, rec.Body.String(), "v1")
	}
}

// A SNAPSHOT re-deploy uploads a new timestamped build (distinct paths),
// so it must keep succeeding alongside the earlier build after the
// claim-first change.
func TestMavenDeploy_SnapshotRedeployAddsNewBuild(t *testing.T) {
	deps, _ := newMavenHostedTestDeps(t, true)
	router := api.NewRouter(deps)

	dir := "/maven/com/acme/foo/1.0-SNAPSHOT/"
	builds := map[string]string{
		dir + "foo-1.0-20261002.010000-1.jar": "build-1",
		dir + "foo-1.0-20261002.020000-2.jar": "build-2",
	}
	for _, path := range []string{dir + "foo-1.0-20261002.010000-1.jar", dir + "foo-1.0-20261002.020000-2.jar"} {
		if rec := doMavenRequest(router, http.MethodPut, path, "cg_test", []byte(builds[path])); rec.Code != http.StatusCreated {
			t.Fatalf("deploy %s: status = %d, body = %s", path, rec.Code, rec.Body.String())
		}
	}
	for path, want := range builds {
		rec := doMavenRequest(router, http.MethodGet, path, "cg_test", nil)
		if rec.Code != http.StatusOK || rec.Body.String() != want {
			t.Fatalf("GET %s: status = %d, body = %q, want 200 %q", path, rec.Code, rec.Body.String(), want)
		}
	}
}

func TestMavenMetadata_ListsPublishedVersions(t *testing.T) {
	deps, _ := newMavenHostedTestDeps(t, true)
	router := api.NewRouter(deps)

	for _, v := range []string{"1.0.0", "1.1.0"} {
		path := "/maven/com/acme/foo/" + v + "/foo-" + v + ".jar"
		if rec := doMavenRequest(router, http.MethodPut, path, "cg_test", []byte("bytes-"+v)); rec.Code != http.StatusCreated {
			t.Fatalf("deploy %s: status = %d", v, rec.Code)
		}
	}

	rec := doMavenRequest(router, http.MethodGet, "/maven/com/acme/foo/maven-metadata.xml", "cg_test", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("metadata GET: status = %d, body = %s", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	if !strings.Contains(body, "<version>1.0.0</version>") || !strings.Contains(body, "<version>1.1.0</version>") {
		t.Fatalf("metadata doesn't list both versions: %s", body)
	}
}

func TestMavenDeploy_UnlicensedOrgForbidden(t *testing.T) {
	deps, _ := newMavenHostedTestDeps(t, false)
	router := api.NewRouter(deps)

	rec := doMavenRequest(router, http.MethodPut, "/maven/com/acme/foo/1.0.0/foo-1.0.0.jar", "cg_test", []byte("jar-bytes"))
	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "not licensed") {
		t.Fatalf("unlicensed deploy: status = %d, body = %q, want 403 saying so", rec.Code, rec.Body.String())
	}
}

// A lapsed license refuses deploys but keeps what was deployed readable,
// including its server-built metadata, and the admin delete still works.
func TestMavenLapsedLicense_KeepsReadsAndDelete(t *testing.T) {
	deps, _ := newMavenHostedTestDeps(t, true)
	router := api.NewRouter(deps)

	path := "/maven/com/acme/foo/1.0.0/foo-1.0.0.jar"
	if rec := doMavenRequest(router, http.MethodPut, path, "cg_test", []byte("jar-bytes")); rec.Code != http.StatusCreated {
		t.Fatalf("deploy: status = %d", rec.Code)
	}

	deps.MavenHosted.(*mavenhosted.Handler).Entitlement = &fakeEntitlement{licensed: false}

	rec := doMavenRequest(router, http.MethodPut, "/maven/com/acme/foo/2.0.0/foo-2.0.0.jar", "cg_test", []byte("more"))
	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "not licensed") {
		t.Fatalf("deploy in a lapse: status = %d, body = %q, want 403 saying so", rec.Code, rec.Body.String())
	}
	// A checksum sidecar is a write too.
	if rec := doMavenRequest(router, http.MethodPut, path+".sha1", "cg_test", []byte("x")); rec.Code != http.StatusForbidden {
		t.Fatalf("sidecar PUT in a lapse: status = %d, want 403", rec.Code)
	}

	rec = doMavenRequest(router, http.MethodGet, path, "cg_test", nil)
	if rec.Code != http.StatusOK || rec.Body.String() != "jar-bytes" {
		t.Fatalf("GET in a lapse: status = %d, body = %q", rec.Code, rec.Body.String())
	}
	rec = doMavenRequest(router, http.MethodGet, "/maven/com/acme/foo/maven-metadata.xml", "cg_test", nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "<version>1.0.0</version>") {
		t.Fatalf("metadata in a lapse: status = %d, body = %s", rec.Code, rec.Body.String())
	}
	rec = doAdminRequest(router, http.MethodDelete, "/api/v1/tenants/t1/maven-packages/com.acme/foo/1.0.0", "cg_test")
	if rec.Code != http.StatusNoContent {
		t.Fatalf("admin delete in a lapse: status = %d, body = %s", rec.Code, rec.Body.String())
	}
}

func TestMavenAdminDelete_RemovesVersion(t *testing.T) {
	deps, _ := newMavenHostedTestDeps(t, true)
	router := api.NewRouter(deps)

	path := "/maven/com/acme/foo/1.0.0/foo-1.0.0.jar"
	if rec := doMavenRequest(router, http.MethodPut, path, "cg_test", []byte("jar-bytes")); rec.Code != http.StatusCreated {
		t.Fatalf("deploy: status = %d", rec.Code)
	}

	rec := doAdminRequest(router, http.MethodDelete, "/api/v1/tenants/t1/maven-packages/com.acme/foo/1.0.0", "cg_test")
	if rec.Code != http.StatusNoContent {
		t.Fatalf("admin delete: status = %d, body = %s", rec.Code, rec.Body.String())
	}

	rec = doAdminRequest(router, http.MethodDelete, "/api/v1/tenants/t1/maven-packages/com.acme/foo/1.0.0", "cg_test")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("admin delete (already gone): status = %d, want 404", rec.Code)
	}
}

// fakeCatalogRecorder is a minimal catalog.Recorder that records the last
// RecordCache call for a test to inspect.
type fakeCatalogRecorder struct {
	mu     sync.Mutex
	calls  int
	art    registry.Artifact
	sha256 string
	sri    string
}

func (f *fakeCatalogRecorder) RecordCache(ctx context.Context, tenantID, storageKey string, art registry.Artifact, sizeBytes int64, sha256, sha1, sri string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	f.art, f.sha256, f.sri = art, sha256, sri
	return nil
}

func (f *fakeCatalogRecorder) RecordAccess(ctx context.Context, storageKey string) error { return nil }

// Regression test: HandlePut used to write the file straight to storage
// via Gateway.PutDirect, which never touches Gateway.Catalog — so a
// deployed Maven artifact never got a cached_artifacts row at all, and
// the console's package-detail page 404s for it. Writing through the same
// store+hash+RecordCache bookkeeping every proxied fetch gets is the fix;
// this pins the wiring so it can't silently regress.
func TestMavenDeploy_RecordsCatalogEntry(t *testing.T) {
	deps, _ := newMavenHostedTestDeps(t, true)
	recorder := &fakeCatalogRecorder{}
	deps.Gateway.Catalog = recorder
	router := api.NewRouter(deps)

	path := "/maven/com/acme/foo/1.0.0/foo-1.0.0.jar"
	if rec := doMavenRequest(router, http.MethodPut, path, "cg_test", []byte("jar-bytes")); rec.Code != http.StatusCreated {
		t.Fatalf("deploy: status = %d, body = %s", rec.Code, rec.Body.String())
	}

	if recorder.calls != 1 {
		t.Fatalf("RecordCache calls = %d, want 1", recorder.calls)
	}
	if recorder.art.Ecosystem != "maven-published" || recorder.art.Name != "com.acme:foo" {
		t.Fatalf("recorded art = %+v, want ecosystem maven-published, name com.acme:foo", recorder.art)
	}
	if recorder.sha256 == "" || recorder.sri == "" {
		t.Fatalf("recorded sha256/sri = %q/%q, want both populated", recorder.sha256, recorder.sri)
	}
}

func (f *fakeTokenStore) LastUsedForUsers(ctx context.Context, tenantID string, userIDs []string) (map[string]time.Time, error) {
	return nil, nil
}
