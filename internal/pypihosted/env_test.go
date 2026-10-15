package pypihosted_test

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/md5" //nolint:gosec // the legacy upload API's md5_digest
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/uptrace/bun"
	"golang.org/x/crypto/blake2b"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/entitlement"
	"github.com/kurra-dev/kurra/internal/pypihosted"
	"github.com/kurra-dev/kurra/internal/pypipackage"
	"github.com/kurra-dev/kurra/internal/ratelimit"
	"github.com/kurra-dev/kurra/internal/rbac"
	"github.com/kurra-dev/kurra/internal/rbac/rbactest"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/registry/pypi"
	"github.com/kurra-dev/kurra/internal/reservations/reservationstest"
	"github.com/kurra-dev/kurra/internal/storage/memstore"
	"github.com/kurra-dev/kurra/internal/storage/storagetest"
	"github.com/kurra-dev/kurra/internal/tenancy"
	"github.com/kurra-dev/kurra/internal/tombstones"
	"github.com/kurra-dev/kurra/internal/usage"
)

// fakeStore is an in-memory pypipackage.Store with the semantics of the real
// one: the three-step upload with a pending claim, canonical releases, one
// sdist per release, soft removal with a tombstone.
type fakeStore struct {
	mu       sync.Mutex
	packages map[string]*pypipackage.Package
	releases map[string]map[string]*pypipackage.Release // package key -> canonical version
	files    map[string]map[string]*pypipackage.File    // package key -> filename
	tombs    map[string]bool
	// afterClaim, when set, runs between the claim and the content write,
	// with the store unlocked.
	afterClaim func()
}

func newFakeStore() *fakeStore {
	return &fakeStore{
		packages: map[string]*pypipackage.Package{},
		releases: map[string]map[string]*pypipackage.Release{},
		files:    map[string]map[string]*pypipackage.File{},
		tombs:    map[string]bool{},
	}
}

// pkgKey scopes a project to its registry; the tenant is part of the key so
// a registry id of another tenant finds nothing, like the real store.
func pkgKey(tenantID, registryID, name string) string {
	return tenantID + "/" + registryID + "/" + name
}

func (f *fakeStore) GetPackage(_ context.Context, tenantID, registryID, name string) (pypipackage.Package, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	p, ok := f.packages[pkgKey(tenantID, registryID, name)]
	if !ok {
		return pypipackage.Package{}, pypipackage.ErrNotFound
	}
	return *p, nil
}

func (f *fakeStore) ListFiles(_ context.Context, tenantID, registryID, name string) ([]pypipackage.File, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	key := pkgKey(tenantID, registryID, name)
	if _, ok := f.packages[key]; !ok {
		return nil, pypipackage.ErrNotFound
	}
	var out []pypipackage.File
	for _, file := range f.files[key] {
		if file.State == pypipackage.StateReady {
			out = append(out, f.withYank(key, *file))
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].CreatedAt.Equal(out[j].CreatedAt) {
			return out[i].CreatedAt.Before(out[j].CreatedAt)
		}
		return out[i].Filename < out[j].Filename
	})
	return out, nil
}

func (f *fakeStore) GetFile(_ context.Context, tenantID, registryID, name, filename string) (pypipackage.File, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	file, ok := f.files[pkgKey(tenantID, registryID, name)][filename]
	if !ok || file.State != pypipackage.StateReady {
		return pypipackage.File{}, pypipackage.ErrNotFound
	}
	return f.withYank(pkgKey(tenantID, registryID, name), *file), nil
}

// withYank sets the file's yank flag from its release, as the real store's
// reads do.
func (f *fakeStore) withYank(key string, file pypipackage.File) pypipackage.File {
	if rel, ok := f.releases[key][file.CanonicalVersion]; ok {
		file.Yanked, file.YankedReason = rel.Yanked, rel.YankedReason
	}
	return file
}

