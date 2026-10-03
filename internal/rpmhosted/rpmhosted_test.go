package rpmhosted_test

import (
	"bytes"
	"compress/gzip"
	"context"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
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
	"github.com/kurra-dev/kurra/internal/rpmheader/rpmheadertest"
	"github.com/kurra-dev/kurra/internal/rpmhosted"
	"github.com/kurra-dev/kurra/internal/rpmpackage"
	"github.com/kurra-dev/kurra/internal/rpmupstream"
	"github.com/kurra-dev/kurra/internal/storage"
	"github.com/kurra-dev/kurra/internal/storage/memstore"
	"github.com/kurra-dev/kurra/internal/tenancy"
	"github.com/kurra-dev/kurra/internal/usage"
)

// testRPMFixture is a trivial, real .rpm built with a throwaway Fedora
// container's rpmbuild (kurra-test 1.0.0-1 noarch, no files). There's no
// write-side RPM library in this repo to build one purely in Go.
const testRPMFixture = "testdata/kurra-test-1.0.0-1.noarch.rpm"

type fakeRPMPackageStore struct {
	mu       sync.Mutex
	packages map[string]rpmpackage.Package
}

func newFakeRPMPackageStore() *fakeRPMPackageStore {
	return &fakeRPMPackageStore{packages: make(map[string]rpmpackage.Package)}
}

func (f *fakeRPMPackageStore) ListPackages(ctx context.Context, tenantID, upstreamID string) ([]rpmpackage.Package, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []rpmpackage.Package
	for _, p := range f.packages {
		if p.TenantID == tenantID && p.UpstreamID == upstreamID {
			out = append(out, p)
		}
	}
	return out, nil
}

func (f *fakeRPMPackageStore) GetPackage(ctx context.Context, tenantID, upstreamID, name, version, release, arch string) (rpmpackage.Package, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, p := range f.packages {
		if p.TenantID == tenantID && p.UpstreamID == upstreamID && p.Name == name && p.Version == version && p.Release == release && p.Arch == arch {
			return p, nil
		}
	}
	return rpmpackage.Package{}, rpmpackage.ErrNotFound
}

func (f *fakeRPMPackageStore) PutPackage(ctx context.Context, tenantID, upstreamID string, p rpmpackage.Package, store func(ctx context.Context) error) (rpmpackage.Package, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	key := fmt.Sprintf("%s/%s/%s/%s/%s/%s", tenantID, upstreamID, p.Name, p.Version, p.Release, p.Arch)
	if _, exists := f.packages[key]; exists {
		return rpmpackage.Package{}, rpmpackage.ErrPackageExists
	}
	// Holding f.mu across store stands in for the claim's lock.
	if err := store(ctx); err != nil {
		return rpmpackage.Package{}, err
	}
	p.TenantID = tenantID
	p.UpstreamID = upstreamID
	p.CreatedAt = time.Now()
	f.packages[key] = p
	return p, nil
}

var _ rpmpackage.Store = (*fakeRPMPackageStore)(nil)

type fakeRPMUpstreamStore struct {
	mu   sync.Mutex
	rows map[string]rpmupstream.Upstream
	next int
}

func newFakeRPMUpstreamStore() *fakeRPMUpstreamStore {
	return &fakeRPMUpstreamStore{rows: make(map[string]rpmupstream.Upstream)}
}

func (f *fakeRPMUpstreamStore) CreateUpstream(ctx context.Context, tenantID, name, slug, upstreamBase, kind string) (rpmupstream.Upstream, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, row := range f.rows {
		if row.TenantID == tenantID && row.Slug == slug {
			return rpmupstream.Upstream{}, rpmupstream.ErrSlugTaken
		}
	}
	f.next++
	up := rpmupstream.Upstream{
		ID: fmt.Sprintf("up%d", f.next), TenantID: tenantID, Name: name, Slug: slug,
		UpstreamBase: upstreamBase, Kind: kind, CreatedAt: time.Now(),
	}
	f.rows[up.ID] = up
	return up, nil
}

