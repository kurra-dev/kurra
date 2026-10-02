package cargohosted_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/cargohosted"
	"github.com/kurra-dev/kurra/internal/cargopackage"
	"github.com/kurra-dev/kurra/internal/entitlement"
	"github.com/kurra-dev/kurra/internal/ratelimit"
	"github.com/kurra-dev/kurra/internal/rbac/rbactest"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/registry/cargo"
	"github.com/kurra-dev/kurra/internal/storage/memstore"
	"github.com/kurra-dev/kurra/internal/tenancy"
	"github.com/kurra-dev/kurra/internal/usage"
)

// fakeCargoPackageStore is an in-memory cargopackage.Store, keyed by
// tenantID+name.
type fakeCargoPackageStore struct {
	mu       sync.Mutex
	packages map[string]*cargopackage.Package
	versions map[string]map[string]cargopackage.Version
}

func newFakeCargoPackageStore() *fakeCargoPackageStore {
	return &fakeCargoPackageStore{
		packages: make(map[string]*cargopackage.Package),
		versions: make(map[string]map[string]cargopackage.Version),
	}
}

func cargoPkgKey(tenantID, name string) string { return tenantID + "/" + name }

func (f *fakeCargoPackageStore) GetPackage(ctx context.Context, tenantID, name string) (cargopackage.Package, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	p, ok := f.packages[cargoPkgKey(tenantID, name)]
	if !ok {
		return cargopackage.Package{}, cargopackage.ErrNotFound
	}
	return *p, nil
}

func (f *fakeCargoPackageStore) PublishVersion(ctx context.Context, tenantID, name string, v cargopackage.Version, store func(ctx context.Context) error) (cargopackage.Package, cargopackage.Version, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	key := cargoPkgKey(tenantID, name)
	if _, exists := f.versions[key][v.Version]; exists {
		return cargopackage.Package{}, cargopackage.Version{}, cargopackage.ErrVersionExists
	}
	// Holding f.mu across store stands in for the claim's row lock.
	if err := store(ctx); err != nil {
		return cargopackage.Package{}, cargopackage.Version{}, err
	}
	p, ok := f.packages[key]
	if !ok {
		p = &cargopackage.Package{ID: key, TenantID: tenantID, Name: name, CreatedAt: time.Now()}
		f.packages[key] = p
		f.versions[key] = map[string]cargopackage.Version{}
	}
	v.CreatedAt = time.Now()
	f.versions[key][v.Version] = v
	p.UpdatedAt = time.Now()
	return *p, v, nil
}

func (f *fakeCargoPackageStore) GetVersion(ctx context.Context, tenantID, name, version string) (cargopackage.Version, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	key := cargoPkgKey(tenantID, name)
	if _, ok := f.packages[key]; !ok {
		return cargopackage.Version{}, cargopackage.ErrNotFound
	}
	v, ok := f.versions[key][version]
	if !ok {
		return cargopackage.Version{}, cargopackage.ErrNotFound
	}
	return v, nil
}

func (f *fakeCargoPackageStore) ListVersions(ctx context.Context, tenantID, name string) ([]cargopackage.Version, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	key := cargoPkgKey(tenantID, name)
	if _, ok := f.packages[key]; !ok {
		return nil, cargopackage.ErrNotFound
	}
	var out []cargopackage.Version
	for _, v := range f.versions[key] {
		out = append(out, v)
	}
	return out, nil
}

func (f *fakeCargoPackageStore) SetYanked(ctx context.Context, tenantID, name, version string, yanked bool) (cargopackage.Version, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	key := cargoPkgKey(tenantID, name)
	v, ok := f.versions[key][version]
	if !ok {
		return cargopackage.Version{}, cargopackage.ErrNotFound
	}
	v.Yanked = yanked
	f.versions[key][version] = v
	return v, nil
}

var _ cargopackage.Store = (*fakeCargoPackageStore)(nil)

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

