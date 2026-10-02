package composerhosted_test

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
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
	"github.com/kurra-dev/kurra/internal/composerhosted"
	"github.com/kurra-dev/kurra/internal/composerpackage"
	"github.com/kurra-dev/kurra/internal/composerupstream"
	"github.com/kurra-dev/kurra/internal/entitlement"
	"github.com/kurra-dev/kurra/internal/ratelimit"
	"github.com/kurra-dev/kurra/internal/rbac/rbactest"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/storage"
	"github.com/kurra-dev/kurra/internal/storage/memstore"
	"github.com/kurra-dev/kurra/internal/tenancy"
	"github.com/kurra-dev/kurra/internal/usage"
)

// fakeComposerPackageStore is an in-memory composerpackage.Store, keyed
// by tenantID+upstreamID+vendor+name. Mirrors gomodpublish_test.go's
// fakeGoModPackageStore shape.
type fakeComposerPackageStore struct {
	mu       sync.Mutex
	packages map[string]*composerpackage.Package
	versions map[string]map[string]composerpackage.Version
}

func newFakeComposerPackageStore() *fakeComposerPackageStore {
	return &fakeComposerPackageStore{
		packages: make(map[string]*composerpackage.Package),
		versions: make(map[string]map[string]composerpackage.Version),
	}
}

func composerPkgKey(tenantID, upstreamID, vendor, name string) string {
	return tenantID + "/" + upstreamID + "/" + vendor + "/" + name
}

func (f *fakeComposerPackageStore) GetPackage(ctx context.Context, tenantID, upstreamID, vendor, name string) (composerpackage.Package, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	p, ok := f.packages[composerPkgKey(tenantID, upstreamID, vendor, name)]
	if !ok {
		return composerpackage.Package{}, composerpackage.ErrNotFound
	}
	return *p, nil
}

func (f *fakeComposerPackageStore) ListVersions(ctx context.Context, tenantID, upstreamID, vendor, name string) ([]composerpackage.Version, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	key := composerPkgKey(tenantID, upstreamID, vendor, name)
	if _, ok := f.packages[key]; !ok {
		return nil, composerpackage.ErrNotFound
	}
	var out []composerpackage.Version
	for _, v := range f.versions[key] {
		out = append(out, v)
	}
	return out, nil
}

func (f *fakeComposerPackageStore) GetVersion(ctx context.Context, tenantID, upstreamID, vendor, name, version string) (composerpackage.Version, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	key := composerPkgKey(tenantID, upstreamID, vendor, name)
	if _, ok := f.packages[key]; !ok {
		return composerpackage.Version{}, composerpackage.ErrNotFound
	}
	v, ok := f.versions[key][version]
	if !ok {
		return composerpackage.Version{}, composerpackage.ErrNotFound
	}
	return v, nil
}

func (f *fakeComposerPackageStore) PutVersion(ctx context.Context, tenantID, upstreamID, vendor, name string, v composerpackage.Version, store func(ctx context.Context) error) (composerpackage.Package, composerpackage.Version, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	key := composerPkgKey(tenantID, upstreamID, vendor, name)
	p, ok := f.packages[key]
	if !ok {
		p = &composerpackage.Package{ID: key, TenantID: tenantID, UpstreamID: upstreamID, Vendor: vendor, Name: name, CreatedAt: time.Now()}
		f.packages[key] = p
		f.versions[key] = map[string]composerpackage.Version{}
	}
	if _, exists := f.versions[key][v.Version]; exists {
		return composerpackage.Package{}, composerpackage.Version{}, composerpackage.ErrVersionExists
	}
	// Holding f.mu across store stands in for the claim's row lock.
	if err := store(ctx); err != nil {
		return composerpackage.Package{}, composerpackage.Version{}, err
	}
	v.CreatedAt = time.Now()
	f.versions[key][v.Version] = v
	p.UpdatedAt = time.Now()
	return *p, v, nil
}

func (f *fakeComposerPackageStore) HostedNames(ctx context.Context, tenantID string, names []string) (map[string]bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make(map[string]bool)
	for _, name := range names {
		for _, p := range f.packages {
			if p.TenantID == tenantID && strings.EqualFold(p.Vendor+"/"+p.Name, name) {
				out[name] = true
			}
		}
	}
	return out, nil
}

var _ composerpackage.Store = (*fakeComposerPackageStore)(nil)

