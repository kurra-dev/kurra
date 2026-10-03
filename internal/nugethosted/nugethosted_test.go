package nugethosted_test

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/entitlement"
	"github.com/kurra-dev/kurra/internal/nugethosted"
	"github.com/kurra-dev/kurra/internal/nugetpackage"
	"github.com/kurra-dev/kurra/internal/ratelimit"
	"github.com/kurra-dev/kurra/internal/rbac/rbactest"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/registry/nuget"
	"github.com/kurra-dev/kurra/internal/storage/memstore"
	"github.com/kurra-dev/kurra/internal/tenancy"
	"github.com/kurra-dev/kurra/internal/usage"
)

// fakeNuGetPackageStore is an in-memory nugetpackage.Store, keyed by
// tenantID+id.
type fakeNuGetPackageStore struct {
	mu       sync.Mutex
	packages map[string]*nugetpackage.Package
	versions map[string]map[string]nugetpackage.Version
}

func newFakeNuGetPackageStore() *fakeNuGetPackageStore {
	return &fakeNuGetPackageStore{
		packages: make(map[string]*nugetpackage.Package),
		versions: make(map[string]map[string]nugetpackage.Version),
	}
}

func nugetPkgKey(tenantID, id string) string { return tenantID + "/" + id }

func (f *fakeNuGetPackageStore) GetPackage(ctx context.Context, tenantID, id string) (nugetpackage.Package, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	p, ok := f.packages[nugetPkgKey(tenantID, id)]
	if !ok {
		return nugetpackage.Package{}, nugetpackage.ErrNotFound
	}
	return *p, nil
}

func (f *fakeNuGetPackageStore) PublishVersion(ctx context.Context, tenantID, id string, v nugetpackage.Version, store func(ctx context.Context) error) (nugetpackage.Package, nugetpackage.Version, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	key := nugetPkgKey(tenantID, id)
	if _, exists := f.versions[key][v.Version]; exists {
		return nugetpackage.Package{}, nugetpackage.Version{}, nugetpackage.ErrVersionExists
	}
	// Holding f.mu across store stands in for the claim's row lock.
	if err := store(ctx); err != nil {
		return nugetpackage.Package{}, nugetpackage.Version{}, err
	}
	p, ok := f.packages[key]
	if !ok {
		p = &nugetpackage.Package{ID: key, TenantID: tenantID, PackageID: id, CreatedAt: time.Now()}
		f.packages[key] = p
		f.versions[key] = map[string]nugetpackage.Version{}
	}
	v.CreatedAt = time.Now()
	f.versions[key][v.Version] = v
	p.UpdatedAt = time.Now()
	return *p, v, nil
}

func (f *fakeNuGetPackageStore) GetVersion(ctx context.Context, tenantID, id, version string) (nugetpackage.Version, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	key := nugetPkgKey(tenantID, id)
	if _, ok := f.packages[key]; !ok {
		return nugetpackage.Version{}, nugetpackage.ErrNotFound
	}
	v, ok := f.versions[key][version]
	if !ok {
		return nugetpackage.Version{}, nugetpackage.ErrNotFound
	}
	return v, nil
}

func (f *fakeNuGetPackageStore) ListVersions(ctx context.Context, tenantID, id string) ([]nugetpackage.Version, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	key := nugetPkgKey(tenantID, id)
	if _, ok := f.packages[key]; !ok {
		return nil, nugetpackage.ErrNotFound
	}
	var out []nugetpackage.Version
	for _, v := range f.versions[key] {
		out = append(out, v)
	}
	return out, nil
}

func (f *fakeNuGetPackageStore) DeleteVersion(ctx context.Context, tenantID, id, version string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	key := nugetPkgKey(tenantID, id)
	if _, ok := f.versions[key][version]; !ok {
		return nugetpackage.ErrNotFound
	}
	delete(f.versions[key], version)
	if len(f.versions[key]) == 0 {
		delete(f.packages, key)
	}
	return nil
}

var _ nugetpackage.Store = (*fakeNuGetPackageStore)(nil)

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