func newCargoPublishTestDeps(t *testing.T, licensed bool) api.Deps {
	t.Helper()
	store := memstore.New()
	reg := registry.NewManager()
	reg.Register(cargo.New())
	packages := newFakeCargoPackageStore()
	gw := cache.New(reg, store)

	return api.Deps{
		Registry: reg,
		Gateway:  gw,
		Tokens: &fakeTokenStore{
			validToken: "cg_test",
			principal:  auth.Principal{TenantID: "t1", OrganizationID: "org1", Role: tenancy.RoleMember, RoleID: string(tenancy.RoleMember)},
		},
		PermissionResolver:   api.NewPermissionResolver(rbactest.NewStore(), nil),
		CargoHosted:          &cargohosted.Handler{Store: packages, Gateway: gw, Usage: &fakeUsageStore{}, Entitlement: &fakeEntitlement{licensed: licensed}},
		Usage:                &fakeUsageStore{},
		RateLimitTokens:      ratelimit.NewTokenBucket(),
		RateLimitConcurrency: ratelimit.NewConcurrencyLimiter(),
	}
}

// buildPublishBody frames a cargo publish request exactly as a real
// `cargo publish` does: <u32 LE metadata length><metadata JSON><u32 LE
// crate length><crate bytes> — see cargohosted.parsePublishBody's own
// doc for the format reference.
func buildPublishBody(t *testing.T, metadata map[string]any, crateBytes []byte) []byte {
	t.Helper()
	metaJSON, err := json.Marshal(metadata)
	if err != nil {
		t.Fatalf("marshal metadata: %v", err)
	}

	var buf bytes.Buffer
	if err := binary.Write(&buf, binary.LittleEndian, uint32(len(metaJSON))); err != nil {
		t.Fatalf("write metadata length: %v", err)
	}
	buf.Write(metaJSON)
	if err := binary.Write(&buf, binary.LittleEndian, uint32(len(crateBytes))); err != nil {
		t.Fatalf("write crate length: %v", err)
	}
	buf.Write(crateBytes)
	return buf.Bytes()
}

// doCargoRequest authenticates the way a real `cargo` client does — the
// raw token in the Authorization header, no "Bearer " prefix (see
// cargoAuthToken's doc in internal/api/cargo.go).
func doCargoRequest(router http.Handler, method, path, token string, body []byte) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, bytes.NewReader(body))
	req.Header.Set("Authorization", token)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	return rec
}

func TestCargoPublish_ThenGetIndexAndDownload(t *testing.T) {
	deps := newCargoPublishTestDeps(t, true)
	router := api.NewRouter(deps)

	crateBytes := []byte("crate-bytes")
	metadata := map[string]any{
		"name": "left-pad",
		"vers": "1.0.0",
		"deps": []any{
			map[string]any{"name": "right-pad", "version_req": "^1.0", "optional": false},
		},
	}
	rec := doCargoRequest(router, http.MethodPut, "/cargo/api/v1/crates/new", "cg_test", buildPublishBody(t, metadata, crateBytes))
	if rec.Code != http.StatusOK {
		t.Fatalf("publish status = %d, body = %s", rec.Code, rec.Body.String())
	}

	rec = doCargoRequest(router, http.MethodGet, "/cargo/le/ft/left-pad", "cg_test", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("index GET status = %d, body = %s", rec.Code, rec.Body.String())
	}
	lines := strings.Split(strings.TrimSpace(rec.Body.String()), "\n")
	if len(lines) != 1 {
		t.Fatalf("expected exactly one index line, got %d: %s", len(lines), rec.Body.String())
	}
	var line map[string]any
	if err := json.Unmarshal([]byte(lines[0]), &line); err != nil {
		t.Fatalf("invalid index line JSON: %v", err)
	}
	want := sha256.Sum256(crateBytes)
	if line["cksum"] != hex.EncodeToString(want[:]) {
		t.Fatalf("index line cksum = %v, want server-computed %s (not client-supplied)", line["cksum"], hex.EncodeToString(want[:]))
	}
	if line["yanked"] != false {
		t.Fatalf("index line yanked = %v, want false", line["yanked"])
	}
	deps0, ok := line["deps"].([]any)
	if !ok || len(deps0) != 1 {
		t.Fatalf("index line deps = %v, want exactly one dep", line["deps"])
	}
	dep0, ok := deps0[0].(map[string]any)
	if !ok || dep0["req"] != "^1.0" {
		t.Fatalf("dep's \"version_req\" wasn't remapped to \"req\": %v", dep0)
	}

	rec = doCargoRequest(router, http.MethodGet, "/cargo/api/v1/crates/left-pad/1.0.0/download", "cg_test", nil)
	if rec.Code != http.StatusOK || rec.Body.String() != "crate-bytes" {
		t.Fatalf("download: status = %d, body = %q", rec.Code, rec.Body.String())
	}
}

