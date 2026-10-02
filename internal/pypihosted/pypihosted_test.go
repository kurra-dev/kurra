package pypihosted_test

import (
	"bytes"
	"context"
	"encoding/json"
	"mime/multipart"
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
	"github.com/kurra-dev/kurra/internal/pypihosted"
	"github.com/kurra-dev/kurra/internal/pypipackage"
	"github.com/kurra-dev/kurra/internal/ratelimit"
	"github.com/kurra-dev/kurra/internal/rbac/rbactest"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/registry/pypi"
	"github.com/kurra-dev/kurra/internal/storage/memstore"
	"github.com/kurra-dev/kurra/internal/tenancy"
	"github.com/kurra-dev/kurra/internal/usage"
)

// fakePyPIPackageStore is an in-memory pypipackage.Store, keyed by
// tenantID+normalizedName (Package -> File, no separate Version table).
type fakePyPIPackageStore struct {
	mu       sync.Mutex
	packages map[string]*pypipackage.Package
	files    map[string]map[string]pypipackage.File // pkgKey -> filename -> File
}

func newFakePyPIPackageStore() *fakePyPIPackageStore {
	return &fakePyPIPackageStore{
		packages: make(map[string]*pypipackage.Package),
		files:    make(map[string]map[string]pypipackage.File),
	}
}

func pypiPkgKey(tenantID, normalizedName string) string { return tenantID + "/" + normalizedName }

func (f *fakePyPIPackageStore) GetPackage(ctx context.Context, tenantID, normalizedName string) (pypipackage.Package, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	p, ok := f.packages[pypiPkgKey(tenantID, normalizedName)]
	if !ok {
		return pypipackage.Package{}, pypipackage.ErrNotFound
	}
	return *p, nil
}

func (f *fakePyPIPackageStore) ListFiles(ctx context.Context, tenantID, normalizedName string) ([]pypipackage.File, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	key := pypiPkgKey(tenantID, normalizedName)
	if _, ok := f.packages[key]; !ok {
		return nil, pypipackage.ErrNotFound
	}
	var out []pypipackage.File
	for _, file := range f.files[key] {
		out = append(out, file)
	}
	return out, nil
}

func (f *fakePyPIPackageStore) GetFile(ctx context.Context, tenantID, normalizedName, filename string) (pypipackage.File, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	file, ok := f.files[pypiPkgKey(tenantID, normalizedName)][filename]
	if !ok {
		return pypipackage.File{}, pypipackage.ErrNotFound
	}
	return file, nil
}

func (f *fakePyPIPackageStore) PutFile(ctx context.Context, tenantID, normalizedName, displayName string, file pypipackage.File, store func(ctx context.Context) error) (pypipackage.Package, pypipackage.File, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	key := pypiPkgKey(tenantID, normalizedName)
	if _, exists := f.files[key][file.Filename]; exists {
		return pypipackage.Package{}, pypipackage.File{}, pypipackage.ErrFileExists
	}
	// Holding f.mu across store stands in for the claim's row lock.
	if err := store(ctx); err != nil {
		return pypipackage.Package{}, pypipackage.File{}, err
	}
	p, ok := f.packages[key]
	if !ok {
		p = &pypipackage.Package{ID: key, TenantID: tenantID, NormalizedName: normalizedName, DisplayName: displayName, CreatedAt: time.Now()}
		f.packages[key] = p
		f.files[key] = map[string]pypipackage.File{}
	}
	file.CreatedAt = time.Now()
	f.files[key][file.Filename] = file
	p.UpdatedAt = time.Now()
	return *p, file, nil
}

func (f *fakePyPIPackageStore) DeleteRelease(ctx context.Context, tenantID, normalizedName, version string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	key := pypiPkgKey(tenantID, normalizedName)
	files, ok := f.files[key]
	if !ok {
		return pypipackage.ErrNotFound
	}
	removed := false
	for name, file := range files {
		if file.Version == version {
			delete(files, name)
			removed = true
		}
	}
	if !removed {
		return pypipackage.ErrNotFound
	}
	if len(files) == 0 {
		delete(f.packages, key)
	}
	return nil
}

