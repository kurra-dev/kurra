package rubygemshosted_test

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/entitlement"
	"github.com/kurra-dev/kurra/internal/ratelimit"
	"github.com/kurra-dev/kurra/internal/rbac/rbactest"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/registry/rubygems"
	"github.com/kurra-dev/kurra/internal/rubygemshosted"
	"github.com/kurra-dev/kurra/internal/rubygemspackage"
	"github.com/kurra-dev/kurra/internal/storage/memstore"
	"github.com/kurra-dev/kurra/internal/tenancy"
	"github.com/kurra-dev/kurra/internal/usage"
)

// testGemFixture is a real gem built with `gem build` in a throwaway
// ruby container (kurra-test 1.0.0, runtime dep rake >= 12.0, < 14,
// required_ruby_version >= 2.7).
const testGemFixture = "testdata/kurra-test-1.0.0.gem"

type fakeStore struct {
	mu   sync.Mutex
	rows []rubygemspackage.NamedVersion
}

func (f *fakeStore) ListVersions(ctx context.Context, tenantID, name string) ([]rubygemspackage.Version, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []rubygemspackage.Version
	for _, r := range f.rows {
		if r.Name == name {
			out = append(out, r.Version)
		}
	}
	if out == nil {
		return nil, rubygemspackage.ErrNotFound
	}
	return out, nil
}

func (f *fakeStore) ListAllVersions(ctx context.Context, tenantID string) ([]rubygemspackage.NamedVersion, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]rubygemspackage.NamedVersion(nil), f.rows...), nil
}

func (f *fakeStore) GetByFilename(ctx context.Context, tenantID, filename string) (rubygemspackage.NamedVersion, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, r := range f.rows {
		if r.Version.Filename(r.Name) == filename {
			return r, nil
		}
	}
	return rubygemspackage.NamedVersion{}, rubygemspackage.ErrNotFound
}

func (f *fakeStore) PutVersion(ctx context.Context, tenantID, name string, v rubygemspackage.Version, store func(ctx context.Context) error) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, r := range f.rows {
		if r.Name == name && r.Version.Version == v.Version && r.Version.Platform == v.Platform {
			return rubygemspackage.ErrVersionExists
		}
	}
	// Holding f.mu across store stands in for the claim's row lock.
	if err := store(ctx); err != nil {
		return err
	}
	v.CreatedAt = time.Now()
	f.rows = append(f.rows, rubygemspackage.NamedVersion{Name: name, Version: v})
	return nil
}

func (f *fakeStore) SetYanked(ctx context.Context, tenantID, name, version, platform string, yanked bool) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	for i, r := range f.rows {
		if r.Name == name && r.Version.Version == version && r.Version.Platform == platform {
			f.rows[i].Version.Yanked = yanked
			return nil
		}
	}
	return rubygemspackage.ErrNotFound
}

type fakeTokenStore struct{ principal auth.Principal }

func (f *fakeTokenStore) CreateToken(ctx context.Context, tenantID, name string, role tenancy.Role, createdBy string) (auth.Token, error) {
	return auth.Token{}, nil
}
func (f *fakeTokenStore) VerifyToken(ctx context.Context, plaintext string) (auth.Principal, error) {
	if plaintext != "cg_test" {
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

type fakeEntitlement struct{ licensed bool }

func (f *fakeEntitlement) LimitsFor(ctx context.Context, organizationID string) (entitlement.Limits, error) {
	return entitlement.Limits{}, nil
}
func (f *fakeEntitlement) HasFeature(ctx context.Context, organizationID string, feature entitlement.Feature) (bool, error) {
	return f.licensed, nil
}

func newRouter(t *testing.T, licensed bool) http.Handler {
	t.Helper()
	return api.NewRouter(newDeps(t, licensed))
}

func newDeps(t *testing.T, licensed bool) api.Deps {
	t.Helper()
	mirror := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/versions" {
			_, _ = w.Write([]byte("created_at: 2026-01-01\n---\nkurra-test 0.0.1 deadbeef\nrake 13.0.0 abc\n"))
			return
		}
		http.NotFound(w, r)
	}))
	t.Cleanup(mirror.Close)

	reg := registry.NewManager()
	gemAdapter := rubygems.New()
	gemAdapter.Upstream = mirror.URL
	gemAdapter.Client = mirror.Client()
	reg.Register(gemAdapter)

	gw := cache.New(reg, memstore.New())
	return api.Deps{
		Registry: reg,
		Gateway:  gw,
		Tokens: &fakeTokenStore{principal: auth.Principal{
			TenantID: "t1", OrganizationID: "org1", Role: tenancy.RoleMember, RoleID: string(tenancy.RoleMember),
		}},
		PermissionResolver: api.NewPermissionResolver(rbactest.NewStore(), nil),
		RubyGemsHosted: &rubygemshosted.Handler{
			Store: &fakeStore{}, Gateway: gw, Usage: &fakeUsageStore{}, Entitlement: &fakeEntitlement{licensed: licensed},
		},
		Usage:                &fakeUsageStore{},
		RateLimitTokens:      ratelimit.NewTokenBucket(),
		RateLimitConcurrency: ratelimit.NewConcurrencyLimiter(),
	}
}

