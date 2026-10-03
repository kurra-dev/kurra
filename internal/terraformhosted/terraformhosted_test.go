package terraformhosted_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/entitlement"
	"github.com/kurra-dev/kurra/internal/ratelimit"
	"github.com/kurra-dev/kurra/internal/rbac/rbactest"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/storage/memstore"
	"github.com/kurra-dev/kurra/internal/tenancy"
	"github.com/kurra-dev/kurra/internal/terraformhosted"
	"github.com/kurra-dev/kurra/internal/terraformpackage"
	"github.com/kurra-dev/kurra/internal/usage"
)

// fakeTFModulePackageStore is an in-memory terraformpackage.Store, keyed
// by tenantID+namespace+name+system. Mirrors gomodpublish_test.go's own
// fake shape.
type fakeTFModulePackageStore struct {
	mu       sync.Mutex
	packages map[string]*terraformpackage.Package
	versions map[string]map[string]terraformpackage.Version
}

func newFakeTFModulePackageStore() *fakeTFModulePackageStore {
	return &fakeTFModulePackageStore{
		packages: make(map[string]*terraformpackage.Package),
		versions: make(map[string]map[string]terraformpackage.Version),
	}
}

func tfModulePkgKey(tenantID, namespace, name, system string) string {
	return tenantID + "/" + namespace + "/" + name + "/" + system
}

func (f *fakeTFModulePackageStore) GetPackage(ctx context.Context, tenantID, namespace, name, system string) (terraformpackage.Package, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	p, ok := f.packages[tfModulePkgKey(tenantID, namespace, name, system)]
	if !ok {
		return terraformpackage.Package{}, terraformpackage.ErrNotFound
	}
	return *p, nil
}

func (f *fakeTFModulePackageStore) ListVersions(ctx context.Context, tenantID, namespace, name, system string) ([]terraformpackage.Version, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	key := tfModulePkgKey(tenantID, namespace, name, system)
	if _, ok := f.packages[key]; !ok {
		return nil, terraformpackage.ErrNotFound
	}
	var out []terraformpackage.Version
	for _, v := range f.versions[key] {
		out = append(out, v)
	}
	return out, nil
}

func (f *fakeTFModulePackageStore) GetVersion(ctx context.Context, tenantID, namespace, name, system, version string) (terraformpackage.Version, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	key := tfModulePkgKey(tenantID, namespace, name, system)
	if _, ok := f.packages[key]; !ok {
		return terraformpackage.Version{}, terraformpackage.ErrNotFound
	}
	v, ok := f.versions[key][version]
	if !ok {
		return terraformpackage.Version{}, terraformpackage.ErrNotFound
	}
	return v, nil
}

func (f *fakeTFModulePackageStore) PutVersion(ctx context.Context, tenantID, namespace, name, system string, v terraformpackage.Version, store func(ctx context.Context) error) (terraformpackage.Package, terraformpackage.Version, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	key := tfModulePkgKey(tenantID, namespace, name, system)
	if _, exists := f.versions[key][v.Version]; exists {
		return terraformpackage.Package{}, terraformpackage.Version{}, terraformpackage.ErrVersionExists
	}
	// Holding f.mu across store stands in for the claim's row lock.
	if err := store(ctx); err != nil {
		return terraformpackage.Package{}, terraformpackage.Version{}, err
	}
	p, ok := f.packages[key]
	if !ok {
		p = &terraformpackage.Package{ID: key, TenantID: tenantID, Namespace: namespace, Name: name, System: system, CreatedAt: time.Now()}
		f.packages[key] = p
		f.versions[key] = map[string]terraformpackage.Version{}
	}
	v.CreatedAt = time.Now()
	f.versions[key][v.Version] = v
	p.UpdatedAt = time.Now()
	return *p, v, nil
}

var _ terraformpackage.Store = (*fakeTFModulePackageStore)(nil)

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

func newTFModulePublishTestDeps(t *testing.T, licensed bool) api.Deps {
	t.Helper()
	return newTFModulePublishTestDepsWithStore(t, licensed, newFakeTFModulePackageStore())
}

// newTFModulePublishTestDepsWithStore is newTFModulePublishTestDeps with a
// chosen terraformpackage.Store behind both the upload route and the reads.
func newTFModulePublishTestDepsWithStore(t *testing.T, licensed bool, packages terraformpackage.Store) api.Deps {
	t.Helper()
	deps, _ := newTFModulePublishTestDepsWithEntitlement(t, newFakeEntitlement(licensed), packages)
	return deps
}