// fakeComposerUpstreamStore is an in-memory composerupstream.Store, keyed
// by ID, scoped by tenantID the same way the real postgres.Store is.
type fakeComposerUpstreamStore struct {
	mu   sync.Mutex
	rows map[string]composerupstream.Upstream
	next int
}

func newFakeComposerUpstreamStore() *fakeComposerUpstreamStore {
	return &fakeComposerUpstreamStore{rows: make(map[string]composerupstream.Upstream)}
}

func (f *fakeComposerUpstreamStore) CreateUpstream(ctx context.Context, tenantID, name, slug, upstreamBase, kind string) (composerupstream.Upstream, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, row := range f.rows {
		if row.TenantID == tenantID && row.Slug == slug {
			return composerupstream.Upstream{}, composerupstream.ErrSlugTaken
		}
	}
	f.next++
	up := composerupstream.Upstream{
		ID: fmt.Sprintf("up%d", f.next), TenantID: tenantID, Name: name, Slug: slug,
		UpstreamBase: upstreamBase, Kind: kind, CreatedAt: time.Now(),
	}
	f.rows[up.ID] = up
	return up, nil
}

func (f *fakeComposerUpstreamStore) GetUpstreamBySlug(ctx context.Context, tenantID, slug string) (composerupstream.Upstream, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, row := range f.rows {
		if row.TenantID == tenantID && row.Slug == slug {
			return row, nil
		}
	}
	return composerupstream.Upstream{}, composerupstream.ErrNotFound
}

func (f *fakeComposerUpstreamStore) GetUpstream(ctx context.Context, tenantID, id string) (composerupstream.Upstream, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	row, ok := f.rows[id]
	if !ok || row.TenantID != tenantID {
		return composerupstream.Upstream{}, composerupstream.ErrNotFound
	}
	return row, nil
}

func (f *fakeComposerUpstreamStore) ListUpstreams(ctx context.Context, tenantID string, filter composerupstream.ListFilter) (composerupstream.UpstreamPage, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []composerupstream.Upstream
	for _, row := range f.rows {
		if row.TenantID == tenantID {
			out = append(out, row)
		}
	}
	return composerupstream.UpstreamPage{Records: out}, nil
}

func (f *fakeComposerUpstreamStore) CountUpstreams(ctx context.Context, tenantID string) (int, error) {
	page, _ := f.ListUpstreams(ctx, tenantID, composerupstream.ListFilter{})
	return len(page.Records), nil
}

func (f *fakeComposerUpstreamStore) DeleteUpstream(ctx context.Context, tenantID, id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	row, ok := f.rows[id]
	if !ok || row.TenantID != tenantID {
		return composerupstream.ErrNotFound
	}
	delete(f.rows, id)
	return nil
}

var _ composerupstream.Store = (*fakeComposerUpstreamStore)(nil)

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
func (f *fakeTokenStore) LastUsedForUsers(ctx context.Context, tenantID string, userIDs []string) (map[string]time.Time, error) {
	return nil, nil
}

type fakeUsageStore struct{}

func (f *fakeUsageStore) RecordRequest(ctx context.Context, tenantID, ecosystem string, bytes int64, hit bool) error {
	return nil
}
func (f *fakeUsageStore) TenantUsage(ctx context.Context, tenantID string) ([]usage.Counters, error) {
	return nil, nil
}

// fakeEntitlement grants only FeatureHostedRegistry, and only while licensed
// is set.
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
	return f.licensed.Load() && feature == entitlement.FeatureHostedRegistry, nil
}

func newComposerPublishTestDeps(t *testing.T, licensed bool) (api.Deps, *fakeComposerUpstreamStore, string) {
	t.Helper()
	deps, upstreams, id, _ := newComposerPublishTestDepsEnt(t, licensed)
	return deps, upstreams, id
}

// newComposerPublishTestDepsEnt also returns the entitlement, so a test can
// lapse the license after publishing.
func newComposerPublishTestDepsEnt(t *testing.T, licensed bool) (api.Deps, *fakeComposerUpstreamStore, string, *fakeEntitlement) {
	t.Helper()
	upstreams := newFakeComposerUpstreamStore()
	up, err := upstreams.CreateUpstream(context.Background(), "t1", "Self-hosted", "self-hosted", "https://example.invalid", composerupstream.KindPublished)
	if err != nil {
		t.Fatalf("seed upstream: %v", err)
	}
	ent := newFakeEntitlement(licensed)
	deps := newComposerPublishTestDepsEntWith(ent, newFakeComposerPackageStore(), upstreams, memstore.New())
	return deps, upstreams, up.ID, ent
}