func do(router http.Handler, method, path string, body []byte, form url.Values) *httptest.ResponseRecorder {
	if form != nil {
		body = []byte(form.Encode())
	}
	req := httptest.NewRequest(method, path, bytes.NewReader(body))
	req.Header.Set("Authorization", "cg_test")
	if form != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	return rec
}

func fixture(t *testing.T) []byte {
	t.Helper()
	b, err := os.ReadFile(testGemFixture)
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}
	return b
}

// buildGem builds a minimal .gem (metadata.gz + data.tar.gz) whose
// data.tar.gz is payload, so two pushes of one name/version can carry
// different bytes.
func buildGem(t *testing.T, name, version, payload string) []byte {
	t.Helper()
	var meta bytes.Buffer
	zw := gzip.NewWriter(&meta)
	spec := "--- !ruby/object:Gem::Specification\nname: " + name +
		"\nversion: !ruby/object:Gem::Version\n  version: " + version + "\nplatform: ruby\n"
	if _, err := zw.Write([]byte(spec)); err != nil {
		t.Fatalf("gzip metadata: %v", err)
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("gzip metadata: %v", err)
	}

	var gem bytes.Buffer
	tw := tar.NewWriter(&gem)
	for _, f := range []struct {
		name string
		body []byte
	}{{"metadata.gz", meta.Bytes()}, {"data.tar.gz", []byte(payload)}} {
		if err := tw.WriteHeader(&tar.Header{Name: f.name, Mode: 0o644, Size: int64(len(f.body))}); err != nil {
			t.Fatalf("tar header: %v", err)
		}
		if _, err := tw.Write(f.body); err != nil {
			t.Fatalf("tar write: %v", err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatalf("tar close: %v", err)
	}
	return gem.Bytes()
}

func TestPush_ThenInfoVersionsAndGemFile(t *testing.T) {
	router := newRouter(t, true)
	gem := fixture(t)

	if rec := do(router, http.MethodPost, "/rubygems/api/v1/gems", gem, nil); rec.Code != http.StatusOK {
		t.Fatalf("push: status = %d, body = %s", rec.Code, rec.Body.String())
	}

	rec := do(router, http.MethodGet, "/rubygems/info/kurra-test", nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("info: status = %d", rec.Code)
	}
	info := rec.Body.String()
	if !strings.HasPrefix(info, "---\n1.0.0 rake:>= 12.0&< 14|checksum:") || !strings.Contains(info, ",ruby:>= 2.7") {
		t.Fatalf("unexpected info document: %q", info)
	}

	rec = do(router, http.MethodGet, "/rubygems/versions", nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("versions: status = %d", rec.Code)
	}
	versions := rec.Body.String()
	if strings.Contains(versions, "kurra-test 0.0.1") {
		t.Errorf("mirror line for a published gem name should be dropped: %q", versions)
	}
	if !strings.Contains(versions, "rake 13.0.0 abc\n") || !strings.Contains(versions, "kurra-test 1.0.0 ") {
		t.Errorf("versions should keep mirror gems and append published ones: %q", versions)
	}

	rec = do(router, http.MethodGet, "/rubygems/gems/kurra-test-1.0.0.gem", nil, nil)
	if rec.Code != http.StatusOK || !bytes.Equal(rec.Body.Bytes(), gem) {
		t.Fatalf("gem GET: status = %d, len = %d, want %d", rec.Code, rec.Body.Len(), len(gem))
	}
}

func TestYank_HidesVersionEverywhere(t *testing.T) {
	router := newRouter(t, true)
	if rec := do(router, http.MethodPost, "/rubygems/api/v1/gems", fixture(t), nil); rec.Code != http.StatusOK {
		t.Fatalf("push: status = %d", rec.Code)
	}

	form := url.Values{"gem_name": {"kurra-test"}, "version": {"1.0.0"}}
	if rec := do(router, http.MethodDelete, "/rubygems/api/v1/gems/yank", nil, form); rec.Code != http.StatusOK {
		t.Fatalf("yank: status = %d, body = %s", rec.Code, rec.Body.String())
	}

	if body := do(router, http.MethodGet, "/rubygems/info/kurra-test", nil, nil).Body.String(); body != "---\n" {
		t.Errorf("yanked version should be absent from info: %q", body)
	}
	if body := do(router, http.MethodGet, "/rubygems/versions", nil, nil).Body.String(); !strings.Contains(body, "kurra-test -1.0.0 ") {
		t.Errorf("yanked version should carry a - prefix in versions: %q", body)
	}
	if rec := do(router, http.MethodGet, "/rubygems/gems/kurra-test-1.0.0.gem", nil, nil); rec.Code != http.StatusNotFound {
		t.Errorf("yanked gem download: status = %d, want 404", rec.Code)
	}

	if rec := do(router, http.MethodPut, "/rubygems/api/v1/gems/unyank", nil, form); rec.Code != http.StatusOK {
		t.Fatalf("unyank: status = %d", rec.Code)
	}
	if rec := do(router, http.MethodGet, "/rubygems/gems/kurra-test-1.0.0.gem", nil, nil); rec.Code != http.StatusOK {
		t.Errorf("unyanked gem download: status = %d, want 200", rec.Code)
	}
}

func TestPush_Duplicate_Returns409(t *testing.T) {
	router := newRouter(t, true)
	gem := fixture(t)
	if rec := do(router, http.MethodPost, "/rubygems/api/v1/gems", gem, nil); rec.Code != http.StatusOK {
		t.Fatalf("first push: status = %d", rec.Code)
	}
	if rec := do(router, http.MethodPost, "/rubygems/api/v1/gems", gem, nil); rec.Code != http.StatusConflict {
		t.Fatalf("repush: status = %d, want 409", rec.Code)
	}
	if rec := do(router, http.MethodPost, "/rubygems/api/v1/gems", buildGem(t, "kurra-test", "1.0.0", "different bytes"), nil); rec.Code != http.StatusConflict {
		t.Fatalf("repush with different bytes: status = %d, want 409", rec.Code)
	}
	if rec := do(router, http.MethodGet, "/rubygems/gems/kurra-test-1.0.0.gem", nil, nil); rec.Code != http.StatusOK || !bytes.Equal(rec.Body.Bytes(), gem) {
		t.Fatalf("a rejected repush must not disturb the published gem: status = %d", rec.Code)
	}
}

func TestPush_UnlicensedForbidden(t *testing.T) {
	router := newRouter(t, false)
	if rec := do(router, http.MethodPost, "/rubygems/api/v1/gems", fixture(t), nil); rec.Code != http.StatusForbidden {
		t.Fatalf("unlicensed push: status = %d, want 403", rec.Code)
	}
}

// A tenant whose license lapses after pushing can no longer push, but keeps
// serving what it published and can still yank it.
func TestLapsedLicense_PushRefusedReadsAndYankStillWork(t *testing.T) {
	deps := newDeps(t, true)
	router := api.NewRouter(deps)
	gem := fixture(t)
	if rec := do(router, http.MethodPost, "/rubygems/api/v1/gems", gem, nil); rec.Code != http.StatusOK {
		t.Fatalf("push while licensed: status = %d, body = %s", rec.Code, rec.Body.String())
	}

	deps.RubyGemsHosted.(*rubygemshosted.Handler).Entitlement.(*fakeEntitlement).licensed = false

	rec := do(router, http.MethodPost, "/rubygems/api/v1/gems", buildGem(t, "kurra-test", "2.0.0", "next"), nil)
	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "not licensed") {
		t.Fatalf("push after lapse: status = %d, body = %q, want 403 naming the license", rec.Code, rec.Body.String())
	}
	if rec := do(router, http.MethodGet, "/rubygems/info/kurra-test", nil, nil); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "1.0.0 ") {
		t.Errorf("info after lapse: status = %d, body = %q", rec.Code, rec.Body.String())
	}
	if rec := do(router, http.MethodGet, "/rubygems/versions", nil, nil); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "kurra-test 1.0.0 ") {
		t.Errorf("versions after lapse: status = %d, body = %q", rec.Code, rec.Body.String())
	}
	if rec := do(router, http.MethodGet, "/rubygems/gems/kurra-test-1.0.0.gem", nil, nil); rec.Code != http.StatusOK || !bytes.Equal(rec.Body.Bytes(), gem) {
		t.Errorf("gem download after lapse: status = %d", rec.Code)
	}

	form := url.Values{"gem_name": {"kurra-test"}, "version": {"1.0.0"}}
	if rec := do(router, http.MethodDelete, "/rubygems/api/v1/gems/yank", nil, form); rec.Code != http.StatusOK {
		t.Fatalf("yank after lapse: status = %d, body = %s", rec.Code, rec.Body.String())
	}
	if rec := do(router, http.MethodGet, "/rubygems/gems/kurra-test-1.0.0.gem", nil, nil); rec.Code != http.StatusNotFound {
		t.Errorf("yanked gem after lapse: status = %d, want 404", rec.Code)
	}
}

func TestPush_RejectsGarbage(t *testing.T) {
	router := newRouter(t, true)
	if rec := do(router, http.MethodPost, "/rubygems/api/v1/gems", []byte("not a gem"), nil); rec.Code != http.StatusBadRequest {
		t.Fatalf("garbage push: status = %d, want 400", rec.Code)
	}
}

func TestUnpublishedGemFallsThroughToMirror(t *testing.T) {
	router := newRouter(t, true)
	// Nothing pushed: info for an unknown gem falls through to the mirror,
	// which 404s (the fake mirror only serves /versions).
	if rec := do(router, http.MethodGet, "/rubygems/info/rake", nil, nil); rec.Code != http.StatusNotFound {
		t.Fatalf("mirror fall-through: status = %d, want 404 from mirror", rec.Code)
	}
}
