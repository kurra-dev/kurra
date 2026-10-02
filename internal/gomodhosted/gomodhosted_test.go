package gomodhosted_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"golang.org/x/mod/module"
	"golang.org/x/mod/zip"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/entitlement"
	"github.com/kurra-dev/kurra/internal/gomodhosted"
	"github.com/kurra-dev/kurra/internal/gomodpackage"
	"github.com/kurra-dev/kurra/internal/ratelimit"
	"github.com/kurra-dev/kurra/internal/rbac/rbactest"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/registry/gomod"
	"github.com/kurra-dev/kurra/internal/storage/memstore"
	"github.com/kurra-dev/kurra/internal/tenancy"
	"github.com/kurra-dev/kurra/internal/usage"
)

// fakeGoModPackageStore is an in-memory gomodpackage.Store, keyed by
// tenantID+escapedModule.
type fakeGoModPackageStore struct {
	mu       sync.Mutex
	packages map[string]*gomodpackage.Package
	versions map[string]map[string]gomodpackage.Version
}

func newFakeGoModPackageStore() *fakeGoModPackageStore {
	return &fakeGoModPackageStore{
		packages: make(map[string]*gomodpackage.Package),
		versions: make(map[string]map[string]gomodpackage.Version),
	}
}

func goModPkgKey(tenantID, escapedModule string) string { return tenantID + "/" + escapedModule }

func (f *fakeGoModPackageStore) GetPackage(ctx context.Context, tenantID, escapedModule string) (gomodpackage.Package, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	p, ok := f.packages[goModPkgKey(tenantID, escapedModule)]
	if !ok {
		return gomodpackage.Package{}, gomodpackage.ErrNotFound
	}
	return *p, nil
}

func (f *fakeGoModPackageStore) ListVersions(ctx context.Context, tenantID, escapedModule string) ([]gomodpackage.Version, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	key := goModPkgKey(tenantID, escapedModule)
	if _, ok := f.packages[key]; !ok {
		return nil, gomodpackage.ErrNotFound
	}
	var out []gomodpackage.Version
	for _, v := range f.versions[key] {
		out = append(out, v)
	}
	return out, nil
}

func (f *fakeGoModPackageStore) GetVersion(ctx context.Context, tenantID, escapedModule, version string) (gomodpackage.Version, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	key := goModPkgKey(tenantID, escapedModule)
	if _, ok := f.packages[key]; !ok {
		return gomodpackage.Version{}, gomodpackage.ErrNotFound
	}
	v, ok := f.versions[key][version]
	if !ok {
		return gomodpackage.Version{}, gomodpackage.ErrNotFound
	}
	return v, nil
}

func (f *fakeGoModPackageStore) PutVersion(ctx context.Context, tenantID, escapedModule string, v gomodpackage.Version, store func(ctx context.Context) error) (gomodpackage.Package, gomodpackage.Version, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	key := goModPkgKey(tenantID, escapedModule)
	if _, exists := f.versions[key][v.Version]; exists {
		return gomodpackage.Package{}, gomodpackage.Version{}, gomodpackage.ErrVersionExists
	}
	// Holding f.mu across store stands in for the claim's row lock.
	if err := store(ctx); err != nil {
		return gomodpackage.Package{}, gomodpackage.Version{}, err
	}
	p, ok := f.packages[key]
	if !ok {
		p = &gomodpackage.Package{ID: key, TenantID: tenantID, EscapedModule: escapedModule, CreatedAt: time.Now()}
		f.packages[key] = p
		f.versions[key] = map[string]gomodpackage.Version{}
	}
	v.CreatedAt = time.Now()
	f.versions[key][v.Version] = v
	p.UpdatedAt = time.Now()
	return *p, v, nil
}

var _ gomodpackage.Store = (*fakeGoModPackageStore)(nil)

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

// fakeEntitlement grants only entitlement.FeatureHostedRegistry, and only
// while licensed is set, so a test can lapse the license mid-run.
type fakeEntitlement struct{ licensed atomic.Bool }