func (f *fakeRPMUpstreamStore) GetUpstreamBySlug(ctx context.Context, tenantID, slug string) (rpmupstream.Upstream, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, row := range f.rows {
		if row.TenantID == tenantID && row.Slug == slug {
			return row, nil
		}
	}
	return rpmupstream.Upstream{}, rpmupstream.ErrNotFound
}

func (f *fakeRPMUpstreamStore) GetUpstream(ctx context.Context, tenantID, id string) (rpmupstream.Upstream, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	row, ok := f.rows[id]
	if !ok || row.TenantID != tenantID {
		return rpmupstream.Upstream{}, rpmupstream.ErrNotFound
	}
	return row, nil
}

func (f *fakeRPMUpstreamStore) ListUpstreams(ctx context.Context, tenantID string, filter rpmupstream.ListFilter) (rpmupstream.UpstreamPage, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []rpmupstream.Upstream
	for _, row := range f.rows {
		if row.TenantID == tenantID {
			out = append(out, row)
		}
	}
	return rpmupstream.UpstreamPage{Records: out}, nil
}

func (f *fakeRPMUpstreamStore) CountUpstreams(ctx context.Context, tenantID string) (int, error) {
	page, _ := f.ListUpstreams(ctx, tenantID, rpmupstream.ListFilter{})
	return len(page.Records), nil
}

func (f *fakeRPMUpstreamStore) DeleteUpstream(ctx context.Context, tenantID, id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	row, ok := f.rows[id]
	if !ok || row.TenantID != tenantID {
		return rpmupstream.ErrNotFound
	}
	delete(f.rows, id)
	return nil
}

var _ rpmupstream.Store = (*fakeRPMUpstreamStore)(nil)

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

type fakeEntitlement struct{ licensed atomic.Bool }

func (f *fakeEntitlement) LimitsFor(ctx context.Context, organizationID string) (entitlement.Limits, error) {
	return entitlement.Limits{}, nil
}
func (f *fakeEntitlement) HasFeature(ctx context.Context, organizationID string, feature entitlement.Feature) (bool, error) {
	return f.licensed.Load() && feature == entitlement.FeatureHostedRegistry, nil
}

func newRPMPublishTestDeps(t *testing.T, licensed bool) (api.Deps, *fakeRPMUpstreamStore, string) {
	t.Helper()
	upstreams := newFakeRPMUpstreamStore()
	up, err := upstreams.CreateUpstream(context.Background(), "t1", "Self-hosted", "self-hosted", "https://example.invalid", rpmupstream.KindPublished)
	if err != nil {
		t.Fatalf("seed upstream: %v", err)
	}
	deps := newRPMPublishTestDepsWith(licensed, newFakeRPMPackageStore(), upstreams, memstore.New())
	return deps, upstreams, up.ID
}

func newRPMPublishTestDepsWith(licensed bool, packages rpmpackage.Store, upstreams rpmupstream.Store, blobs storage.Store) api.Deps {
	reg := registry.NewManager()
	gw := cache.New(reg, blobs)
	ent := &fakeEntitlement{}
	ent.licensed.Store(licensed)

	ext := &rpmhosted.Handler{Store: packages, RPMUpstreams: upstreams, Gateway: gw, Usage: &fakeUsageStore{}, Entitlement: ent}

	return api.Deps{
		Registry:     reg,
		Gateway:      gw,
		RPMUpstreams: upstreams,
		Tokens: &fakeTokenStore{
			validToken: "cg_test",
			principal:  auth.Principal{TenantID: "t1", OrganizationID: "org1", Role: tenancy.RoleMember, RoleID: string(tenancy.RoleMember)},
		},
		PermissionResolver:   api.NewPermissionResolver(rbactest.NewStore(), nil),
		RPMHosted:            ext,
		Usage:                &fakeUsageStore{},
		RateLimitTokens:      ratelimit.NewTokenBucket(),
		RateLimitConcurrency: ratelimit.NewConcurrencyLimiter(),
		ExtendRoutes: func(engine *gin.Engine, admin *gin.RouterGroup, d api.Deps) {
			rpmhosted.RegisterRoutes(admin, packages, upstreams, gw, ent)
		},
	}
}

func readRPMFixture(t *testing.T) []byte {
	t.Helper()
	b, err := os.ReadFile(testRPMFixture)
	if err != nil {
		t.Fatalf("read fixture %s: %v", testRPMFixture, err)
	}
	return b
}