// Publish metadata's dep "name" is the real package and
// "explicit_name_in_toml" the rename; the index wants the opposite, "name"
// = the name in Cargo.toml and "package" = the real package (Cargo book,
// "Registry Index" > "Index Format" and "Registry Web API" > "Publish").
func TestCargoPublish_RenamedDependency_IndexLineSwapsNameAndPackage(t *testing.T) {
	deps := newCargoPublishTestDeps(t, true)
	router := api.NewRouter(deps)

	metadata := map[string]any{
		"name": "foo",
		"vers": "0.1.0",
		"deps": []any{
			map[string]any{
				"name": "bar", "version_req": "^1.0", "features": []any{}, "optional": false,
				"default_features": true, "target": nil, "kind": "normal",
				"registry": nil, "explicit_name_in_toml": "bar2",
			},
			map[string]any{
				"name": "baz", "version_req": "^2", "features": []any{}, "optional": false,
				"default_features": true, "target": nil, "kind": "normal",
				"registry": nil, "explicit_name_in_toml": nil,
			},
		},
	}
	rec := doCargoRequest(router, http.MethodPut, "/cargo/api/v1/crates/new", "cg_test", buildPublishBody(t, metadata, []byte("c")))
	if rec.Code != http.StatusOK {
		t.Fatalf("publish status = %d, body = %s", rec.Code, rec.Body.String())
	}
	rec = doCargoRequest(router, http.MethodGet, "/cargo/3/f/foo", "cg_test", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("index GET status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var line struct {
		Deps []map[string]any `json:"deps"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &line); err != nil || len(line.Deps) != 2 {
		t.Fatalf("bad index line %q: %v", rec.Body.String(), err)
	}
	renamed, plain := line.Deps[0], line.Deps[1]
	if renamed["name"] != "bar2" || renamed["package"] != "bar" {
		t.Fatalf("renamed dep: name=%v package=%v, want name=bar2 package=bar", renamed["name"], renamed["package"])
	}
	if _, ok := renamed["explicit_name_in_toml"]; ok {
		t.Fatalf("explicit_name_in_toml leaked into the index: %v", renamed)
	}
	if plain["name"] != "baz" {
		t.Fatalf("plain dep name = %v, want baz", plain["name"])
	}
	if p, ok := plain["package"]; ok && p != nil {
		t.Fatalf("plain dep carries package = %v", p)
	}
	if _, ok := plain["explicit_name_in_toml"]; ok {
		t.Fatalf("explicit_name_in_toml leaked into the index: %v", plain)
	}
}

// TestCargoPublish_RejectsPathTraversalInNameOrVersion is the regression
// test for the security-audit finding that meta.Name/meta.Version flowed
// straight into the storage key with only a non-empty check — a crate
// named/versioned with a ".." segment could escape the tenant's own
// storage-key prefix.
func TestCargoPublish_RejectsPathTraversalInNameOrVersion(t *testing.T) {
	deps := newCargoPublishTestDeps(t, true)
	router := api.NewRouter(deps)

	cases := []map[string]any{
		{"name": "../../../etc/evil", "vers": "1.0.0"},
		{"name": "evil", "vers": "../../../1.0.0"},
	}
	for _, metadata := range cases {
		rec := doCargoRequest(router, http.MethodPut, "/cargo/api/v1/crates/new", "cg_test", buildPublishBody(t, metadata, []byte("crate-bytes")))
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("metadata %v: status = %d, want 400 (body: %s)", metadata, rec.Code, rec.Body.String())
		}
	}
}

func TestCargoPublish_DuplicateVersion_Returns409(t *testing.T) {
	deps := newCargoPublishTestDeps(t, true)
	router := api.NewRouter(deps)

	body := buildPublishBody(t, map[string]any{"name": "left-pad", "vers": "1.0.0"}, []byte("v1"))
	if rec := doCargoRequest(router, http.MethodPut, "/cargo/api/v1/crates/new", "cg_test", body); rec.Code != http.StatusOK {
		t.Fatalf("first publish: status = %d", rec.Code)
	}
	republish := buildPublishBody(t, map[string]any{"name": "left-pad", "vers": "1.0.0"}, []byte("v2"))
	rec := doCargoRequest(router, http.MethodPut, "/cargo/api/v1/crates/new", "cg_test", republish)
	if rec.Code != http.StatusConflict {
		t.Fatalf("re-publish same version: status = %d, want 409, body = %s", rec.Code, rec.Body.String())
	}
	var errDoc struct {
		Errors []struct {
			Detail string `json:"detail"`
		} `json:"errors"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &errDoc); err != nil || len(errDoc.Errors) == 0 {
		t.Fatalf("expected cargo's own {errors:[{detail}]} envelope, got %s", rec.Body.String())
	}

	// The rejected republish must not touch the original crate.
	rec = doCargoRequest(router, http.MethodGet, "/cargo/api/v1/crates/left-pad/1.0.0/download", "cg_test", nil)
	if rec.Code != http.StatusOK || rec.Body.String() != "v1" {
		t.Fatalf("original crate after rejected republish: status = %d, body = %q, want 200 %q", rec.Code, rec.Body.String(), "v1")
	}
}

// failingPublishStore fails every PublishVersion with a non-duplicate error.
type failingPublishStore struct{ *fakeCargoPackageStore }

var errPublishFailed = errors.New("database unavailable")

func (f failingPublishStore) PublishVersion(ctx context.Context, tenantID, name string, v cargopackage.Version, store func(ctx context.Context) error) (cargopackage.Package, cargopackage.Version, error) {
	return cargopackage.Package{}, cargopackage.Version{}, errPublishFailed
}

// A publish that fails for any reason other than a duplicate must not
// overwrite or delete the crate already stored for that version.
func TestCargoPublish_FailedPublishKeepsOriginalCrate(t *testing.T) {
	deps := newCargoPublishTestDeps(t, true)
	router := api.NewRouter(deps)
	ext := deps.CargoHosted.(*cargohosted.Handler)

	body := buildPublishBody(t, map[string]any{"name": "left-pad", "vers": "1.0.0"}, []byte("v1"))
	if rec := doCargoRequest(router, http.MethodPut, "/cargo/api/v1/crates/new", "cg_test", body); rec.Code != http.StatusOK {
		t.Fatalf("first publish: status = %d", rec.Code)
	}

	packages := ext.Store.(*fakeCargoPackageStore)
	ext.Store = failingPublishStore{packages}
	republish := buildPublishBody(t, map[string]any{"name": "left-pad", "vers": "1.0.0"}, []byte("v2"))
	if rec := doCargoRequest(router, http.MethodPut, "/cargo/api/v1/crates/new", "cg_test", republish); rec.Code != http.StatusBadGateway {
		t.Fatalf("failing republish: status = %d, want 502, body = %s", rec.Code, rec.Body.String())
	}
	ext.Store = packages

	rec := doCargoRequest(router, http.MethodGet, "/cargo/api/v1/crates/left-pad/1.0.0/download", "cg_test", nil)
	if rec.Code != http.StatusOK || rec.Body.String() != "v1" {
		t.Fatalf("original crate after failed republish: status = %d, body = %q, want 200 %q", rec.Code, rec.Body.String(), "v1")
	}
}

func TestCargoPublish_UnlicensedOrgForbidden(t *testing.T) {
	deps := newCargoPublishTestDeps(t, false)
	router := api.NewRouter(deps)

	body := buildPublishBody(t, map[string]any{"name": "left-pad", "vers": "1.0.0"}, []byte("v1"))
	rec := doCargoRequest(router, http.MethodPut, "/cargo/api/v1/crates/new", "cg_test", body)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("unlicensed publish: status = %d, want 403", rec.Code)
	}
}