var _ pypipackage.Store = (*fakePyPIPackageStore)(nil)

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

// fakeEntitlement grants only FeatureHostedRegistry, and only while
// licensed is set.
type fakeEntitlement struct{ licensed bool }

func (f *fakeEntitlement) LimitsFor(ctx context.Context, organizationID string) (entitlement.Limits, error) {
	return entitlement.Limits{}, nil
}
func (f *fakeEntitlement) HasFeature(ctx context.Context, organizationID string, feature entitlement.Feature) (bool, error) {
	return f.licensed && feature == entitlement.FeatureHostedRegistry, nil
}

func newPyPIPublishTestDeps(t *testing.T, licensed bool) api.Deps {
	t.Helper()
	store := memstore.New()
	reg := registry.NewManager()
	reg.Register(pypi.New())
	packages := newFakePyPIPackageStore()
	gw := cache.New(reg, store)
	ent := &fakeEntitlement{licensed: licensed}

	return api.Deps{
		Registry: reg,
		Gateway:  gw,
		Tokens: &fakeTokenStore{
			validToken: "cg_test",
			principal:  auth.Principal{TenantID: "t1", OrganizationID: "org1", Role: tenancy.RoleMember, RoleID: string(tenancy.RoleMember)},
		},
		PermissionResolver:   api.NewPermissionResolver(rbactest.NewStore(), nil),
		PyPIHosted:           &pypihosted.Handler{Store: packages, Gateway: gw, Usage: &fakeUsageStore{}, Entitlement: ent},
		Usage:                &fakeUsageStore{},
		RateLimitTokens:      ratelimit.NewTokenBucket(),
		RateLimitConcurrency: ratelimit.NewConcurrencyLimiter(),
		ExtendRoutes: func(engine *gin.Engine, admin *gin.RouterGroup, d api.Deps) {
			pypihosted.RegisterRoutes(admin, packages)
		},
	}
}

// buildUploadBody builds a real multipart/form-data body matching
// twine's own Warehouse legacy-upload shape — repeated "classifiers"
// values included, to exercise the multi-value round-trip into
// File.Metadata for real.
func buildUploadBody(t *testing.T, name, version, content string) (body *bytes.Buffer, contentType string) {
	t.Helper()
	body = &bytes.Buffer{}
	mw := multipart.NewWriter(body)

	fields := map[string]string{
		":action":          "file_upload",
		"protocol_version": "1",
		"name":             name,
		"version":          version,
		"filetype":         "sdist",
		"pyversion":        "source",
		"md5_digest":       "deadbeef", // client-declared — must be ignored, never trusted
		"sha256_digest":    "deadbeef",
	}
	for k, v := range fields {
		if err := mw.WriteField(k, v); err != nil {
			t.Fatalf("write field %s: %v", k, err)
		}
	}
	for _, c := range []string{"Programming Language :: Python :: 3", "License :: OSI Approved :: MIT License"} {
		if err := mw.WriteField("classifiers", c); err != nil {
			t.Fatalf("write classifiers: %v", err)
		}
	}

	part, err := mw.CreateFormFile("content", name+"-"+version+".tar.gz")
	if err != nil {
		t.Fatalf("create content field: %v", err)
	}
	if _, err := part.Write([]byte(content)); err != nil {
		t.Fatalf("write content: %v", err)
	}
	if err := mw.Close(); err != nil {
		t.Fatalf("close multipart writer: %v", err)
	}
	return body, mw.FormDataContentType()
}

func doUploadRequest(t *testing.T, router http.Handler, token, name, version, content string) *httptest.ResponseRecorder {
	t.Helper()
	body, contentType := buildUploadBody(t, name, version, content)
	req := httptest.NewRequest(http.MethodPost, "/pypi/legacy/", body)
	req.Header.Set("Content-Type", contentType)
	req.SetBasicAuth("__token__", token)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	return rec
}