func doRPMUploadRequest(t *testing.T, router http.Handler, token, upstreamID string, rpmBytes []byte) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, newRPMUploadRequest(t, token, "t1", upstreamID, rpmBytes))
	return rec
}

func newRPMUploadRequest(t *testing.T, token, tenantID, upstreamID string, rpmBytes []byte) *http.Request {
	t.Helper()
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	part, err := mw.CreateFormFile("rpm", "package.rpm")
	if err != nil {
		t.Fatalf("create rpm field: %v", err)
	}
	if _, err := part.Write(rpmBytes); err != nil {
		t.Fatalf("write rpm bytes: %v", err)
	}
	if err := mw.Close(); err != nil {
		t.Fatalf("close multipart writer: %v", err)
	}

	req := httptest.NewRequest(http.MethodPost, "/api/v1/tenants/"+tenantID+"/rpm-upstreams/"+upstreamID+"/packages", &body)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set("Authorization", "Bearer "+token)
	return req
}

// rpmVariant is the fixture with payload appended: the same NEVRA (the
// header parser never reads past the header) but different bytes.
func rpmVariant(t *testing.T, payload string) []byte {
	t.Helper()
	return append(readRPMFixture(t), payload...)
}

func doRPMGetRequest(router http.Handler, path, token string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, path, nil)
	req.SetBasicAuth("token", token)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	return rec
}

func gunzip(t *testing.T, b []byte) []byte {
	t.Helper()
	zr, err := gzip.NewReader(bytes.NewReader(b))
	if err != nil {
		t.Fatalf("gzip.NewReader: %v", err)
	}
	defer func() { _ = zr.Close() }()
	out, err := io.ReadAll(zr)
	if err != nil {
		t.Fatalf("gunzip: %v", err)
	}
	return out
}

func TestRPMUpload_ThenRepodataAndPackageFile(t *testing.T) {
	deps, _, upstreamID := newRPMPublishTestDeps(t, true)
	router := api.NewRouter(deps)
	rpmBytes := readRPMFixture(t)

	rec := doRPMUploadRequest(t, router, "cg_test", upstreamID, rpmBytes)
	if rec.Code != http.StatusCreated {
		t.Fatalf("upload status = %d, body = %s", rec.Code, rec.Body.String())
	}

	rec = doRPMGetRequest(router, "/rpm/self-hosted/repodata/repomd.xml", "cg_test")
	if rec.Code != http.StatusOK {
		t.Fatalf("repomd.xml GET: status = %d, body = %s", rec.Code, rec.Body.String())
	}
	if !bytes.Contains(rec.Body.Bytes(), []byte("primary.xml.gz")) {
		t.Fatalf("repomd.xml doesn't reference primary.xml.gz: %s", rec.Body.String())
	}

	rec = doRPMGetRequest(router, "/rpm/self-hosted/repodata/primary.xml.gz", "cg_test")
	if rec.Code != http.StatusOK {
		t.Fatalf("primary.xml.gz GET: status = %d", rec.Code)
	}
	primary := gunzip(t, rec.Body.Bytes())
	if !bytes.Contains(primary, []byte("kurra-test")) || !bytes.Contains(primary, []byte(`ver="1.0.0"`)) {
		t.Fatalf("primary.xml doesn't describe kurra-test 1.0.0: %s", primary)
	}
	if !bytes.Contains(primary, []byte("Packages/kurra-test-1.0.0-1.noarch.rpm")) {
		t.Fatalf("primary.xml location is not the expected package path: %s", primary)
	}

	for _, p := range []string{"filelists.xml.gz", "other.xml.gz"} {
		if rec := doRPMGetRequest(router, "/rpm/self-hosted/repodata/"+p, "cg_test"); rec.Code != http.StatusOK {
			t.Fatalf("%s GET: status = %d", p, rec.Code)
		}
	}

	rec = doRPMGetRequest(router, "/rpm/self-hosted/Packages/kurra-test-1.0.0-1.noarch.rpm", "cg_test")
	if rec.Code != http.StatusOK || !bytes.Equal(rec.Body.Bytes(), rpmBytes) {
		t.Fatalf("package GET: status = %d, len = %d, want %d", rec.Code, rec.Body.Len(), len(rpmBytes))
	}
}