// A license that lapses after publishing refuses new publishes but keeps
// serving the index and crate, and still lets the tenant yank and unyank.
func TestCargoHosted_LapsedLicenseRefusesPublishKeepsReadsAndYank(t *testing.T) {
	deps := newCargoPublishTestDeps(t, true)
	router := api.NewRouter(deps)

	body := buildPublishBody(t, map[string]any{"name": "left-pad", "vers": "1.0.0"}, []byte("v1"))
	if rec := doCargoRequest(router, http.MethodPut, "/cargo/api/v1/crates/new", "cg_test", body); rec.Code != http.StatusOK {
		t.Fatalf("publish while licensed: status = %d, body = %s", rec.Code, rec.Body.String())
	}

	deps.CargoHosted.(*cargohosted.Handler).Entitlement.(*fakeEntitlement).licensed = false

	next := buildPublishBody(t, map[string]any{"name": "left-pad", "vers": "1.1.0"}, []byte("v2"))
	rec := doCargoRequest(router, http.MethodPut, "/cargo/api/v1/crates/new", "cg_test", next)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("publish after lapse: status = %d, want 403, body = %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "not licensed") {
		t.Fatalf("lapsed publish body should say so in cargo's error shape, got %s", rec.Body.String())
	}

	rec = doCargoRequest(router, http.MethodGet, "/cargo/le/ft/left-pad", "cg_test", nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"vers":"1.0.0"`) || strings.Contains(rec.Body.String(), "1.1.0") {
		t.Fatalf("index after lapse: status = %d, body = %s", rec.Code, rec.Body.String())
	}
	rec = doCargoRequest(router, http.MethodGet, "/cargo/api/v1/crates/left-pad/1.0.0/download", "cg_test", nil)
	if rec.Code != http.StatusOK || rec.Body.String() != "v1" {
		t.Fatalf("download after lapse: status = %d, body = %q", rec.Code, rec.Body.String())
	}

	rec = doCargoRequest(router, http.MethodDelete, "/cargo/api/v1/crates/left-pad/1.0.0/yank", "cg_test", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("yank after lapse: status = %d, body = %s", rec.Code, rec.Body.String())
	}
	rec = doCargoRequest(router, http.MethodPut, "/cargo/api/v1/crates/left-pad/1.0.0/unyank", "cg_test", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("unyank after lapse: status = %d, body = %s", rec.Code, rec.Body.String())
	}
}

func TestCargoYankUnyank_FlipsIndexLine(t *testing.T) {
	deps := newCargoPublishTestDeps(t, true)
	router := api.NewRouter(deps)

	body := buildPublishBody(t, map[string]any{"name": "left-pad", "vers": "1.0.0"}, []byte("v1"))
	if rec := doCargoRequest(router, http.MethodPut, "/cargo/api/v1/crates/new", "cg_test", body); rec.Code != http.StatusOK {
		t.Fatalf("publish: status = %d", rec.Code)
	}

	rec := doCargoRequest(router, http.MethodDelete, "/cargo/api/v1/crates/left-pad/1.0.0/yank", "cg_test", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("yank: status = %d, body = %s", rec.Code, rec.Body.String())
	}

	rec = doCargoRequest(router, http.MethodGet, "/cargo/le/ft/left-pad", "cg_test", nil)
	if !strings.Contains(rec.Body.String(), `"yanked":true`) {
		t.Fatalf("expected yanked:true after yank, got %s", rec.Body.String())
	}

	rec = doCargoRequest(router, http.MethodPut, "/cargo/api/v1/crates/left-pad/1.0.0/unyank", "cg_test", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("unyank: status = %d, body = %s", rec.Code, rec.Body.String())
	}
	rec = doCargoRequest(router, http.MethodGet, "/cargo/le/ft/left-pad", "cg_test", nil)
	if !strings.Contains(rec.Body.String(), `"yanked":false`) {
		t.Fatalf("expected yanked:false after unyank, got %s", rec.Body.String())
	}
}

func TestCargoOwners_GetAndMutateStub(t *testing.T) {
	deps := newCargoPublishTestDeps(t, true)
	router := api.NewRouter(deps)

	rec := doCargoRequest(router, http.MethodGet, "/cargo/api/v1/crates/left-pad/owners", "cg_test", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("owners GET: status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var doc struct {
		Users []map[string]any `json:"users"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &doc); err != nil || len(doc.Users) != 1 {
		t.Fatalf("expected exactly one synthetic owner, got %s", rec.Body.String())
	}

	// Owners mutation is a documented no-op stub — always succeeds,
	// ungated by entitlement (unlike publish).
	rec = doCargoRequest(router, http.MethodPut, "/cargo/api/v1/crates/left-pad/owners", "cg_test", []byte(`{"users":["someone"]}`))
	if rec.Code != http.StatusOK {
		t.Fatalf("owners PUT: status = %d, body = %s", rec.Code, rec.Body.String())
	}
	rec = doCargoRequest(router, http.MethodDelete, "/cargo/api/v1/crates/left-pad/owners", "cg_test", []byte(`{"users":["someone"]}`))
	if rec.Code != http.StatusOK {
		t.Fatalf("owners DELETE: status = %d, body = %s", rec.Code, rec.Body.String())
	}
}

func (f *fakeTokenStore) LastUsedForUsers(ctx context.Context, tenantID string, userIDs []string) (map[string]time.Time, error) {
	return nil, nil
}