func newComposerPublishTestDepsWith(licensed bool, packages composerpackage.Store, upstreams composerupstream.Store, blobs storage.Store) api.Deps {
	return newComposerPublishTestDepsEntWith(newFakeEntitlement(licensed), packages, upstreams, blobs)
}

func newComposerPublishTestDepsEntWith(ent *fakeEntitlement, packages composerpackage.Store, upstreams composerupstream.Store, blobs storage.Store) api.Deps {
	reg := registry.NewManager()
	gw := cache.New(reg, blobs)

	ext := &composerhosted.Handler{Store: packages, ComposerUpstreams: upstreams, Gateway: gw, Usage: &fakeUsageStore{}, Entitlement: ent}

	return api.Deps{
		Registry:          reg,
		Gateway:           gw,
		ComposerUpstreams: upstreams,
		Tokens: &fakeTokenStore{
			validToken: "cg_test",
			principal:  auth.Principal{TenantID: "t1", OrganizationID: "org1", Role: tenancy.RoleMember, RoleID: string(tenancy.RoleMember)},
		},
		PermissionResolver:   api.NewPermissionResolver(rbactest.NewStore(), nil),
		ComposerHosted:       ext,
		Usage:                &fakeUsageStore{},
		RateLimitTokens:      ratelimit.NewTokenBucket(),
		RateLimitConcurrency: ratelimit.NewConcurrencyLimiter(),
		ExtendRoutes: func(engine *gin.Engine, admin *gin.RouterGroup, d api.Deps) {
			composerhosted.RegisterRoutes(admin, packages, upstreams, gw, ent)
		},
	}
}

func buildComposerZip(t *testing.T, name, version string) []byte {
	t.Helper()
	return buildComposerZipWith(t, name, "")
}

// buildComposerZipWith adds a README.md holding payload when it's set, so
// two uploads of one name/version can carry different bytes.
func buildComposerZipWith(t *testing.T, name, payload string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)

	composerJSON, err := json.Marshal(map[string]any{"name": name, "type": "library"})
	if err != nil {
		t.Fatalf("marshal composer.json: %v", err)
	}
	w, err := zw.Create("composer.json")
	if err != nil {
		t.Fatalf("create composer.json entry: %v", err)
	}
	if _, err := w.Write(composerJSON); err != nil {
		t.Fatalf("write composer.json: %v", err)
	}
	if payload != "" {
		w, err := zw.Create("README.md")
		if err != nil {
			t.Fatalf("create README.md entry: %v", err)
		}
		if _, err := w.Write([]byte(payload)); err != nil {
			t.Fatalf("write README.md: %v", err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("close zip: %v", err)
	}
	return buf.Bytes()
}

func doComposerUploadRequest(t *testing.T, router http.Handler, token, upstreamID, version string, zipBytes []byte) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, newComposerUploadRequest(t, token, "t1", upstreamID, version, zipBytes))
	return rec
}

func newComposerUploadRequest(t *testing.T, token, tenantID, upstreamID, version string, zipBytes []byte) *http.Request {
	t.Helper()
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	if err := mw.WriteField("version", version); err != nil {
		t.Fatalf("write version field: %v", err)
	}
	part, err := mw.CreateFormFile("zip", "package.zip")
	if err != nil {
		t.Fatalf("create zip field: %v", err)
	}
	if _, err := part.Write(zipBytes); err != nil {
		t.Fatalf("write zip bytes: %v", err)
	}
	if err := mw.Close(); err != nil {
		t.Fatalf("close multipart writer: %v", err)
	}

	req := httptest.NewRequest(http.MethodPost, "/api/v1/tenants/"+tenantID+"/composer-upstreams/"+upstreamID+"/packages", &body)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set("Authorization", "Bearer "+token)
	return req
}

func doComposerGetRequest(router http.Handler, path, token string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, path, nil)
	req.SetBasicAuth("token", token)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	return rec
}