// newTFModulePublishTestDepsWithEntitlement also hands back the fake
// entitlement so a test can lapse the license after uploading.
func newTFModulePublishTestDepsWithEntitlement(t *testing.T, ent *fakeEntitlement, packages terraformpackage.Store) (api.Deps, *fakeEntitlement) {
	t.Helper()
	memStore := memstore.New()
	reg := registry.NewManager()
	gw := cache.New(reg, memStore)
	handler := &terraformhosted.Handler{Store: packages, Gateway: gw, Usage: &fakeUsageStore{}, Entitlement: ent}

	return api.Deps{
		Registry: reg,
		Gateway:  gw,
		Tokens: &fakeTokenStore{
			validToken: "cg_test",
			principal:  auth.Principal{TenantID: "t1", OrganizationID: "org1", Role: tenancy.RoleMember, RoleID: string(tenancy.RoleMember)},
		},
		PermissionResolver:    api.NewPermissionResolver(rbactest.NewStore(), nil),
		TerraformModuleHosted: handler,
		Usage:                 &fakeUsageStore{},
		RateLimitTokens:       ratelimit.NewTokenBucket(),
		RateLimitConcurrency:  ratelimit.NewConcurrencyLimiter(),
		ExtendRoutes: func(engine *gin.Engine, admin *gin.RouterGroup, d api.Deps) {
			handler.RegisterRoutes(admin)
		},
	}, ent
}

func doUploadRequest(t *testing.T, router http.Handler, token, namespace, name, system, version, content string) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, newUploadRequest(t, token, "t1", namespace, name, system, version, content))
	return rec
}

func newUploadRequest(t *testing.T, token, tenantID, namespace, name, system, version, content string) *http.Request {
	t.Helper()
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	for k, v := range map[string]string{"namespace": namespace, "name": name, "system": system, "version": version} {
		if err := mw.WriteField(k, v); err != nil {
			t.Fatalf("write field %s: %v", k, err)
		}
	}
	part, err := mw.CreateFormFile("archive", "module.tar.gz")
	if err != nil {
		t.Fatalf("create archive field: %v", err)
	}
	if _, err := part.Write([]byte(content)); err != nil {
		t.Fatalf("write archive bytes: %v", err)
	}
	if err := mw.Close(); err != nil {
		t.Fatalf("close multipart writer: %v", err)
	}

	req := httptest.NewRequest(http.MethodPost, "/api/v1/tenants/"+tenantID+"/terraform-modules", &body)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set("Authorization", "Bearer "+token)
	return req
}

func doTFModuleRequest(router http.Handler, path, token string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, path, nil)
	req.Header.Set("Authorization", "Bearer "+token)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	return rec
}