func newNuGetPublishTestDeps(t *testing.T, licensed bool) api.Deps {
	t.Helper()
	store := memstore.New()
	reg := registry.NewManager()
	reg.Register(nuget.New())
	packages := newFakeNuGetPackageStore()
	gw := cache.New(reg, store)

	return api.Deps{
		Registry: reg,
		Gateway:  gw,
		Tokens: &fakeTokenStore{
			validToken: "cg_test",
			principal:  auth.Principal{TenantID: "t1", OrganizationID: "org1", Role: tenancy.RoleMember, RoleID: string(tenancy.RoleMember)},
		},
		PermissionResolver:   api.NewPermissionResolver(rbactest.NewStore(), nil),
		NuGetHosted:          &nugethosted.Handler{Store: packages, Gateway: gw, Usage: &fakeUsageStore{}, Entitlement: &fakeEntitlement{licensed: licensed}},
		Usage:                &fakeUsageStore{},
		RateLimitTokens:      ratelimit.NewTokenBucket(),
		RateLimitConcurrency: ratelimit.NewConcurrencyLimiter(),
	}
}

// buildNupkg builds a minimal, real .nupkg (a zip with one *.nuspec
// entry) — real enough for parseNupkg's own zip+XML parsing to exercise
// for real, not a hand-built shortcut around it.
func buildNupkg(t *testing.T, id, version string) []byte {
	t.Helper()
	return buildNupkgWithDescription(t, id, version, "A test package")
}

// buildNupkgWithDescription is buildNupkg with a chosen description, so two
// pushes of one id/version can carry different bytes.
func buildNupkgWithDescription(t *testing.T, id, version, description string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, err := zw.Create(id + ".nuspec")
	if err != nil {
		t.Fatalf("create nuspec entry: %v", err)
	}
	nuspec := `<?xml version="1.0"?>
<package xmlns="http://schemas.microsoft.com/packaging/2013/05/nuspec.xsd">
  <metadata>
    <id>` + id + `</id>
    <version>` + version + `</version>
    <authors>Acme</authors>
    <description>` + description + `</description>
  </metadata>
</package>`
	if _, err := w.Write([]byte(nuspec)); err != nil {
		t.Fatalf("write nuspec: %v", err)
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("close zip: %v", err)
	}
	return buf.Bytes()
}

func doPushRequest(t *testing.T, router http.Handler, token string, nupkgBytes []byte) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, newPushRequest(t, token, nupkgBytes))
	return rec
}

func newPushRequest(t *testing.T, token string, nupkgBytes []byte) *http.Request {
	t.Helper()
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	part, err := mw.CreateFormFile("package", "package.nupkg")
	if err != nil {
		t.Fatalf("create form file: %v", err)
	}
	if _, err := part.Write(nupkgBytes); err != nil {
		t.Fatalf("write form file: %v", err)
	}
	if err := mw.Close(); err != nil {
		t.Fatalf("close multipart writer: %v", err)
	}

	req := httptest.NewRequest(http.MethodPut, "/nuget/v3/push", &body)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set("Authorization", "Bearer "+token)
	return req
}

func doNuGetRequest(router http.Handler, method, path, token string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, nil)
	req.Header.Set("Authorization", "Bearer "+token)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	return rec
}