func TestComposerUpload_ThenPackagesJSONAndP2(t *testing.T) {
	deps, _, upstreamID := newComposerPublishTestDeps(t, true)
	router := api.NewRouter(deps)

	zipBytes := buildComposerZip(t, "acme/foo", "1.0.0")
	rec := doComposerUploadRequest(t, router, "cg_test", upstreamID, "1.0.0", zipBytes)
	if rec.Code != http.StatusCreated {
		t.Fatalf("upload status = %d, body = %s", rec.Code, rec.Body.String())
	}

	rec = doComposerGetRequest(router, "/composer/self-hosted/packages.json", "cg_test")
	if rec.Code != http.StatusOK {
		t.Fatalf("packages.json GET: status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var root struct {
		MetadataURL string `json:"metadata-url"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &root); err != nil || root.MetadataURL == "" {
		t.Fatalf("packages.json body = %s, want a metadata-url", rec.Body.String())
	}

	rec = doComposerGetRequest(router, "/composer/self-hosted/p2/acme/foo.json", "cg_test")
	if rec.Code != http.StatusOK {
		t.Fatalf("p2 GET: status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var p2 struct {
		Packages map[string][]struct {
			Version string         `json:"version"`
			Dist    map[string]any `json:"dist"`
		} `json:"packages"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &p2); err != nil {
		t.Fatalf("p2 body = %s: %v", rec.Body.String(), err)
	}
	versions := p2.Packages["acme/foo"]
	if len(versions) != 1 || versions[0].Version != "1.0.0" {
		t.Fatalf("p2 packages[acme/foo] = %+v, want one entry at 1.0.0", versions)
	}
	distURL, _ := versions[0].Dist["url"].(string)
	if distURL == "" {
		t.Fatalf("p2 entry missing dist.url: %+v", versions[0])
	}

	distPath := distURL[len("http://example.com"):]
	rec = doComposerGetRequest(router, distPath, "cg_test")
	if rec.Code != http.StatusOK || !bytes.Equal(rec.Body.Bytes(), zipBytes) {
		t.Fatalf("dist GET %s: status = %d, len = %d, want %d", distPath, rec.Code, rec.Body.Len(), len(zipBytes))
	}
}

func TestComposerUpload_DuplicateVersion_Returns409(t *testing.T) {
	deps, _, upstreamID := newComposerPublishTestDeps(t, true)
	router := api.NewRouter(deps)

	zipBytes := buildComposerZip(t, "acme/foo", "1.0.0")
	if rec := doComposerUploadRequest(t, router, "cg_test", upstreamID, "1.0.0", zipBytes); rec.Code != http.StatusCreated {
		t.Fatalf("first upload: status = %d", rec.Code)
	}
	rec := doComposerUploadRequest(t, router, "cg_test", upstreamID, "1.0.0", zipBytes)
	if rec.Code != http.StatusConflict {
		t.Fatalf("re-upload same version: status = %d, want 409, body = %s", rec.Code, rec.Body.String())
	}
	rec = doComposerUploadRequest(t, router, "cg_test", upstreamID, "1.0.0", buildComposerZipWith(t, "acme/foo", "different bytes"))
	if rec.Code != http.StatusConflict {
		t.Fatalf("re-upload with different bytes: status = %d, want 409, body = %s", rec.Code, rec.Body.String())
	}
	if rec := doComposerGetRequest(router, "/composer/self-hosted/files/acme/foo/1.0.0.zip", "cg_test"); rec.Code != http.StatusOK || !bytes.Equal(rec.Body.Bytes(), zipBytes) {
		t.Fatalf("a rejected re-upload must not disturb the published zip: status = %d", rec.Code)
	}
}

// Dev versions are write-once today like releases; making a re-upload move
// the branch needs a superseded-version state that does not exist yet.
func TestComposerUpload_DevVersionReupload_KeepsOriginal(t *testing.T) {
	deps, _, upstreamID := newComposerPublishTestDeps(t, true)
	router := api.NewRouter(deps)

	zipBytes := buildComposerZipWith(t, "acme/foo", "main at commit 1")
	if rec := doComposerUploadRequest(t, router, "cg_test", upstreamID, "dev-main", zipBytes); rec.Code != http.StatusCreated {
		t.Fatalf("first dev-main upload: status = %d, body = %s", rec.Code, rec.Body.String())
	}
	rec := doComposerUploadRequest(t, router, "cg_test", upstreamID, "dev-main", buildComposerZipWith(t, "acme/foo", "main at commit 2"))
	if rec.Code != http.StatusConflict {
		t.Fatalf("dev-main re-upload: status = %d, want 409, body = %s", rec.Code, rec.Body.String())
	}
	if rec := doComposerGetRequest(router, "/composer/self-hosted/files/acme/foo/dev-main.zip", "cg_test"); rec.Code != http.StatusOK || !bytes.Equal(rec.Body.Bytes(), zipBytes) {
		t.Fatalf("dev-main zip after a rejected re-upload: status = %d, want 200 with the original bytes", rec.Code)
	}
}

func TestComposerUpload_UnlicensedOrgForbidden(t *testing.T) {
	deps, _, upstreamID := newComposerPublishTestDeps(t, false)
	router := api.NewRouter(deps)

	zipBytes := buildComposerZip(t, "acme/foo", "1.0.0")
	rec := doComposerUploadRequest(t, router, "cg_test", upstreamID, "1.0.0", zipBytes)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("unlicensed upload: status = %d, want 403, body = %s", rec.Code, rec.Body.String())
	}
}