// doPyPIRequest authenticates the way pip's user:token@host convention
// does — HTTP Basic, token as the password (see withPypiAuth's doc).
func doPyPIRequest(router http.Handler, method, path, token string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, nil)
	req.SetBasicAuth("__token__", token)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	return rec
}

func doAdminRequest(router http.Handler, method, path, token string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, nil)
	req.Header.Set("Authorization", "Bearer "+token)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	return rec
}

func TestPyPIUpload_ThenGetSimpleIndexAndFile(t *testing.T) {
	deps := newPyPIPublishTestDeps(t, true)
	router := api.NewRouter(deps)

	rec := doUploadRequest(t, router, "cg_test", "My-Package", "1.0.0", "sdist-bytes")
	if rec.Code != http.StatusOK {
		t.Fatalf("upload status = %d, body = %s", rec.Code, rec.Body.String())
	}

	// Real pip/twine normalize before constructing the URL — a request
	// arriving already-normalized ("my-package") is the realistic case,
	// even though the upload itself declared "My-Package".
	rec = doPyPIRequest(router, http.MethodGet, "/pypi/simple/my-package/", "cg_test")
	if rec.Code != http.StatusOK {
		t.Fatalf("simple-index GET status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var doc struct {
		Name     string           `json:"name"`
		Versions []string         `json:"versions"`
		Files    []map[string]any `json:"files"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &doc); err != nil {
		t.Fatalf("invalid simple-index JSON: %v", err)
	}
	if doc.Name != "My-Package" {
		t.Fatalf("simple-index name = %q, want the original display name %q", doc.Name, "My-Package")
	}
	if len(doc.Versions) != 1 || doc.Versions[0] != "1.0.0" {
		t.Fatalf("simple-index versions = %v, want [1.0.0]", doc.Versions)
	}
	if len(doc.Files) != 1 || doc.Files[0]["filename"] != "My-Package-1.0.0.tar.gz" {
		t.Fatalf("simple-index files = %v", doc.Files)
	}

	rec = doPyPIRequest(router, http.MethodGet, "/pypi/files/my-package/My-Package-1.0.0.tar.gz", "cg_test")
	if rec.Code != http.StatusOK || rec.Body.String() != "sdist-bytes" {
		t.Fatalf("file GET: status = %d, body = %q", rec.Code, rec.Body.String())
	}
}

func TestPyPIUpload_DuplicateFile_Returns409(t *testing.T) {
	deps := newPyPIPublishTestDeps(t, true)
	router := api.NewRouter(deps)

	if rec := doUploadRequest(t, router, "cg_test", "my-package", "1.0.0", "v1"); rec.Code != http.StatusOK {
		t.Fatalf("first upload: status = %d", rec.Code)
	}
	rec := doUploadRequest(t, router, "cg_test", "my-package", "1.0.0", "v1-again")
	if rec.Code != http.StatusConflict {
		t.Fatalf("re-upload same filename: status = %d, want 409", rec.Code)
	}

	// The rejected re-upload must not touch the original file.
	rec = doPyPIRequest(router, http.MethodGet, "/pypi/files/my-package/my-package-1.0.0.tar.gz", "cg_test")
	if rec.Code != http.StatusOK || rec.Body.String() != "v1" {
		t.Fatalf("original file after rejected re-upload: status = %d, body = %q, want 200 %q", rec.Code, rec.Body.String(), "v1")
	}
}

// buildUploadBodyWithFilename is buildUploadBody, but lets the test pick
// the uploaded part's own Content-Disposition filename independently of
// name/version — the vector the client-declared-filename half of the
// path-traversal finding actually exploits.
func buildUploadBodyWithFilename(t *testing.T, name, version, filename, content string) (body *bytes.Buffer, contentType string) {
	t.Helper()
	body = &bytes.Buffer{}
	mw := multipart.NewWriter(body)
	for k, v := range map[string]string{
		":action": "file_upload", "protocol_version": "1",
		"name": name, "version": version, "filetype": "sdist", "pyversion": "source",
	} {
		if err := mw.WriteField(k, v); err != nil {
			t.Fatalf("write field %s: %v", k, err)
		}
	}
	part, err := mw.CreateFormFile("content", filename)
	if err != nil {
		t.Fatalf("create content field: %v", err)
	}
	if _, err := part.Write([]byte(content)); err != nil {
		t.Fatalf("write content: %v", err)
	}
	if err := mw.Close(); err != nil {
		t.Fatalf("close multipart writer: %v", err)
	}
	return body, mw.FormDataContentType()
}

// TestPyPIUpload_RejectsPathTraversal is the regression test for the
// security-audit finding that version (a form field) and the uploaded
// part's own client-declared filename both flowed straight into the
// storage key with no traversal check.
func TestPyPIUpload_RejectsPathTraversal(t *testing.T) {
	deps := newPyPIPublishTestDeps(t, true)
	router := api.NewRouter(deps)

	t.Run("traversal in name", func(t *testing.T) {
		rec := doUploadRequest(t, router, "cg_test", "../../../etc/evil", "1.0.0", "sdist-bytes")
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("status = %d, want 400 (body: %s)", rec.Code, rec.Body.String())
		}
	})

	t.Run("traversal in version", func(t *testing.T) {
		rec := doUploadRequest(t, router, "cg_test", "my-package", "../../../1.0.0", "sdist-bytes")
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("status = %d, want 400 (body: %s)", rec.Code, rec.Body.String())
		}
	})

	// A traversal-shaped Content-Disposition filename on the uploaded part
	// is neutralized before application code ever sees it — Go's
	// mime/multipart.Part.FileName() runs it through filepath.Base(), so
	// header.Filename can never actually contain "../" — but the
	// registry.HasPathTraversalSegment(header.Filename) check added
	// alongside the name/version checks above stays in as defense in
	// depth in case that stdlib behavior ever changes; assert the upload
	// still succeeds safely (basenamed), not that it's rejected.
	t.Run("a directory-qualified uploaded filename is safely reduced to its base name", func(t *testing.T) {
		body, contentType := buildUploadBodyWithFilename(t, "my-package", "1.0.0", "../../../etc/evil.tar.gz", "sdist-bytes")
		req := httptest.NewRequest(http.MethodPost, "/pypi/legacy/", body)
		req.Header.Set("Content-Type", contentType)
		req.SetBasicAuth("__token__", "cg_test")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body: %s)", rec.Code, rec.Body.String())
		}
	})
}

func TestPyPIUpload_UnlicensedOrgForbidden(t *testing.T) {
	deps := newPyPIPublishTestDeps(t, false)
	router := api.NewRouter(deps)

	rec := doUploadRequest(t, router, "cg_test", "my-package", "1.0.0", "v1")
	if rec.Code != http.StatusForbidden {
		t.Fatalf("unlicensed upload: status = %d, want 403", rec.Code)
	}
	// twine prints the response body, so it must say why.
	if !strings.Contains(rec.Body.String(), "not licensed") {
		t.Fatalf("403 body = %q, want a not-licensed message", rec.Body.String())
	}
	if _, err := deps.PyPIHosted.(*pypihosted.Handler).Store.GetPackage(t.Context(), "t1", "my-package"); err == nil {
		t.Fatal("refused upload was stored")
	}
}

func TestPyPIUpload_LicensedOrgAccepted(t *testing.T) {
	deps := newPyPIPublishTestDeps(t, true)
	router := api.NewRouter(deps)

	rec := doUploadRequest(t, router, "cg_test", "my-package", "1.0.0", "v1")
	if rec.Code != http.StatusOK {
		t.Fatalf("licensed upload: status = %d, want 200 (body: %s)", rec.Code, rec.Body.String())
	}
}

// A license that lapses after the upload stops further uploads but never
// reads or removal: the tenant keeps serving and can still delete what it
// published.
func TestPyPIHosted_LapsedLicenseKeepsReadingAndRemoval(t *testing.T) {
	deps := newPyPIPublishTestDeps(t, true)
	router := api.NewRouter(deps)
	if rec := doUploadRequest(t, router, "cg_test", "my-package", "1.0.0", "v1"); rec.Code != http.StatusOK {
		t.Fatalf("upload: status = %d", rec.Code)
	}

	deps.PyPIHosted.(*pypihosted.Handler).Entitlement.(*fakeEntitlement).licensed = false

	if rec := doUploadRequest(t, router, "cg_test", "my-package", "1.0.1", "v2"); rec.Code != http.StatusForbidden {
		t.Fatalf("lapsed upload: status = %d, want 403", rec.Code)
	}
	if rec := doPyPIRequest(router, http.MethodGet, "/pypi/simple/my-package/", "cg_test"); rec.Code != http.StatusOK {
		t.Fatalf("lapsed simple-index GET: status = %d, want 200", rec.Code)
	}
	rec := doPyPIRequest(router, http.MethodGet, "/pypi/files/my-package/my-package-1.0.0.tar.gz", "cg_test")
	if rec.Code != http.StatusOK || rec.Body.String() != "v1" {
		t.Fatalf("lapsed file GET: status = %d, body = %q, want 200 %q", rec.Code, rec.Body.String(), "v1")
	}
	if rec := doAdminRequest(router, http.MethodDelete, "/api/v1/tenants/t1/pypi-packages/my-package/1.0.0", "cg_test"); rec.Code != http.StatusNoContent {
		t.Fatalf("lapsed admin delete: status = %d, want 204 (body: %s)", rec.Code, rec.Body.String())
	}
}

func TestPyPIAdminDelete_RemovesRelease(t *testing.T) {
	deps := newPyPIPublishTestDeps(t, true)
	router := api.NewRouter(deps)

	if rec := doUploadRequest(t, router, "cg_test", "my-package", "1.0.0", "v1"); rec.Code != http.StatusOK {
		t.Fatalf("upload: status = %d", rec.Code)
	}

	rec := doAdminRequest(router, http.MethodDelete, "/api/v1/tenants/t1/pypi-packages/my-package/1.0.0", "cg_test")
	if rec.Code != http.StatusNoContent {
		t.Fatalf("admin delete: status = %d, body = %s", rec.Code, rec.Body.String())
	}

	rec = doAdminRequest(router, http.MethodDelete, "/api/v1/tenants/t1/pypi-packages/my-package/1.0.0", "cg_test")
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

// Regression test: HandleUpload used to write the file straight to
// storage via Gateway.PutDirect, which never touches Gateway.Catalog —
// so an uploaded PyPI package never got a cached_artifacts row at all,
// and the console's package-detail page 404s for it. Switching to
// Gateway.PopulateFromBytes (same store+hash+RecordCache bookkeeping
// every proxied fetch already gets) is the fix; this pins the wiring so
// it can't silently regress back to PutDirect.
func TestPyPIUpload_RecordsCatalogEntry(t *testing.T) {
	deps := newPyPIPublishTestDeps(t, true)
	recorder := &fakeCatalogRecorder{}
	deps.Gateway.Catalog = recorder
	router := api.NewRouter(deps)

	rec := doUploadRequest(t, router, "cg_test", "my-package", "1.0.0", "v1")
	if rec.Code != http.StatusOK {
		t.Fatalf("upload: status = %d, body = %s", rec.Code, rec.Body.String())
	}

	if recorder.calls != 1 {
		t.Fatalf("RecordCache calls = %d, want 1", recorder.calls)
	}
	if recorder.art.Ecosystem != "pypi-published" || recorder.art.Name != "my-package" {
		t.Fatalf("recorded art = %+v, want ecosystem pypi-published, name my-package", recorder.art)
	}
	if recorder.sha256 == "" || recorder.sri == "" {
		t.Fatalf("recorded sha256/sri = %q/%q, want both populated", recorder.sha256, recorder.sri)
	}
}

func (f *fakeTokenStore) LastUsedForUsers(ctx context.Context, tenantID string, userIDs []string) (map[string]time.Time, error) {
	return nil, nil
}