func TestTFModuleUpload_ThenGetVersionsDownloadArchive(t *testing.T) {
	deps := newTFModulePublishTestDeps(t, true)
	router := api.NewRouter(deps)

	rec := doUploadRequest(t, router, "cg_test", "acme", "vpc", "aws", "1.0.0", "tarball-bytes")
	if rec.Code != http.StatusCreated {
		t.Fatalf("upload status = %d, body = %s", rec.Code, rec.Body.String())
	}

	rec = doTFModuleRequest(router, "/terraform/modules/v1/acme/vpc/aws/versions", "cg_test")
	if rec.Code != http.StatusOK {
		t.Fatalf("versions GET: status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var doc struct {
		Modules []struct {
			Versions []struct{ Version string }
		}
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &doc); err != nil || len(doc.Modules) != 1 || len(doc.Modules[0].Versions) != 1 || doc.Modules[0].Versions[0].Version != "1.0.0" {
		t.Fatalf("versions doc = %s", rec.Body.String())
	}

	rec = doTFModuleRequest(router, "/terraform/modules/v1/acme/vpc/aws/1.0.0/download", "cg_test")
	if rec.Code != http.StatusNoContent {
		t.Fatalf("download-meta: status = %d, body = %s", rec.Code, rec.Body.String())
	}
	archiveURL := rec.Header().Get("X-Terraform-Get")
	if !strings.Contains(archiveURL, "/terraform/modules/v1/archive/acme/vpc/aws/1.0.0/") {
		t.Fatalf("X-Terraform-Get = %q, want the archive route for acme/vpc/aws/1.0.0", archiveURL)
	}
	// Without the type, Terraform and OpenTofu treat the URL as HTML.
	if !strings.HasSuffix(archiveURL, "?archive=tar.gz") {
		t.Fatalf("X-Terraform-Get = %q, want ?archive=tar.gz suffix", archiveURL)
	}

	// The download-meta response's own advertised path is host-relative
	// to kurra itself (SelfBaseURL) — hit it the same way a real
	// terraform CLI would, via the exact path segment after the host.
	archivePath := archiveURL[strings.Index(archiveURL, "/terraform/modules/v1/archive/"):]
	rec = doTFModuleRequest(router, archivePath, "cg_test")
	if rec.Code != http.StatusOK || rec.Body.String() != "tarball-bytes" {
		t.Fatalf("archive GET: status = %d, body = %q", rec.Code, rec.Body.String())
	}
}

func TestTFModuleUpload_DuplicateVersion_Returns409(t *testing.T) {
	deps := newTFModulePublishTestDeps(t, true)
	router := api.NewRouter(deps)

	if rec := doUploadRequest(t, router, "cg_test", "acme", "vpc", "aws", "1.0.0", "v1"); rec.Code != http.StatusCreated {
		t.Fatalf("first upload: status = %d", rec.Code)
	}
	rec := doUploadRequest(t, router, "cg_test", "acme", "vpc", "aws", "1.0.0", "v1-again")
	if rec.Code != http.StatusConflict {
		t.Fatalf("re-upload same version: status = %d, want 409, body = %s", rec.Code, rec.Body.String())
	}

	// The rejected re-upload must not touch the original archive.
	if rec := fetchArchive(t, router, "acme", "vpc", "aws", "1.0.0"); rec.Code != http.StatusOK || rec.Body.String() != "v1" {
		t.Fatalf("original archive: status = %d, body = %q, want 200 and %q", rec.Code, rec.Body.String(), "v1")
	}
}

// fetchArchive follows download-meta's X-Terraform-Get to the archive,
// the way the terraform CLI does.
func fetchArchive(t *testing.T, router http.Handler, namespace, name, system, version string) *httptest.ResponseRecorder {
	t.Helper()
	rec := doTFModuleRequest(router, "/terraform/modules/v1/"+namespace+"/"+name+"/"+system+"/"+version+"/download", "cg_test")
	if rec.Code != http.StatusNoContent {
		t.Fatalf("download-meta: status = %d, body = %s", rec.Code, rec.Body.String())
	}
	archiveURL := rec.Header().Get("X-Terraform-Get")
	i := strings.Index(archiveURL, "/terraform/modules/v1/archive/")
	if i < 0 {
		t.Fatalf("X-Terraform-Get = %q, want the archive route", archiveURL)
	}
	return doTFModuleRequest(router, archiveURL[i:], "cg_test")
}

// failingPutStore fails PutVersion with a non-duplicate error once fail is set.
type failingPutStore struct {
	*fakeTFModulePackageStore
	fail bool
}

var errPutFailed = errors.New("database unavailable")

func (f *failingPutStore) PutVersion(ctx context.Context, tenantID, namespace, name, system string, v terraformpackage.Version, store func(ctx context.Context) error) (terraformpackage.Package, terraformpackage.Version, error) {
	if f.fail {
		return terraformpackage.Package{}, terraformpackage.Version{}, errPutFailed
	}
	return f.fakeTFModulePackageStore.PutVersion(ctx, tenantID, namespace, name, system, v, store)
}

// An upload that fails for any reason other than a duplicate must not
// overwrite or delete the archive already stored for that version.
func TestTFModuleUpload_FailedUploadKeepsOriginal(t *testing.T) {
	packages := &failingPutStore{fakeTFModulePackageStore: newFakeTFModulePackageStore()}
	router := api.NewRouter(newTFModulePublishTestDepsWithStore(t, true, packages))

	if rec := doUploadRequest(t, router, "cg_test", "acme", "vpc", "aws", "1.0.0", "v1"); rec.Code != http.StatusCreated {
		t.Fatalf("first upload: status = %d", rec.Code)
	}

	packages.fail = true
	if rec := doUploadRequest(t, router, "cg_test", "acme", "vpc", "aws", "1.0.0", "v1-again"); rec.Code != http.StatusInternalServerError {
		t.Fatalf("failing re-upload: status = %d, want 500, body = %s", rec.Code, rec.Body.String())
	}
	packages.fail = false

	if rec := fetchArchive(t, router, "acme", "vpc", "aws", "1.0.0"); rec.Code != http.StatusOK || rec.Body.String() != "v1" {
		t.Fatalf("original archive: status = %d, body = %q, want 200 and %q", rec.Code, rec.Body.String(), "v1")
	}
}

func TestTFModuleUpload_UnlicensedOrgForbidden(t *testing.T) {
	deps := newTFModulePublishTestDeps(t, false)
	router := api.NewRouter(deps)

	rec := doUploadRequest(t, router, "cg_test", "acme", "vpc", "aws", "1.0.0", "v1")
	if rec.Code != http.StatusForbidden {
		t.Fatalf("unlicensed upload: status = %d, want 403, body = %s", rec.Code, rec.Body.String())
	}
}

// A license that lapses after an upload stops further uploads but never
// reads: versions, download metadata and the archive keep working.
func TestTFModuleUpload_LapsedLicenseKeepsReads(t *testing.T) {
	deps, ent := newTFModulePublishTestDepsWithEntitlement(t, newFakeEntitlement(true), newFakeTFModulePackageStore())
	router := api.NewRouter(deps)

	if rec := doUploadRequest(t, router, "cg_test", "acme", "vpc", "aws", "1.0.0", "v1"); rec.Code != http.StatusCreated {
		t.Fatalf("licensed upload: status = %d, body = %s", rec.Code, rec.Body.String())
	}
	ent.licensed.Store(false)

	rec := doUploadRequest(t, router, "cg_test", "acme", "vpc", "aws", "2.0.0", "v2")
	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "not licensed") {
		t.Fatalf("upload after lapse: status = %d, body = %s, want 403 naming the license", rec.Code, rec.Body.String())
	}

	rec = doTFModuleRequest(router, "/terraform/modules/v1/acme/vpc/aws/versions", "cg_test")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"1.0.0"`) || strings.Contains(rec.Body.String(), `"2.0.0"`) {
		t.Fatalf("versions after lapse: status = %d, body = %s", rec.Code, rec.Body.String())
	}
	rec = doTFModuleRequest(router, "/terraform/modules/v1/acme/vpc/aws/1.0.0/download", "cg_test")
	if rec.Code != http.StatusNoContent || rec.Header().Get("X-Terraform-Get") == "" {
		t.Fatalf("download-meta after lapse: status = %d", rec.Code)
	}
	if rec := fetchArchive(t, router, "acme", "vpc", "aws", "1.0.0"); rec.Code != http.StatusOK || rec.Body.String() != "v1" {
		t.Fatalf("archive after lapse: status = %d, body = %q", rec.Code, rec.Body.String())
	}
}

func TestTFModuleUpload_MissingFieldsRejected(t *testing.T) {
	deps := newTFModulePublishTestDeps(t, true)
	router := api.NewRouter(deps)

	rec := doUploadRequest(t, router, "cg_test", "acme", "", "aws", "1.0.0", "v1")
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("missing name: status = %d, want 400, body = %s", rec.Code, rec.Body.String())
	}
}

// TestTFModuleUpload_RejectsPathTraversal is the regression test for the
// security-audit finding that namespace/name/system/version — form
// fields joined directly into the storage key — were only checked for
// non-emptiness.
func TestTFModuleUpload_RejectsPathTraversal(t *testing.T) {
	deps := newTFModulePublishTestDeps(t, true)
	router := api.NewRouter(deps)

	cases := []struct {
		name                         string
		namespace, mod, system, vers string
	}{
		{"traversal in namespace", "../../../etc", "vpc", "aws", "1.0.0"},
		{"traversal in name", "acme", "../../../etc", "aws", "1.0.0"},
		{"traversal in system", "acme", "vpc", "../../../etc", "1.0.0"},
		{"traversal in version", "acme", "vpc", "aws", "../../../1.0.0"},
		{"slash in namespace", "acme/evil", "vpc", "aws", "1.0.0"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := doUploadRequest(t, router, "cg_test", tc.namespace, tc.mod, tc.system, tc.vers, "v1")
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want 400 (body: %s)", rec.Code, rec.Body.String())
			}
		})
	}
}

func (f *fakeTokenStore) LastUsedForUsers(ctx context.Context, tenantID string, userIDs []string) (map[string]time.Time, error) {
	return nil, nil
}