// A license that lapses after publishing refuses new uploads but keeps the
// repository readable.
func TestComposerUpload_LapsedLicense_RefusesWritesKeepsReads(t *testing.T) {
	deps, _, upstreamID, ent := newComposerPublishTestDepsEnt(t, true)
	router := api.NewRouter(deps)

	zipBytes := buildComposerZip(t, "acme/foo", "1.0.0")
	if rec := doComposerUploadRequest(t, router, "cg_test", upstreamID, "1.0.0", zipBytes); rec.Code != http.StatusCreated {
		t.Fatalf("upload while licensed: status = %d, body = %s", rec.Code, rec.Body.String())
	}

	ent.licensed.Store(false)

	rec := doComposerUploadRequest(t, router, "cg_test", upstreamID, "1.1.0", buildComposerZip(t, "acme/foo", "1.1.0"))
	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "not licensed") {
		t.Fatalf("upload after the license lapsed: status = %d, body = %s, want 403 naming the license", rec.Code, rec.Body.String())
	}
	if rec := doComposerGetRequest(router, "/composer/self-hosted/packages.json", "cg_test"); rec.Code != http.StatusOK {
		t.Fatalf("packages.json after the license lapsed: status = %d", rec.Code)
	}
	if rec := doComposerGetRequest(router, "/composer/self-hosted/p2/acme/foo.json", "cg_test"); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"1.0.0"`) {
		t.Fatalf("p2 after the license lapsed: status = %d, body = %s", rec.Code, rec.Body.String())
	}
	if rec := doComposerGetRequest(router, "/composer/self-hosted/files/acme/foo/1.0.0.zip", "cg_test"); rec.Code != http.StatusOK || !bytes.Equal(rec.Body.Bytes(), zipBytes) {
		t.Fatalf("dist after the license lapsed: status = %d", rec.Code)
	}
	if rec := doComposerGetRequest(router, "/composer/self-hosted/p2/acme/foo.json", "cg_test"); strings.Contains(rec.Body.String(), `"1.1.0"`) {
		t.Fatalf("a refused upload must not publish a version: %s", rec.Body.String())
	}
}

func TestComposerUpload_RejectsMissingComposerJSON(t *testing.T) {
	deps, _, upstreamID := newComposerPublishTestDeps(t, true)
	router := api.NewRouter(deps)

	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	if _, err := zw.Create("README.md"); err != nil {
		t.Fatalf("create entry: %v", err)
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("close zip: %v", err)
	}

	rec := doComposerUploadRequest(t, router, "cg_test", upstreamID, "1.0.0", buf.Bytes())
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("zip with no composer.json: status = %d, want 400, body = %s", rec.Code, rec.Body.String())
	}
}

func TestComposerUpload_RejectsMirrorKindUpstream(t *testing.T) {
	deps, upstreams, _ := newComposerPublishTestDeps(t, true)
	router := api.NewRouter(deps)

	mirror, err := upstreams.CreateUpstream(context.Background(), "t1", "Packagist", "packagist", "https://repo.packagist.org", composerupstream.KindMirror)
	if err != nil {
		t.Fatalf("create mirror upstream: %v", err)
	}

	zipBytes := buildComposerZip(t, "acme/foo", "1.0.0")
	rec := doComposerUploadRequest(t, router, "cg_test", mirror.ID, "1.0.0", zipBytes)
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("upload against a mirror upstream: status = %d, want 422, body = %s", rec.Code, rec.Body.String())
	}
}