func (f *fakeStore) ListPackages(_ context.Context, tenantID, registryID string) ([]pypipackage.Package, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []pypipackage.Package
	for key, p := range f.packages {
		if strings.HasPrefix(key, tenantID+"/"+registryID+"/") {
			out = append(out, *p)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].NormalizedName < out[j].NormalizedName })
	return out, nil
}

func (f *fakeStore) SetYanked(_ context.Context, tenantID, registryID, name, version string, yanked bool, reason, _ string) (pypipackage.Release, bool, error) {
	canonical, err := tombstones.CanonicalVersion(registries.PyPI, version)
	if err != nil {
		return pypipackage.Release{}, false, pypipackage.ErrNotFound
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	key := pkgKey(tenantID, registryID, name)
	rel, ok := f.releases[key][canonical]
	if !ok || rel.State != pypipackage.ReleaseActive {
		return pypipackage.Release{}, false, pypipackage.ErrNotFound
	}
	if !yanked {
		reason = ""
	}
	if rel.Yanked == yanked && rel.YankedReason == reason {
		return *rel, false, nil
	}
	rel.Yanked, rel.YankedReason = yanked, reason
	f.packages[key].Revision++
	return *rel, true, nil
}

// seedPending leaves a pending claim of filename, as an upload that is in
// flight (or crashed) would.
func (f *fakeStore) seedPending(tenantID, registryID, name, filename string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	key := pkgKey(tenantID, registryID, name)
	if f.files[key] == nil {
		f.files[key] = map[string]*pypipackage.File{}
	}
	f.files[key][filename] = &pypipackage.File{Filename: filename, State: pypipackage.StatePending}
}

func (f *fakeStore) PutFile(ctx context.Context, tenantID, registryID, name, displayName string, file pypipackage.File, store func(ctx context.Context) error) (pypipackage.Package, pypipackage.File, error) {
	f.mu.Lock()
	key := pkgKey(tenantID, registryID, name)
	if p, ok := f.files[key][file.Filename]; ok {
		snapshot := *p
		prev := &snapshot
		f.mu.Unlock()
		switch {
		case prev.State == pypipackage.StatePending:
			return pypipackage.Package{}, pypipackage.File{}, pypipackage.ErrFilePending
		case prev.State != pypipackage.StateReady:
			return pypipackage.Package{}, pypipackage.File{}, pypipackage.ErrFileRemoved
		case prev.SHA256 == file.SHA256:
			return pypipackage.Package{}, *prev, pypipackage.ErrFileIdentical
		}
		return pypipackage.Package{}, *prev, pypipackage.ErrFileExists
	}
	if rel, ok := f.releases[key][file.CanonicalVersion]; ok && rel.State != pypipackage.ReleaseActive || f.tombs[key+"|"+file.CanonicalVersion] {
		f.mu.Unlock()
		return pypipackage.Package{}, pypipackage.File{}, pypipackage.ErrReleaseRemoved
	}
	if rel, ok := f.releases[key][file.CanonicalVersion]; ok && file.FileType == pypipackage.FileTypeSdist {
		for _, other := range f.files[key] {
			if other.ReleaseID == rel.ID && other.FileType == pypipackage.FileTypeSdist &&
				(other.State == pypipackage.StatePending || other.State == pypipackage.StateReady) {
				f.mu.Unlock()
				return pypipackage.Package{}, pypipackage.File{}, pypipackage.ErrSdistExists
			}
		}
	}
	pkg, ok := f.packages[key]
	if !ok {
		pkg = &pypipackage.Package{ID: key, TenantID: tenantID, RegistryID: registryID, NormalizedName: name, DisplayName: displayName, Revision: 1, CreatedAt: time.Now()}
		f.packages[key] = pkg
		f.releases[key] = map[string]*pypipackage.Release{}
		f.files[key] = map[string]*pypipackage.File{}
	}
	rel, ok := f.releases[key][file.CanonicalVersion]
	if !ok {
		rel = &pypipackage.Release{ID: key + "|" + file.CanonicalVersion, Version: file.Version, CanonicalVersion: file.CanonicalVersion, State: pypipackage.ReleaseActive}
		f.releases[key][file.CanonicalVersion] = rel
	}
	claim := file
	claim.ReleaseID, claim.State, claim.CreatedAt = rel.ID, pypipackage.StatePending, time.Now()
	claim.PendingSince = &claim.CreatedAt
	f.files[key][file.Filename] = &claim
	hook := f.afterClaim
	f.mu.Unlock()

	if hook != nil {
		hook()
	}
	if err := store(ctx); err != nil {
		f.mu.Lock()
		f.abandon(key, file)
		f.mu.Unlock()
		return pypipackage.Package{}, pypipackage.File{}, err
	}

	f.mu.Lock()
	defer f.mu.Unlock()
	cur, ok := f.files[key][file.Filename]
	if !ok || cur.State != pypipackage.StatePending {
		return pypipackage.Package{}, pypipackage.File{}, pypipackage.ErrClaimLost
	}
	cur.PendingSince = nil
	if rel.State != pypipackage.ReleaseActive {
		cur.State = pypipackage.StateRemoved
		return pypipackage.Package{}, pypipackage.File{}, pypipackage.ErrReleaseRemoved
	}
	cur.State = pypipackage.StateReady
	pkg.UpdatedAt = time.Now()
	pkg.Revision++
	return *pkg, *cur, nil
}

// abandon drops a claim whose write failed, and the release and project when
// nothing else is left in them.
func (f *fakeStore) abandon(key string, file pypipackage.File) {
	delete(f.files[key], file.Filename)
	for _, other := range f.files[key] {
		if other.ReleaseID == f.releases[key][file.CanonicalVersion].ID {
			return
		}
	}
	delete(f.releases[key], file.CanonicalVersion)
	if len(f.releases[key]) == 0 {
		delete(f.packages, key)
		delete(f.releases, key)
		delete(f.files, key)
	}
}

func (f *fakeStore) RemoveRelease(_ context.Context, tenantID, registryID, name, version, _, _ string) (int, error) {
	canonical, err := tombstones.CanonicalVersion(registries.PyPI, version)
	if err != nil {
		return 0, pypipackage.ErrNotFound
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	key := pkgKey(tenantID, registryID, name)
	rel, ok := f.releases[key][canonical]
	if !ok || rel.State != pypipackage.ReleaseActive {
		return 0, pypipackage.ErrNotFound
	}
	n := f.removeRelease(key, rel)
	f.packages[key].Revision++
	return n, nil
}

func (f *fakeStore) DeleteRegistryRows(_ context.Context, tenantID, registryID string) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for key := range f.packages {
		if strings.HasPrefix(key, tenantID+"/"+registryID+"/") {
			delete(f.packages, key)
			delete(f.releases, key)
			delete(f.files, key)
			n++
		}
	}
	return n, nil
}

var _ pypipackage.Store = (*fakeStore)(nil)

type fakeTokenStore struct {
	validToken string
	principal  auth.Principal
	others     map[string]auth.Principal
}

func (f *fakeTokenStore) CreateToken(context.Context, string, string, tenancy.Role, string) (auth.Token, error) {
	return auth.Token{}, nil
}
func (f *fakeTokenStore) VerifyToken(_ context.Context, plaintext string) (auth.Principal, error) {
	if p, ok := f.others[plaintext]; ok {
		return p, nil
	}
	if plaintext != f.validToken {
		return auth.Principal{}, auth.ErrInvalidToken
	}
	return f.principal, nil
}
func (f *fakeTokenStore) RevokeToken(context.Context, string, string) error { return nil }
func (f *fakeTokenStore) ListTokens(context.Context, string, auth.TokenListFilter) (auth.TokenPage, error) {
	return auth.TokenPage{}, nil
}
func (f *fakeTokenStore) LastUsedForUsers(context.Context, string, []string) (map[string]time.Time, error) {
	return nil, nil
}

type fakeUsageStore struct{}

func (f *fakeUsageStore) RecordRequest(context.Context, string, string, int64, bool) error {
	return nil
}
func (f *fakeUsageStore) TenantUsage(context.Context, string) ([]usage.Counters, error) {
	return nil, nil
}

// fakeEntitlement grants only FeatureHostedRegistry, and only while
// licensed is set.
type fakeEntitlement struct{ licensed bool }

func (f *fakeEntitlement) LimitsFor(context.Context, string) (entitlement.Limits, error) {
	return entitlement.Limits{}, nil
}
func (f *fakeEntitlement) HasFeature(_ context.Context, _ string, feature entitlement.Feature) (bool, error) {
	return f.licensed && feature == entitlement.FeatureHostedRegistry, nil
}

// fakeRegistries is the registries.Store the resolver and the admin routes
// read.
type fakeRegistries struct {
	registries.Store
	mu   sync.Mutex
	rows []registries.Registry
}

func (f *fakeRegistries) add(r registries.Registry) registries.Registry {
	f.mu.Lock()
	defer f.mu.Unlock()
	if r.ID == "" {
		r.ID = fmt.Sprintf("reg-%d", len(f.rows)+1)
	}
	r.Addressing = registries.AddressingPath
	r.State = registries.StateActive
	r.RetentionDays = 30
	if r.Kind == registries.KindHosted && r.StrictMode == nil {
		// Strict mode is off unless a test turns it on, so the upload
		// tests need no reservations.
		off := false
		r.StrictMode = &off
	}
	f.rows = append(f.rows, r)
	return r
}

func (f *fakeRegistries) Get(_ context.Context, tenantID, id string) (registries.Registry, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, r := range f.rows {
		if r.TenantID == tenantID && r.ID == id && r.State == registries.StateActive {
			return r, nil
		}
	}
	return registries.Registry{}, registries.ErrNotFound
}

func (f *fakeRegistries) GetAny(_ context.Context, tenantID, id string) (registries.Registry, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, r := range f.rows {
		if r.TenantID == tenantID && r.ID == id {
			return r, nil
		}
	}
	return registries.Registry{}, registries.ErrNotFound
}

func (f *fakeRegistries) FindBySlug(_ context.Context, tenantID, ecosystem, slug string) (registries.Registry, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, r := range f.rows {
		if r.TenantID == tenantID && r.Ecosystem == ecosystem && r.Slug == slug {
			return r, nil
		}
	}
	return registries.Registry{}, registries.ErrNotFound
}

// List makes the fake serve the mirror listing the probe reads.
func (f *fakeRegistries) List(_ context.Context, tenantID string, filter registries.ListFilter) (registries.Page, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var page registries.Page
	for _, r := range f.rows {
		if r.TenantID != tenantID || r.State != registries.StateActive {
			continue
		}
		if (filter.Ecosystem != "" && r.Ecosystem != filter.Ecosystem) || (filter.Kind != "" && r.Kind != filter.Kind) {
			continue
		}
		page.Records = append(page.Records, r)
	}
	return page, nil
}

func (f *fakeRegistries) remove(id string) registries.Registry {
	f.mu.Lock()
	defer f.mu.Unlock()
	for i := range f.rows {
		if f.rows[i].ID == id {
			f.rows[i].State = registries.StateRemoved
			return f.rows[i]
		}
	}
	panic("unknown registry " + id)
}

// The registries and tokens of newEnv.
const (
	hostedID    = "reg-hosted"
	hostedSlug  = "main"
	mirrorID    = "reg-mirror"
	mirrorSlug  = "pypi"
	tokenOther  = "kurra_other" // a publisher in tenant t2
	tokenReader = "kurra_read"  // a reader in tenant t1
	tokenAdmin  = "kurra_admin" // an administrator of tenant t1
	// tokenOtherAdmin is an administrator of tenant t2.
	tokenOtherAdmin = "kurra_other_admin"
	// tokenDeleter holds pypi:pull and pypi:delete in tenant t1, not
	// pypi:publish or registries:admin.
	tokenDeleter = "kurra_deleter"
	publicBase   = "https://kurra.example.com"
)

// env is the router wiring of the hosted PyPI tests: tenant t1 with a hosted
// registry (hostedSlug) and a mirror registry (mirrorSlug) whose upstream
// counts the requests it gets.
type env struct {
	deps     api.Deps
	handler  *pypihosted.Handler
	packages *fakeStore
	regs     *fakeRegistries
	resolver *registries.Resolver
	blobs    *memstore.Store
	ent      *fakeEntitlement
	// upstreamHits counts the requests that reached the fake pypi.org.
	upstreamHits atomic.Int64
	// upstream is the fake pypi.org the mirror points at; it serves only
	// left-pad until a test adds names.
	upstream *fakeUpstream
	// namespace is set by enableNamespace.
	namespace *namespaceWiring
	// database is set by newPostgresEnv only.
	database *bun.DB
	// tenant and hosted are the tenant and hosted registry the admin routes
	// of the tests address; ageRemovals moves the removal of a project's
	// content back in time to pass a retention period.
	tenant, hosted string
	ageRemovals    func(name string, d time.Duration)
}

func newEnv(t *testing.T) *env {
	t.Helper()
	e := &env{blobs: memstore.New(), packages: newFakeStore(), regs: &fakeRegistries{}, ent: &fakeEntitlement{licensed: true}, tenant: "t1", hosted: hostedID}
	e.ageRemovals = func(name string, d time.Duration) { e.packages.backdate("t1", hostedID, name, d) }

	e.upstream = newFakeUpstream(t, &e.upstreamHits)
	e.upstream.setPublic("left-pad")
	upstream := e.upstream.Server

	reg := registry.NewManager()
	reg.Register(&pypi.Adapter{Upstream: upstream.URL, Client: upstream.Client()})
	gw := cache.New(reg, storagetest.Shared{Store: e.blobs})

	e.regs.add(registries.Registry{ID: hostedID, TenantID: "t1", Ecosystem: registries.PyPI, Kind: registries.KindHosted, Slug: hostedSlug, DisplayName: "main"})
	e.regs.add(registries.Registry{ID: mirrorID, TenantID: "t1", Ecosystem: registries.PyPI, Kind: registries.KindMirror, Slug: mirrorSlug, DisplayName: "pypi", UpstreamURL: upstream.URL})
	e.resolver = registries.NewResolver(e.regs)

	e.handler = &pypihosted.Handler{Store: e.packages, Gateway: gw, Usage: &fakeUsageStore{}, Entitlement: e.ent, BaseURL: publicBase}
	// Uploads need a reservation store; the guardrail and the rest of the
	// namespace and trust wiring come with enableNamespace.
	e.handler.Reservations = &reservationstest.Reservations{Regs: e.regs}
	roles := rbactest.NewStore()
	deleter, err := roles.CreateRole(context.Background(), "t1", "deleter", "", rbactest.Keys(rbac.PermissionPyPIPull, rbac.PermissionPyPIDelete))
	if err != nil {
		t.Fatalf("CreateRole: %v", err)
	}
	e.deps = api.Deps{
		Registry: reg,
		Gateway:  gw,
		Tokens: &fakeTokenStore{
			validToken: "kurra_test",
			principal:  auth.Principal{TenantID: "t1", OrganizationID: "org1", UserID: "user-t1", Role: tenancy.RolePublisher, RoleID: string(tenancy.RolePublisher)},
			others: map[string]auth.Principal{
				tokenOther:      {TenantID: "t2", OrganizationID: "org2", UserID: "user-t2", Role: tenancy.RolePublisher, RoleID: string(tenancy.RolePublisher)},
				tokenOtherAdmin: {TenantID: "t2", OrganizationID: "org2", UserID: "user-t2-admin", Role: tenancy.RoleAdmin, RoleID: string(tenancy.RoleAdmin)},
				tokenReader:     {TenantID: "t1", OrganizationID: "org1", UserID: "user-reader", Role: tenancy.RoleReader, RoleID: string(tenancy.RoleReader)},
				tokenAdmin:      {TenantID: "t1", OrganizationID: "org1", UserID: "user-admin", Role: tenancy.RoleAdmin, RoleID: string(tenancy.RoleAdmin)},
				tokenDeleter:    {TenantID: "t1", OrganizationID: "org1", UserID: "user-deleter", Role: tenancy.RolePublisher, RoleID: deleter.ID},
			},
		},
		PermissionResolver:   api.NewPermissionResolver(roles, nil),
		RegistryResolver:     e.resolver,
		Registries:           e.regs,
		BaseURL:              publicBase,
		PyPIHosted:           e.handler,
		Usage:                &fakeUsageStore{},
		RateLimitTokens:      ratelimit.NewTokenBucket(),
		RateLimitConcurrency: ratelimit.NewConcurrencyLimiter(),
		ExtendRoutes: func(_ *gin.Engine, admin *gin.RouterGroup, d api.Deps) {
			e.handler.RegisterRoutes(admin, d.Registries)
		},
	}
	return e
}

func (e *env) router() http.Handler { return api.NewRouter(e.deps) }

// addHosted creates another hosted PyPI registry.
func (e *env) addHosted(tenantID, slug string) registries.Registry {
	return e.regs.add(registries.Registry{TenantID: tenantID, Ecosystem: registries.PyPI, Kind: registries.KindHosted, Slug: slug, DisplayName: slug})
}

// uploadSpec describes one twine upload; zero fields take defaults (a
// project's sdist, sent to the main registry with the publisher token).
type uploadSpec struct {
	token, slug   string
	name, version string
	filename      string
	filetype      string // "sdist" (default) or "bdist_wheel"
	pyversion     string
	content       []byte
	// edit changes the form fields before the body is built; deleting a key
	// leaves the field out.
	edit func(fields map[string]string)
	// extra are repeated fields (classifiers).
	extra map[string][]string
}

func (s uploadSpec) filled() uploadSpec {
	if s.token == "" {
		s.token = "kurra_test"
	}
	if s.slug == "" {
		s.slug = hostedSlug
	}
	if s.name == "" {
		s.name = "my-package"
	}
	if s.version == "" {
		s.version = "1.0.0"
	}
	if s.filetype == "" {
		s.filetype = "sdist"
	}
	if s.filename == "" {
		if s.filetype == "sdist" {
			s.filename = s.name + "-" + s.version + ".tar.gz"
		} else {
			s.filename = strings.ReplaceAll(s.name, "-", "_") + "-" + s.version + "-py3-none-any.whl"
		}
	}
	if s.pyversion == "" {
		s.pyversion = "source"
		if s.filetype != "sdist" {
			s.pyversion = "py3"
		}
	}
	if s.content == nil {
		s.content = []byte("content of " + s.filename)
	}
	return s
}

// digests are the hex digests twine sends.
func digests(content []byte) (sha, md, b2 string) {
	s := sha256.Sum256(content)
	m := md5.Sum(content) //nolint:gosec // see the import
	b := blake2b.Sum256(content)
	return hex.EncodeToString(s[:]), hex.EncodeToString(m[:]), hex.EncodeToString(b[:])
}

// body builds the multipart body of the spec, with every field twine sends.
func (s uploadSpec) body(t *testing.T) (*bytes.Buffer, string) {
	t.Helper()
	s = s.filled()
	sha, md, b2 := digests(s.content)
	fields := map[string]string{
		":action":           "file_upload",
		"protocol_version":  "1",
		"metadata_version":  "2.1",
		"name":              s.name,
		"version":           s.version,
		"filetype":          s.filetype,
		"pyversion":         s.pyversion,
		"sha256_digest":     sha,
		"md5_digest":        md,
		"blake2_256_digest": b2,
		"summary":           "a test package",
	}
	if s.edit != nil {
		s.edit(fields)
	}
	body := &bytes.Buffer{}
	mw := multipart.NewWriter(body)
	keys := make([]string, 0, len(fields))
	for k := range fields {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		if err := mw.WriteField(k, fields[k]); err != nil {
			t.Fatalf("write field %s: %v", k, err)
		}
	}
	for k, vs := range s.extra {
		for _, v := range vs {
			if err := mw.WriteField(k, v); err != nil {
				t.Fatalf("write field %s: %v", k, err)
			}
		}
	}
	part, err := mw.CreateFormFile("content", s.filename)
	if err != nil {
		t.Fatalf("create content field: %v", err)
	}
	if _, err := part.Write(s.content); err != nil {
		t.Fatalf("write content: %v", err)
	}
	if err := mw.Close(); err != nil {
		t.Fatalf("close multipart writer: %v", err)
	}
	return body, mw.FormDataContentType()
}

// upload posts the spec to /pypi/<slug>/legacy/ the way twine does (HTTP
// Basic, the token as the password).
func upload(t *testing.T, router http.Handler, s uploadSpec) *httptest.ResponseRecorder {
	t.Helper()
	s = s.filled()
	body, contentType := s.body(t)
	req := httptest.NewRequest(http.MethodPost, "/pypi/"+s.slug+"/legacy/", body)
	req.Header.Set("Content-Type", contentType)
	req.SetBasicAuth("__token__", s.token)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	return rec
}

// mustUpload uploads and requires 200.
func mustUpload(t *testing.T, router http.Handler, s uploadSpec) {
	t.Helper()
	if rec := upload(t, router, s); rec.Code != http.StatusOK {
		t.Fatalf("upload %s: status = %d, body = %s", s.filled().filename, rec.Code, rec.Body.String())
	}
}

// get authenticates the way pip's user:token@host convention does — HTTP
// Basic, token as the password.
func get(router http.Handler, path, token string) *httptest.ResponseRecorder {
	return doRequest(router, http.MethodGet, path, token, "")
}

func doRequest(router http.Handler, method, path, token, accept string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, nil)
	req.SetBasicAuth("__token__", token)
	if accept != "" {
		req.Header.Set("Accept", accept)
	}
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	return rec
}