func TestNuGetPush_ThenGetVersionsAndPackage(t *testing.T) {
	deps := newNuGetPublishTestDeps(t, true)
	router := api.NewRouter(deps)

	nupkg := buildNupkg(t, "Acme.Widgets", "1.0.0")
	rec := doPushRequest(t, router, "cg_test", nupkg)
	if rec.Code != http.StatusCreated {
		t.Fatalf("push status = %d, body = %s", rec.Code, rec.Body.String())
	}

	rec = doNuGetRequest(router, http.MethodGet, "/nuget/v3-flatcontainer/acme.widgets/index.json", "cg_test")
	if rec.Code != http.StatusOK {
		t.Fatalf("versions GET status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var versionsDoc struct {
		Versions []string `json:"versions"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &versionsDoc); err != nil {
		t.Fatalf("invalid versions JSON: %v", err)
	}
	if len(versionsDoc.Versions) != 1 || versionsDoc.Versions[0] != "1.0.0" {
		t.Fatalf("versions = %v, want [1.0.0]", versionsDoc.Versions)
	}

	rec = doNuGetRequest(router, http.MethodGet, "/nuget/v3-flatcontainer/acme.widgets/1.0.0/acme.widgets.1.0.0.nupkg", "cg_test")
	if rec.Code != http.StatusOK || !bytes.Equal(rec.Body.Bytes(), nupkg) {
		t.Fatalf("package GET: status = %d, len = %d, want %d", rec.Code, rec.Body.Len(), len(nupkg))
	}
}

func TestNuGetPush_DuplicateVersion_Returns409(t *testing.T) {
	deps := newNuGetPublishTestDeps(t, true)
	router := api.NewRouter(deps)

	nupkg := buildNupkg(t, "Acme.Widgets", "1.0.0")
	if rec := doPushRequest(t, router, "cg_test", nupkg); rec.Code != http.StatusCreated {
		t.Fatalf("first push: status = %d", rec.Code)
	}
	rec := doPushRequest(t, router, "cg_test", buildNupkgWithDescription(t, "Acme.Widgets", "1.0.0", "different bytes"))
	if rec.Code != http.StatusConflict {
		t.Fatalf("re-push same version: status = %d, want 409", rec.Code)
	}

	// The rejected re-push must not touch the original .nupkg.
	rec = doNuGetRequest(router, http.MethodGet, "/nuget/v3-flatcontainer/acme.widgets/1.0.0/acme.widgets.1.0.0.nupkg", "cg_test")
	if rec.Code != http.StatusOK || !bytes.Equal(rec.Body.Bytes(), nupkg) {
		t.Fatalf("original .nupkg after rejected re-push: status = %d, len = %d, want 200 and the original %d bytes", rec.Code, rec.Body.Len(), len(nupkg))
	}
}

// failingPublishStore fails every PublishVersion with a non-duplicate error.
type failingPublishStore struct{ *fakeNuGetPackageStore }

var errPublishFailed = errors.New("database unavailable")

func (f failingPublishStore) PublishVersion(ctx context.Context, tenantID, id string, v nugetpackage.Version, store func(ctx context.Context) error) (nugetpackage.Package, nugetpackage.Version, error) {
	return nugetpackage.Package{}, nugetpackage.Version{}, errPublishFailed
}

// A push that fails for any reason other than a duplicate must not
// overwrite or delete the .nupkg already stored for that version.
func TestNuGetPush_FailedPushKeepsOriginalPackage(t *testing.T) {
	deps := newNuGetPublishTestDeps(t, true)
	router := api.NewRouter(deps)
	ext := deps.NuGetHosted.(*nugethosted.Handler)

	nupkg := buildNupkg(t, "Acme.Widgets", "1.0.0")
	if rec := doPushRequest(t, router, "cg_test", nupkg); rec.Code != http.StatusCreated {
		t.Fatalf("first push: status = %d", rec.Code)
	}

	packages := ext.Store.(*fakeNuGetPackageStore)
	ext.Store = failingPublishStore{packages}
	if rec := doPushRequest(t, router, "cg_test", buildNupkgWithDescription(t, "Acme.Widgets", "1.0.0", "different bytes")); rec.Code != http.StatusBadGateway {
		t.Fatalf("failing re-push: status = %d, want 502, body = %s", rec.Code, rec.Body.String())
	}
	ext.Store = packages

	rec := doNuGetRequest(router, http.MethodGet, "/nuget/v3-flatcontainer/acme.widgets/1.0.0/acme.widgets.1.0.0.nupkg", "cg_test")
	if rec.Code != http.StatusOK || !bytes.Equal(rec.Body.Bytes(), nupkg) {
		t.Fatalf("original .nupkg after failed re-push: status = %d, len = %d, want 200 and the original %d bytes", rec.Code, rec.Body.Len(), len(nupkg))
	}
}

// TestNuGetPush_RejectsPathTraversal is the regression test for the
// security-audit finding that meta.ID/meta.Version — parsed from the
// uploaded package's own embedded .nuspec, fully attacker-controlled —
// flowed straight into the storage key with no traversal check.
func TestNuGetPush_RejectsPathTraversal(t *testing.T) {
	deps := newNuGetPublishTestDeps(t, true)
	router := api.NewRouter(deps)

	t.Run("traversal in id", func(t *testing.T) {
		rec := doPushRequest(t, router, "cg_test", buildNupkg(t, "../../../etc/evil", "1.0.0"))
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("status = %d, want 400 (body: %s)", rec.Code, rec.Body.String())
		}
	})

	t.Run("traversal in version", func(t *testing.T) {
		rec := doPushRequest(t, router, "cg_test", buildNupkg(t, "Acme.Widgets", "../../../1.0.0"))
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("status = %d, want 400 (body: %s)", rec.Code, rec.Body.String())
		}
	})
}

func TestNuGetPush_UnlicensedOrgForbidden(t *testing.T) {
	deps := newNuGetPublishTestDeps(t, false)
	router := api.NewRouter(deps)

	rec := doPushRequest(t, router, "cg_test", buildNupkg(t, "Acme.Widgets", "1.0.0"))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("unlicensed push: status = %d, want 403", rec.Code)
	}
}

// A license that lapses after pushing refuses new pushes but keeps the
// package readable and removable.
func TestNuGet_LapsedLicenseKeepsReadsAndDelete(t *testing.T) {
	deps := newNuGetPublishTestDeps(t, true)
	router := api.NewRouter(deps)

	nupkg := buildNupkg(t, "Acme.Widgets", "1.0.0")
	if rec := doPushRequest(t, router, "cg_test", nupkg); rec.Code != http.StatusCreated {
		t.Fatalf("push while licensed: status = %d", rec.Code)
	}

	deps.NuGetHosted.(*nugethosted.Handler).Entitlement.(*fakeEntitlement).licensed = false

	rec := doPushRequest(t, router, "cg_test", buildNupkg(t, "Acme.Widgets", "2.0.0"))
	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "not licensed") {
		t.Fatalf("push in a lapse: status = %d, body = %q, want 403 naming the license", rec.Code, rec.Body.String())
	}

	rec = doNuGetRequest(router, http.MethodGet, "/nuget/v3-flatcontainer/acme.widgets/index.json", "cg_test")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "1.0.0") {
		t.Fatalf("versions in a lapse: status = %d, body = %s", rec.Code, rec.Body.String())
	}
	rec = doNuGetRequest(router, http.MethodGet, "/nuget/v3-flatcontainer/acme.widgets/1.0.0/acme.widgets.1.0.0.nupkg", "cg_test")
	if rec.Code != http.StatusOK || !bytes.Equal(rec.Body.Bytes(), nupkg) {
		t.Fatalf("package in a lapse: status = %d, len = %d", rec.Code, rec.Body.Len())
	}

	rec = doNuGetRequest(router, http.MethodDelete, "/nuget/v3/push/acme.widgets/1.0.0", "cg_test")
	if rec.Code != http.StatusOK {
		t.Fatalf("delete in a lapse: status = %d, body = %s", rec.Code, rec.Body.String())
	}
}

func TestNuGetDelete_RemovesVersion(t *testing.T) {
	deps := newNuGetPublishTestDeps(t, true)
	router := api.NewRouter(deps)

	if rec := doPushRequest(t, router, "cg_test", buildNupkg(t, "Acme.Widgets", "1.0.0")); rec.Code != http.StatusCreated {
		t.Fatalf("push: status = %d", rec.Code)
	}

	rec := doNuGetRequest(router, http.MethodDelete, "/nuget/v3/push/acme.widgets/1.0.0", "cg_test")
	if rec.Code != http.StatusOK {
		t.Fatalf("delete: status = %d, body = %s", rec.Code, rec.Body.String())
	}

	// A second delete of the same (now-gone) version 404s — verified
	// directly against the extension rather than round-tripping through
	// the GET fallthrough, which would (correctly) fall through to a
	// real live-network fetch against api.nuget.org once nothing
	// remains published: real behavior, but not something a unit test
	// should depend on network access for.
	rec = doNuGetRequest(router, http.MethodDelete, "/nuget/v3/push/acme.widgets/1.0.0", "cg_test")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("re-delete of an already-gone version: status = %d, want 404", rec.Code)
	}
}

func (f *fakeTokenStore) LastUsedForUsers(ctx context.Context, tenantID string, userIDs []string) (map[string]time.Time, error) {
	return nil, nil
}