func TestRPMUpload_DuplicateNEVRA_Returns409(t *testing.T) {
	deps, _, upstreamID := newRPMPublishTestDeps(t, true)
	router := api.NewRouter(deps)
	rpmBytes := readRPMFixture(t)

	if rec := doRPMUploadRequest(t, router, "cg_test", upstreamID, rpmBytes); rec.Code != http.StatusCreated {
		t.Fatalf("first upload: status = %d", rec.Code)
	}
	if rec := doRPMUploadRequest(t, router, "cg_test", upstreamID, rpmBytes); rec.Code != http.StatusConflict {
		t.Fatalf("re-upload same NEVRA: status = %d, want 409, body = %s", rec.Code, rec.Body.String())
	}
	if rec := doRPMUploadRequest(t, router, "cg_test", upstreamID, rpmVariant(t, "different bytes")); rec.Code != http.StatusConflict {
		t.Fatalf("re-upload same NEVRA with different bytes: status = %d, want 409, body = %s", rec.Code, rec.Body.String())
	}
	if rec := doRPMGetRequest(router, "/rpm/self-hosted/Packages/kurra-test-1.0.0-1.noarch.rpm", "cg_test"); rec.Code != http.StatusOK || !bytes.Equal(rec.Body.Bytes(), rpmBytes) {
		t.Fatalf("a rejected re-upload must not disturb the published package: status = %d", rec.Code)
	}
}

func TestRPMUpload_UnlicensedOrgForbidden(t *testing.T) {
	deps, _, upstreamID := newRPMPublishTestDeps(t, false)
	router := api.NewRouter(deps)

	rec := doRPMUploadRequest(t, router, "cg_test", upstreamID, readRPMFixture(t))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("unlicensed upload: status = %d, want 403, body = %s", rec.Code, rec.Body.String())
	}
}

// A license that lapses after publishing stops new uploads but never
// reads: the repository keeps serving what it already holds.
func TestRPMUpload_LapsedLicenseStillServesReads(t *testing.T) {
	deps, _, upstreamID := newRPMPublishTestDeps(t, true)
	router := api.NewRouter(deps)
	rpmBytes := readRPMFixture(t)

	if rec := doRPMUploadRequest(t, router, "cg_test", upstreamID, rpmBytes); rec.Code != http.StatusCreated {
		t.Fatalf("upload while licensed: status = %d, body = %s", rec.Code, rec.Body.String())
	}
	deps.RPMHosted.(*rpmhosted.Handler).Entitlement.(*fakeEntitlement).licensed.Store(false)

	if rec := doRPMUploadRequest(t, router, "cg_test", upstreamID, rpmVariant(t, "second")); rec.Code != http.StatusForbidden {
		t.Fatalf("upload after the license lapsed: status = %d, want 403", rec.Code)
	}
	for _, p := range []string{"repodata/repomd.xml", "repodata/primary.xml.gz"} {
		if rec := doRPMGetRequest(router, "/rpm/self-hosted/"+p, "cg_test"); rec.Code != http.StatusOK {
			t.Fatalf("%s after the license lapsed: status = %d, want 200", p, rec.Code)
		}
	}
	rec := doRPMGetRequest(router, "/rpm/self-hosted/Packages/kurra-test-1.0.0-1.noarch.rpm", "cg_test")
	if rec.Code != http.StatusOK || !bytes.Equal(rec.Body.Bytes(), rpmBytes) {
		t.Fatalf("package GET after the license lapsed: status = %d, want 200 with the published bytes", rec.Code)
	}
}

// An unparseable rpm is a 422 on the "rpm" field, not a 400:
// the multipart request itself is well formed.
func TestRPMUpload_RejectsGarbageFile(t *testing.T) {
	deps, _, upstreamID := newRPMPublishTestDeps(t, true)
	router := api.NewRouter(deps)

	rec := doRPMUploadRequest(t, router, "cg_test", upstreamID, []byte("not an rpm file"))
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("garbage upload: status = %d, want 422, body = %s", rec.Code, rec.Body.String())
	}
}