// newRequestWithHost is an authenticated GET that carries the given Host.
func newRequestWithHost(path, host string) *http.Request {
	req := httptest.NewRequest(http.MethodGet, path, nil)
	req.Host = host
	req.SetBasicAuth("__token__", "kurra_test")
	return req
}

func serve(router http.Handler, req *http.Request) *httptest.ResponseRecorder {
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

// buildWheel builds a wheel zip holding the METADATA of the project at its
// exact dist-info path, with the Requires-Python header requiresPython.
func buildWheel(t *testing.T, distribution, version, requiresPython string) []byte {
	t.Helper()
	return buildWheelWith(t, distribution+"-"+version+".dist-info/METADATA",
		"Metadata-Version: 2.1\nName: "+distribution+"\nVersion: "+version+"\nRequires-Python: "+requiresPython+"\n\nLong description\n")
}

// buildWheelWith builds a wheel zip with one entry, path, holding body.
func buildWheelWith(t *testing.T, path, body string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, content := range map[string]string{
		path:                               body,
		"demo/__init__.py":                 "",
		"demo-1.0.dist-info/WHEEL":         "Wheel-Version: 1.0\n",
		"demo-1.0.dist-info/RECORD":        "",
		"demo-1.0.dist-info/top_level.txt": "demo\n",
	} {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(content)); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}