func newFakeEntitlement(licensed bool) *fakeEntitlement {
	f := &fakeEntitlement{}
	f.licensed.Store(licensed)
	return f
}

func (f *fakeEntitlement) LimitsFor(ctx context.Context, organizationID string) (entitlement.Limits, error) {
	return entitlement.Limits{}, nil
}
func (f *fakeEntitlement) HasFeature(ctx context.Context, organizationID string, feature entitlement.Feature) (bool, error) {
	return feature == entitlement.FeatureHostedRegistry && f.licensed.Load(), nil
}

func newGoModulePublishTestDeps(t *testing.T, licensed bool) api.Deps {
	t.Helper()
	return newGoModulePublishTestDepsWithStore(t, licensed, newFakeGoModPackageStore())
}

// newGoModulePublishTestDepsWithStore is newGoModulePublishTestDeps with a
// chosen gomodpackage.Store behind both the upload route and the reads.
func newGoModulePublishTestDepsWithStore(t *testing.T, licensed bool, packages gomodpackage.Store) api.Deps {
	t.Helper()
	deps, _ := newGoModuleTestDepsWithEntitlement(t, newFakeEntitlement(licensed), packages)
	return deps
}

// newGoModuleTestDepsWithEntitlement wires the router deps around a
// caller-held entitlement, so a test can change the license afterwards.
func newGoModuleTestDepsWithEntitlement(t *testing.T, ent *fakeEntitlement, packages gomodpackage.Store) (api.Deps, *fakeEntitlement) {
	t.Helper()
	memStore := memstore.New()
	reg := registry.NewManager()
	reg.Register(gomod.New())
	gw := cache.New(reg, memStore)
	handler := &gomodhosted.Handler{Store: packages, Gateway: gw, Usage: &fakeUsageStore{}, Entitlement: ent}

	deps := api.Deps{
		Registry: reg,
		Gateway:  gw,
		Tokens: &fakeTokenStore{
			validToken: "cg_test",
			principal:  auth.Principal{TenantID: "t1", OrganizationID: "org1", Role: tenancy.RoleMember, RoleID: string(tenancy.RoleMember)},
		},
		PermissionResolver:   api.NewPermissionResolver(rbactest.NewStore(), nil),
		GoModuleHosted:       handler,
		Usage:                &fakeUsageStore{},
		RateLimitTokens:      ratelimit.NewTokenBucket(),
		RateLimitConcurrency: ratelimit.NewConcurrencyLimiter(),
		ExtendRoutes: func(engine *gin.Engine, admin *gin.RouterGroup, d api.Deps) {
			handler.RegisterRoutes(admin)
		},
	}
	return deps, ent
}

// buildModuleZip builds a real module zip via golang.org/x/mod/zip's own
// CreateFromDir — a real, protocol-valid archive (the exact
// "<module>@<version>/" layout, go.mod present at the top level, ...),
// not a hand-waved shortcut around zip.CheckZip's own validation.
func buildModuleZip(t *testing.T, modulePath, version string) []byte {
	t.Helper()
	return buildModuleZipWith(t, modulePath, version, "1.21", "package foo\n")
}

// buildModuleZipWith is buildModuleZip with a chosen go directive and
// foo.go source, so two uploads of one version can carry different
// .mod and .zip bytes.
func buildModuleZipWith(t *testing.T, modulePath, version, goVersion, fooSource string) []byte {
	t.Helper()
	dir := t.TempDir()
	goMod := "module " + modulePath + "\n\ngo " + goVersion + "\n"
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte(goMod), 0o600); err != nil {
		t.Fatalf("write go.mod: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "foo.go"), []byte(fooSource), 0o600); err != nil {
		t.Fatalf("write foo.go: %v", err)
	}

	var buf bytes.Buffer
	if err := zip.CreateFromDir(&buf, module.Version{Path: modulePath, Version: version}, dir); err != nil {
		t.Fatalf("CreateFromDir: %v", err)
	}
	return buf.Bytes()
}