// Hostile headers from the parser probes: the old parser
// panicked on C/C2/J/P, allocated 381 MiB on D and 32 GiB on the 264-byte
// D2, and accepted E (zeroed header magic). Each must be a cheap 422.
func TestRPMUpload_HostileHeadersRejected(t *testing.T) {
	deps, _, upstreamID := newRPMPublishTestDeps(t, true)
	router := api.NewRouter(deps)
	corpus := rpmheadertest.Hostile()

	for _, name := range []string{"C", "C2", "D", "D2", "E", "H", "J", "K2", "P"} {
		t.Run(name, func(t *testing.T) {
			var before, after runtime.MemStats
			runtime.GC()
			runtime.ReadMemStats(&before)
			rec := doRPMUploadRequest(t, router, "cg_test", upstreamID, corpus[name])
			runtime.ReadMemStats(&after)
			if rec.Code != http.StatusUnprocessableEntity {
				t.Errorf("status = %d, want 422, body = %s", rec.Code, rec.Body.String())
			}
			if alloc := after.TotalAlloc - before.TotalAlloc; alloc > 16<<20 {
				t.Errorf("upload of a %d-byte file allocated %d bytes", len(corpus[name]), alloc)
			}
		})
	}
	if rec := doRPMGetRequest(router, "/rpm/self-hosted/repodata/primary.xml.gz", "cg_test"); rec.Code != http.StatusOK ||
		bytes.Contains(gunzip(t, rec.Body.Bytes()), []byte("<package")) {
		t.Fatalf("a rejected upload was published: status = %d", rec.Code)
	}
}

// Real rpms whose files or weak deps panicked the old parser's accessors:
// v4 with LONGFILESIZES (a file over 4 GiB), Supplements-only packages,
// and v6. The upload reads every field, so each must still publish.
func TestRPMUpload_RealPackagesWithLongFileSizesSupplementsAndV6(t *testing.T) {
	for _, tc := range []struct{ fixture, nevra string }{
		{"unsigned-v4.vfy-big-1.0-1.noarch.hdr.rpm", "vfy-big-1.0-1.noarch.rpm"},
		{"unsigned-v4.vfy-sup-1.0-1.noarch.rpm", "vfy-sup-1.0-1.noarch.rpm"},
		{"distro.hunspell-de-20240224-5.fc44.noarch.hdr.rpm", "hunspell-de-20240224-5.fc44.noarch.rpm"},
		{"unsigned-v6.vfy-rich-2.5_git1-7.fc44.noarch.rpm", "vfy-rich-2.5^git1-7.fc44.noarch.rpm"},
	} {
		t.Run(tc.fixture, func(t *testing.T) {
			deps, _, upstreamID := newRPMPublishTestDeps(t, true)
			router := api.NewRouter(deps)
			b, err := os.ReadFile(filepath.Join("../rpmheader/testdata/rpms", tc.fixture))
			if err != nil {
				t.Fatal(err)
			}
			if rec := doRPMUploadRequest(t, router, "cg_test", upstreamID, b); rec.Code != http.StatusCreated {
				t.Fatalf("upload status = %d, body = %s", rec.Code, rec.Body.String())
			}
			rec := doRPMGetRequest(router, "/rpm/self-hosted/Packages/"+tc.nevra, "cg_test")
			if rec.Code != http.StatusOK || !bytes.Equal(rec.Body.Bytes(), b) {
				t.Fatalf("package GET: status = %d", rec.Code)
			}
		})
	}
}

func TestRPMUpload_RejectsMirrorKindUpstream(t *testing.T) {
	deps, upstreams, _ := newRPMPublishTestDeps(t, true)
	router := api.NewRouter(deps)

	mirror, err := upstreams.CreateUpstream(context.Background(), "t1", "EPEL", "epel", "https://download.fedoraproject.org/pub/epel/9/Everything/x86_64", rpmupstream.KindMirror)
	if err != nil {
		t.Fatalf("create mirror upstream: %v", err)
	}

	rec := doRPMUploadRequest(t, router, "cg_test", mirror.ID, readRPMFixture(t))
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("upload against a mirror upstream: status = %d, want 422, body = %s", rec.Code, rec.Body.String())
	}
}