func doUploadRequest(t *testing.T, router http.Handler, token, modulePath, version string, zipBytes []byte) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, newUploadRequest(t, token, "t1", modulePath, version, zipBytes))
	return rec
}

func newUploadRequest(t *testing.T, token, tenantID, modulePath, version string, zipBytes []byte) *http.Request {
	t.Helper()
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	if err := mw.WriteField("module", modulePath); err != nil {
		t.Fatalf("write module field: %v", err)
	}
	if err := mw.WriteField("version", version); err != nil {
		t.Fatalf("write version field: %v", err)
	}
	part, err := mw.CreateFormFile("zip", "module.zip")
	if err != nil {
		t.Fatalf("create zip field: %v", err)
	}
	if _, err := part.Write(zipBytes); err != nil {
		t.Fatalf("write zip bytes: %v", err)
	}
	if err := mw.Close(); err != nil {
		t.Fatalf("close multipart writer: %v", err)
	}

	req := httptest.NewRequest(http.MethodPost, "/api/v1/tenants/"+tenantID+"/go-modules", &body)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set("Authorization", "Bearer "+token)
	return req
}

func doGoModRequest(router http.Handler, path, token string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, path, nil)
	req.Header.Set("Authorization", "Bearer "+token)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	return rec
}

func TestGoModuleUpload_ThenGetInfoModZip(t *testing.T) {
	deps := newGoModulePublishTestDeps(t, true)
	router := api.NewRouter(deps)

	zipBytes := buildModuleZip(t, "example.com/acme/foo", "v1.0.0")
	rec := doUploadRequest(t, router, "cg_test", "example.com/acme/foo", "v1.0.0", zipBytes)
	if rec.Code != http.StatusCreated {
		t.Fatalf("upload status = %d, body = %s", rec.Code, rec.Body.String())
	}

	rec = doGoModRequest(router, "/go/example.com/acme/foo/@v/v1.0.0.info", "cg_test")
	if rec.Code != http.StatusOK {
		t.Fatalf("info GET: status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var info struct{ Version string }
	if err := json.Unmarshal(rec.Body.Bytes(), &info); err != nil || info.Version != "v1.0.0" {
		t.Fatalf("info doc = %s, want Version v1.0.0", rec.Body.String())
	}

	rec = doGoModRequest(router, "/go/example.com/acme/foo/@v/v1.0.0.mod", "cg_test")
	if rec.Code != http.StatusOK || rec.Body.String() != "module example.com/acme/foo\n\ngo 1.21\n" {
		t.Fatalf("mod GET: status = %d, body = %q", rec.Code, rec.Body.String())
	}

	rec = doGoModRequest(router, "/go/example.com/acme/foo/@v/v1.0.0.zip", "cg_test")
	if rec.Code != http.StatusOK || !bytes.Equal(rec.Body.Bytes(), zipBytes) {
		t.Fatalf("zip GET: status = %d, len = %d, want %d", rec.Code, rec.Body.Len(), len(zipBytes))
	}
}

func TestGoModuleUpload_VersionListAndLatest(t *testing.T) {
	deps := newGoModulePublishTestDeps(t, true)
	router := api.NewRouter(deps)

	for _, v := range []string{"v1.0.0", "v1.1.0"} {
		zipBytes := buildModuleZip(t, "example.com/acme/foo", v)
		if rec := doUploadRequest(t, router, "cg_test", "example.com/acme/foo", v, zipBytes); rec.Code != http.StatusCreated {
			t.Fatalf("upload %s: status = %d, body = %s", v, rec.Code, rec.Body.String())
		}
	}

	rec := doGoModRequest(router, "/go/example.com/acme/foo/@v/list", "cg_test")
	if rec.Code != http.StatusOK {
		t.Fatalf("@v/list: status = %d, body = %s", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	if !bytes.Contains([]byte(body), []byte("v1.0.0")) || !bytes.Contains([]byte(body), []byte("v1.1.0")) {
		t.Fatalf("@v/list doesn't list both versions: %q", body)
	}

	rec = doGoModRequest(router, "/go/example.com/acme/foo/@latest", "cg_test")
	if rec.Code != http.StatusOK {
		t.Fatalf("@latest: status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var latest struct{ Version string }
	if err := json.Unmarshal(rec.Body.Bytes(), &latest); err != nil || latest.Version != "v1.1.0" {
		t.Fatalf("@latest = %s, want v1.1.0 (highest semver)", rec.Body.String())
	}
}

func TestGoModuleUpload_DuplicateVersion_Returns409(t *testing.T) {
	deps := newGoModulePublishTestDeps(t, true)
	router := api.NewRouter(deps)

	zipBytes := buildModuleZip(t, "example.com/acme/foo", "v1.0.0")
	if rec := doUploadRequest(t, router, "cg_test", "example.com/acme/foo", "v1.0.0", zipBytes); rec.Code != http.StatusCreated {
		t.Fatalf("first upload: status = %d", rec.Code)
	}
	other := buildModuleZipWith(t, "example.com/acme/foo", "v1.0.0", "1.22", "package foo // different bytes\n")
	rec := doUploadRequest(t, router, "cg_test", "example.com/acme/foo", "v1.0.0", other)
	if rec.Code != http.StatusConflict {
		t.Fatalf("re-upload same version: status = %d, want 409, body = %s", rec.Code, rec.Body.String())
	}

	// The rejected re-upload must not touch the original version.
	assertServesOriginal(t, router, zipBytes, "module example.com/acme/foo\n\ngo 1.21\n")
}

// assertServesOriginal checks example.com/acme/foo@v1.0.0's .zip and .mod
// are still the original upload's.
func assertServesOriginal(t *testing.T, router http.Handler, zipBytes []byte, goMod string) {
	t.Helper()
	rec := doGoModRequest(router, "/go/example.com/acme/foo/@v/v1.0.0.zip", "cg_test")
	if rec.Code != http.StatusOK || !bytes.Equal(rec.Body.Bytes(), zipBytes) {
		t.Fatalf("original zip: status = %d, len = %d, want 200 and the original %d bytes", rec.Code, rec.Body.Len(), len(zipBytes))
	}
	rec = doGoModRequest(router, "/go/example.com/acme/foo/@v/v1.0.0.mod", "cg_test")
	if rec.Code != http.StatusOK || rec.Body.String() != goMod {
		t.Fatalf("original mod: status = %d, body = %q, want %q", rec.Code, rec.Body.String(), goMod)
	}
}

// failingPutStore fails PutVersion with a non-duplicate error once fail is set.
type failingPutStore struct {
	*fakeGoModPackageStore
	fail bool
}

var errPutFailed = errors.New("database unavailable")

func (f *failingPutStore) PutVersion(ctx context.Context, tenantID, escapedModule string, v gomodpackage.Version, store func(ctx context.Context) error) (gomodpackage.Package, gomodpackage.Version, error) {
	if f.fail {
		return gomodpackage.Package{}, gomodpackage.Version{}, errPutFailed
	}
	return f.fakeGoModPackageStore.PutVersion(ctx, tenantID, escapedModule, v, store)
}

// An upload that fails for any reason other than a duplicate must not
// overwrite or delete the zip already stored for that version.
func TestGoModuleUpload_FailedUploadKeepsOriginal(t *testing.T) {
	packages := &failingPutStore{fakeGoModPackageStore: newFakeGoModPackageStore()}
	router := api.NewRouter(newGoModulePublishTestDepsWithStore(t, true, packages))

	zipBytes := buildModuleZip(t, "example.com/acme/foo", "v1.0.0")
	if rec := doUploadRequest(t, router, "cg_test", "example.com/acme/foo", "v1.0.0", zipBytes); rec.Code != http.StatusCreated {
		t.Fatalf("first upload: status = %d", rec.Code)
	}

	packages.fail = true
	other := buildModuleZipWith(t, "example.com/acme/foo", "v1.0.0", "1.22", "package foo // different bytes\n")
	if rec := doUploadRequest(t, router, "cg_test", "example.com/acme/foo", "v1.0.0", other); rec.Code != http.StatusInternalServerError {
		t.Fatalf("failing re-upload: status = %d, want 500, body = %s", rec.Code, rec.Body.String())
	}
	packages.fail = false

	assertServesOriginal(t, router, zipBytes, "module example.com/acme/foo\n\ngo 1.21\n")
}

func TestGoModuleUpload_UnlicensedOrgForbidden(t *testing.T) {
	deps := newGoModulePublishTestDeps(t, false)
	router := api.NewRouter(deps)

	zipBytes := buildModuleZip(t, "example.com/acme/foo", "v1.0.0")
	rec := doUploadRequest(t, router, "cg_test", "example.com/acme/foo", "v1.0.0", zipBytes)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("unlicensed upload: status = %d, want 403, body = %s", rec.Code, rec.Body.String())
	}
}

// A license that lapses after an upload stops further uploads but never
// reads: the module keeps resolving through the proxy routes.
func TestGoModuleUpload_LapsedLicenseKeepsReads(t *testing.T) {
	ent := newFakeEntitlement(true)
	deps, _ := newGoModuleTestDepsWithEntitlement(t, ent, newFakeGoModPackageStore())
	router := api.NewRouter(deps)

	zipBytes := buildModuleZip(t, "example.com/acme/foo", "v1.0.0")
	if rec := doUploadRequest(t, router, "cg_test", "example.com/acme/foo", "v1.0.0", zipBytes); rec.Code != http.StatusCreated {
		t.Fatalf("licensed upload: status = %d, body = %s", rec.Code, rec.Body.String())
	}

	ent.licensed.Store(false)

	next := buildModuleZip(t, "example.com/acme/foo", "v1.1.0")
	rec := doUploadRequest(t, router, "cg_test", "example.com/acme/foo", "v1.1.0", next)
	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "not licensed") {
		t.Fatalf("lapsed upload: status = %d, body = %s, want 403 naming the license", rec.Code, rec.Body.String())
	}

	assertServesOriginal(t, router, zipBytes, "module example.com/acme/foo\n\ngo 1.21\n")
	rec = doGoModRequest(router, "/go/example.com/acme/foo/@v/list", "cg_test")
	if rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != "v1.0.0" {
		t.Fatalf("@v/list after lapse: status = %d, body = %q, want only v1.0.0", rec.Code, rec.Body.String())
	}
	rec = doGoModRequest(router, "/go/example.com/acme/foo/@latest", "cg_test")
	if rec.Code != http.StatusOK {
		t.Fatalf("@latest after lapse: status = %d, body = %s", rec.Code, rec.Body.String())
	}
}

func TestGoModuleUpload_RejectsMismatchedZipLayout(t *testing.T) {
	deps := newGoModulePublishTestDeps(t, true)
	router := api.NewRouter(deps)

	// A zip built for a different module path than the one declared in
	// the form fields — zip.CheckZip must reject this (wrong path
	// prefix), not silently accept it.
	zipBytes := buildModuleZip(t, "example.com/acme/other", "v1.0.0")
	rec := doUploadRequest(t, router, "cg_test", "example.com/acme/foo", "v1.0.0", zipBytes)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("mismatched zip layout: status = %d, want 400, body = %s", rec.Code, rec.Body.String())
	}
}

func (f *fakeTokenStore) LastUsedForUsers(ctx context.Context, tenantID string, userIDs []string) (map[string]time.Time, error) {
	return nil, nil
}
