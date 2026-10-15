package gomodhosted_test

import (
	"bytes"
	"context"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/uptrace/bun"
	"golang.org/x/mod/module"
	"golang.org/x/mod/zip"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/db"
	"github.com/kurra-dev/kurra/internal/entitlement"
	"github.com/kurra-dev/kurra/internal/gomodhosted"
	"github.com/kurra-dev/kurra/internal/gomodpackage"
	gomodpackagepg "github.com/kurra-dev/kurra/internal/gomodpackage/postgres"
	orgpg "github.com/kurra-dev/kurra/internal/org/postgres"
	"github.com/kurra-dev/kurra/internal/ratelimit"
	"github.com/kurra-dev/kurra/internal/rbac"
	rbacpg "github.com/kurra-dev/kurra/internal/rbac/postgres"
	"github.com/kurra-dev/kurra/internal/rbac/rbactest"
	"github.com/kurra-dev/kurra/internal/registries"
	registriespg "github.com/kurra-dev/kurra/internal/registries/postgres"
	"github.com/kurra-dev/kurra/internal/registry"
	reservationspg "github.com/kurra-dev/kurra/internal/reservations/postgres"
	"github.com/kurra-dev/kurra/internal/reservations/reservationstest"
	"github.com/kurra-dev/kurra/internal/storage/memstore"
	"github.com/kurra-dev/kurra/internal/storage/storagetest"
	"github.com/kurra-dev/kurra/internal/tenancy"
	tenancypg "github.com/kurra-dev/kurra/internal/tenancy/postgres"
	"github.com/kurra-dev/kurra/internal/tombstones"
	tombstonespg "github.com/kurra-dev/kurra/internal/tombstones/postgres"
	"github.com/kurra-dev/kurra/internal/usage"
)

// fakeStore is an in-memory gomodpackage.Store with the semantics of the real
// one: the three-step upload with a pending claim, canonical version keys and
// tombstones.
type fakeStore struct {
	mu       sync.Mutex
	packages map[string]*gomodpackage.Package            // scope+module key
	versions map[string]map[string]*gomodpackage.Version // scope+module key -> version key
	tombs    map[string]bool
}

func newFakeStore() *fakeStore {
	return &fakeStore{
		packages: map[string]*gomodpackage.Package{},
		versions: map[string]map[string]*gomodpackage.Version{},
		tombs:    map[string]bool{},
	}
}

// key scopes a module to its registry; the tenant is part of the key so a
// registry id of another tenant finds nothing, like the real store.
func key(tenantID, registryID, escapedModule string) string {
	return tenantID + "/" + registryID + "/" + escapedModule
}

func (f *fakeStore) ListVersions(_ context.Context, tenantID, registryID, escapedModule string) (gomodpackage.Package, []gomodpackage.Version, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	k := key(tenantID, registryID, escapedModule)
	pkg, ok := f.packages[k]
	if !ok {
		return gomodpackage.Package{}, nil, gomodpackage.ErrNotFound
	}
	var out []gomodpackage.Version
	for _, v := range f.versions[k] {
		if v.State == gomodpackage.StateReady {
			out = append(out, *v)
		}
	}
	if len(out) == 0 {
		return gomodpackage.Package{}, nil, gomodpackage.ErrNotFound
	}
	return *pkg, out, nil
}

func (f *fakeStore) GetVersion(_ context.Context, tenantID, registryID, escapedModule, version string) (gomodpackage.Version, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, v := range f.versions[key(tenantID, registryID, escapedModule)] {
		if v.Version == version && v.State == gomodpackage.StateReady {
			return *v, nil
		}
	}
	return gomodpackage.Version{}, gomodpackage.ErrNotFound
}

func (f *fakeStore) PublishVersion(ctx context.Context, tenantID, registryID, escapedModule string, v gomodpackage.Version, store func(ctx context.Context) error) (gomodpackage.Package, gomodpackage.Version, error) {
	f.mu.Lock()
	k := key(tenantID, registryID, escapedModule)
	if f.tombs[tombKey(tenantID, registryID, escapedModule, v.VersionKey)] {
		f.mu.Unlock()
		return gomodpackage.Package{}, gomodpackage.Version{}, gomodpackage.ErrVersionRemoved
	}
	if prev, ok := f.versions[k][v.VersionKey]; ok {
		state := prev.State
		f.mu.Unlock()
		switch state {
		case gomodpackage.StatePending:
			return gomodpackage.Package{}, gomodpackage.Version{}, gomodpackage.ErrVersionPending
		case gomodpackage.StateReady:
			return gomodpackage.Package{}, gomodpackage.Version{}, gomodpackage.ErrVersionExists
		}
		return gomodpackage.Package{}, gomodpackage.Version{}, gomodpackage.ErrVersionRemoved
	}
	created := false
	pkg, ok := f.packages[k]
	if !ok {
		pkg = &gomodpackage.Package{ID: k, TenantID: tenantID, RegistryID: registryID, EscapedModule: escapedModule, CreatedAt: time.Now()}
		f.packages[k] = pkg
		f.versions[k] = map[string]*gomodpackage.Version{}
		created = true
	}
	claim := v
	claim.State, claim.CreatedAt = gomodpackage.StatePending, time.Now()
	claim.PendingSince = &claim.CreatedAt
	f.versions[k][v.VersionKey] = &claim
	f.mu.Unlock()

	if err := store(ctx); err != nil {
		f.mu.Lock()
		delete(f.versions[k], v.VersionKey)
		if created && len(f.versions[k]) == 0 {
			delete(f.packages, k)
			delete(f.versions, k)
		}
		f.mu.Unlock()
		return gomodpackage.Package{}, gomodpackage.Version{}, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	cur, ok := f.versions[k][v.VersionKey]
	if !ok || cur.State != gomodpackage.StatePending {
		return gomodpackage.Package{}, gomodpackage.Version{}, gomodpackage.ErrClaimLost
	}
	cur.State = gomodpackage.StateReady
	cur.PublishedAt = time.Now()
	pkg.UpdatedAt = time.Now()
	return *pkg, *cur, nil
}

func (f *fakeStore) DeleteRegistryRows(_ context.Context, tenantID, registryID string) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for k := range f.packages {
		if strings.HasPrefix(k, tenantID+"/"+registryID+"/") {
			delete(f.packages, k)
			delete(f.versions, k)
			n++
		}
	}
	return n, nil
}

// tombstone records a permanent tombstone for a version.
func (f *fakeStore) tombstone(tenantID, registryID, escapedModule, version string) {
	versionKey, err := gomodpackage.VersionKey(version)
	if err != nil {
		panic(err)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.tombs[tombKey(tenantID, registryID, escapedModule, versionKey)] = true
}

var _ gomodpackage.Store = (*fakeStore)(nil)

type fakeTokenStore struct {
	principals map[string]auth.Principal
}

func (f *fakeTokenStore) CreateToken(context.Context, string, string, tenancy.Role, string) (auth.Token, error) {
	return auth.Token{}, nil
}
func (f *fakeTokenStore) VerifyToken(_ context.Context, plaintext string) (auth.Principal, error) {
	p, ok := f.principals[plaintext]
	if !ok {
		return auth.Principal{}, auth.ErrInvalidToken
	}
	return p, nil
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

// fakeEntitlement grants only entitlement.FeatureHostedRegistry, and only
// while licensed is set, so a test can lapse the license mid-run.
type fakeEntitlement struct{ licensed atomic.Bool }

func (f *fakeEntitlement) LimitsFor(context.Context, string) (entitlement.Limits, error) {
	return entitlement.Limits{}, nil
}
func (f *fakeEntitlement) HasFeature(_ context.Context, _ string, feature entitlement.Feature) (bool, error) {
	return f.licensed.Load() && feature == entitlement.FeatureHostedRegistry, nil
}

// fakeRegistries is the registries.Store the resolver and the upload route
// read.
type fakeRegistries struct {
	registries.Store
	mu   sync.Mutex
	rows []registries.Registry
}

func (f *fakeRegistries) add(r registries.Registry) registries.Registry {
	f.mu.Lock()
	defer f.mu.Unlock()
	if r.Ecosystem == "" {
		r.Ecosystem = registries.Go
	}
	r.Addressing = registries.AddressingPath
	r.State = registries.StateActive
	r.RetentionDays = 30
	if r.Kind == registries.KindHosted && r.StrictMode == nil {
		// Strict mode is off unless a test turns it on, so the upload tests
		// need no reservations.
		off := false
		r.StrictMode = &off
	}
	f.rows = append(f.rows, r)
	return r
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

func (f *fakeRegistries) Get(_ context.Context, tenantID, id string) (registries.Registry, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, r := range f.rows {
		if r.TenantID == tenantID && r.ID == id && r.State != registries.StateRemoved {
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

func (f *fakeRegistries) remove(id string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for i := range f.rows {
		if f.rows[i].ID == id {
			f.rows[i].State = registries.StateRemoved
			return
		}
	}
	panic("unknown registry " + id)
}

// The registries and tokens of newEnv. The ids are real UUIDs because the
// upload route refuses anything else.
const (
	hostedID    = "00000000-0000-4000-8000-000000000001"
	secondID    = "00000000-0000-4000-8000-000000000002"
	mirrorID    = "00000000-0000-4000-8000-000000000003"
	hostedSlug  = "corp"
	otherSlug   = "second"
	mirrorSlug  = "go-proxy"
	tokenOther  = "kurra_other" // a publisher in tenant t2
	tokenReader = "kurra_read"  // a reader in tenant t1
	tokenAdmin  = "kurra_admin" // an administrator of tenant t1
	// tokenDeleter holds go:pull and go:delete in tenant t1, not go:publish
	// or registries:admin. newEnv only.
	tokenDeleter = "kurra_deleter"
)

// env is the router wiring of the hosted Go tests: tenant t1 with a hosted
// registry (hostedSlug), a second one (otherSlug) and a mirror registry
// (mirrorSlug) whose upstream counts the requests it gets.
type env struct {
	deps     api.Deps
	handler  *gomodhosted.Handler
	packages gomodpackage.Store
	fake     *fakeStore // nil with a Postgres store
	regs     *fakeRegistries
	blobs    *memstore.Store
	ent      *fakeEntitlement
	gateway  *cache.Gateway
	// upstreamHits counts the requests that reached the fake proxy.
	upstreamHits atomic.Int64
	// upstream is the fake module proxy the mirror points at.
	upstream *fakeUpstream
	// namespace is set by enableNamespace.
	namespace *namespaceWiring
	// upstreamURL is where the fake proxy listens; the mirror registry's
	// upstream_url.
	upstreamURL string
	// tenant, hosted, second and mirror are the tenant and its registries
	// (the Postgres env uses real ids).
	tenant, hosted, second, mirror string
	// tombstone records a permanent tombstone for a version of the hosted
	// registry, as a removal does.
	tombstone func(modulePath, version string)
	// removeRegistry soft-removes the hosted registry.
	removeRegistry func()
	// ageRemovals moves the removal time of a module's removed versions back
	// by d, to pass a retention period.
	ageRemovals func(modulePath string, d time.Duration)
	// database is set by newPostgresEnv only.
	database *bun.DB
}

func newEnv(t *testing.T) *env {
	t.Helper()
	e := &env{blobs: memstore.New(), regs: &fakeRegistries{}, ent: &fakeEntitlement{}, tenant: "t1", hosted: hostedID, second: secondID, mirror: mirrorID}
	e.ent.licensed.Store(true)
	e.fake = newFakeStore()
	e.packages = e.fake
	e.tombstone = func(modulePath, version string) {
		escaped, err := module.EscapePath(modulePath)
		if err != nil {
			panic(err)
		}
		e.fake.tombstone(e.tenant, e.hosted, escaped, version)
	}
	e.removeRegistry = func() { e.regs.remove(e.hosted) }
	e.ageRemovals = func(modulePath string, d time.Duration) {
		escaped, err := module.EscapePath(modulePath)
		if err != nil {
			panic(err)
		}
		e.fake.backdateRemovals(e.tenant, e.hosted, escaped, d)
	}

	e.upstream = newFakeUpstream(t, &e.upstreamHits)
	upstream := e.upstream.Server

	e.upstreamURL = upstream.URL
	reg := registry.NewManager()
	e.gateway = cache.New(reg, storagetest.Shared{Store: e.blobs})

	e.regs.add(registries.Registry{ID: hostedID, TenantID: "t1", Kind: registries.KindHosted, Slug: hostedSlug, DisplayName: "corp"})
	e.regs.add(registries.Registry{ID: secondID, TenantID: "t1", Kind: registries.KindHosted, Slug: otherSlug, DisplayName: "second"})
	e.regs.add(registries.Registry{ID: mirrorID, TenantID: "t1", Kind: registries.KindMirror, Slug: mirrorSlug, DisplayName: "go proxy", UpstreamURL: upstream.URL})

	// Uploading needs a reservation store; the guardrail and the rest of the
	// namespace and trust wiring come with enableNamespace.
	e.handler = &gomodhosted.Handler{
		Store: e.packages, Gateway: e.gateway, Usage: &fakeUsageStore{}, Entitlement: e.ent,
		Reservations: &reservationstest.Reservations{Regs: e.regs},
	}
	roles := rbactest.NewStore()
	deleter, err := roles.CreateRole(context.Background(), "t1", "deleter", "", rbactest.Keys(rbac.PermissionGoPull, rbac.PermissionGoDelete))
	if err != nil {
		t.Fatalf("CreateRole: %v", err)
	}
	e.deps = api.Deps{
		Registry: reg,
		Gateway:  e.gateway,
		Tokens: &fakeTokenStore{principals: map[string]auth.Principal{
			"kurra_test": {TenantID: "t1", OrganizationID: "org1", UserID: "user-t1", Role: tenancy.RolePublisher, RoleID: string(tenancy.RolePublisher)},
			tokenOther:   {TenantID: "t2", OrganizationID: "org2", UserID: "user-t2", Role: tenancy.RolePublisher, RoleID: string(tenancy.RolePublisher)},
			tokenReader:  {TenantID: "t1", OrganizationID: "org1", UserID: "user-reader", Role: tenancy.RoleReader, RoleID: string(tenancy.RoleReader)},
			tokenAdmin:   {TenantID: "t1", OrganizationID: "org1", UserID: "user-admin", Role: tenancy.RoleAdmin, RoleID: string(tenancy.RoleAdmin)},
			tokenDeleter: {TenantID: "t1", OrganizationID: "org1", UserID: "user-deleter", Role: tenancy.RolePublisher, RoleID: deleter.ID},
		}},
		PermissionResolver:   api.NewPermissionResolver(roles, nil),
		RegistryResolver:     registries.NewResolver(e.regs, registries.WithResolverTTL(0)),
		Registries:           e.regs,
		BaseURL:              "https://kurra.example.com",
		GoModuleHosted:       e.handler,
		Usage:                &fakeUsageStore{},
		RateLimitTokens:      ratelimit.NewTokenBucket(),
		RateLimitConcurrency: ratelimit.NewConcurrencyLimiter(),
	}
	e.wireRoutes()
	return e
}

// wireRoutes registers the upload route of the env's handler.
func (e *env) wireRoutes() {
	e.deps.ExtendRoutes = func(_ *gin.Engine, admin *gin.RouterGroup, d api.Deps) {
		e.handler.RegisterRoutes(admin, d.Registries)
	}
}

// newPostgresEnv is newEnv with the real Postgres store, so the database's
// unique keys arbitrate concurrent uploads, and a fresh tenant owning two
// hosted registries and a mirror whose slug the resolver finds.
// KURRA_TEST_DATABASE_URL unset self-skips.
func newPostgresEnv(t *testing.T) *env {
	t.Helper()
	dsn := os.Getenv("KURRA_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("KURRA_TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	database, err := db.Connect(ctx, dsn)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	t.Cleanup(func() { database.Close() })
	if err := db.Migrate(ctx, database); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	organization, err := orgpg.New(database).CreateOrganization(ctx, "Acme")
	if err != nil {
		t.Fatalf("CreateOrganization: %v", err)
	}
	tenant, err := tenancypg.New(database, rbacpg.New(database)).CreateTenant(ctx, organization.ID, "Acme", "go-hosted-"+strconv.FormatInt(time.Now().UnixNano(), 36))
	if err != nil {
		t.Fatalf("CreateTenant: %v", err)
	}
	regStore := registriespg.New(database, "")
	off := false
	create := func(kind registries.Kind, slug, upstream string) registries.Registry {
		reg := registries.Registry{TenantID: tenant.ID, Ecosystem: registries.Go, Kind: kind, Slug: slug, DisplayName: slug, UpstreamURL: upstream}
		if kind == registries.KindHosted {
			reg.StrictMode = &off
		}
		r, err := regStore.Create(ctx, reg)
		if err != nil {
			t.Fatalf("create %s registry %s: %v", kind, slug, err)
		}
		return r
	}
	hostedReg := create(registries.KindHosted, hostedSlug, "")
	secondReg := create(registries.KindHosted, otherSlug, "")

	e := newEnv(t)
	e.deps.Tokens = &fakeTokenStore{principals: map[string]auth.Principal{
		"kurra_test": {TenantID: tenant.ID, OrganizationID: organization.ID, UserID: "user-pg", Role: tenancy.RolePublisher, RoleID: string(tenancy.RolePublisher)},
		tokenReader:  {TenantID: tenant.ID, OrganizationID: organization.ID, UserID: "user-pg-reader", Role: tenancy.RoleReader, RoleID: string(tenancy.RoleReader)},
		tokenAdmin:   {TenantID: tenant.ID, OrganizationID: organization.ID, UserID: "user-pg-admin", Role: tenancy.RoleAdmin, RoleID: string(tenancy.RoleAdmin)},
		// A publisher in a tenant that owns no registries.
		tokenOther: {TenantID: "00000000-0000-0000-0000-0000000000a2", OrganizationID: "org2", UserID: "user-t2", Role: tenancy.RolePublisher, RoleID: string(tenancy.RolePublisher)},
	}}
	e.deps.RegistryResolver = registries.NewResolver(regStore, registries.WithResolverTTL(0))
	e.deps.Registries = regStore
	e.database = database
	e.ageRemovals = func(modulePath string, d time.Duration) {
		_, err := database.NewRaw("UPDATE go_module_versions SET removed_at = removed_at - make_interval(secs => ?) WHERE removed_at IS NOT NULL AND tenant_id = ? AND registry_id = ? AND module_id IN (SELECT id FROM go_modules WHERE escaped_module = ?)",
			d.Seconds(), tenant.ID, hostedReg.ID, escapedPath(modulePath)).Exec(ctx)
		if err != nil {
			t.Fatalf("age removals: %v", err)
		}
	}
	e.packages = gomodpackagepg.New(database)
	e.fake = nil
	e.handler.Store = e.packages
	e.handler.Reservations = reservationspg.New(database)
	// A mirror registry of the new tenant for the routes that dispatch on it.
	mirrorReg := create(registries.KindMirror, mirrorSlug, e.upstreamURL)
	e.tenant, e.hosted, e.second, e.mirror = tenant.ID, hostedReg.ID, secondReg.ID, mirrorReg.ID
	tombs := tombstonespg.New(database)
	e.tombstone = func(modulePath, version string) {
		if _, _, err := tombs.Add(ctx, tenant.ID, hostedReg.ID, registries.Go, modulePath, version, tombstones.KindPurged, "test", ""); err != nil {
			t.Fatalf("add tombstone: %v", err)
		}
	}
	e.removeRegistry = func() {
		if _, err := regStore.Remove(ctx, tenant.ID, hostedReg.ID); err != nil {
			t.Fatalf("remove registry: %v", err)
		}
	}
	return e
}

// eachStore runs fn against the in-memory store and, when a database is
// available, the Postgres one.
func eachStore(t *testing.T, fn func(t *testing.T, e *env)) {
	t.Helper()
	t.Run("fake", func(t *testing.T) { fn(t, newEnv(t)) })
	t.Run("postgres", func(t *testing.T) { fn(t, newPostgresEnv(t)) })
}

func (e *env) router() http.Handler { return api.NewRouter(e.deps) }

// uploadPath is the admin upload route of a registry of the env's tenant.
func (e *env) uploadPath(registryID string) string {
	return "/api/v1/tenants/" + e.tenant + "/registries/" + registryID + "/go-modules"
}

// goPath is the registry-addressed GOPROXY path of the hosted registry.
func goPath(slug, rest string) string { return "/go/" + slug + "/" + rest }

// buildModuleZip builds a real module zip via golang.org/x/mod/zip's own
// CreateFromDir: a protocol-valid archive (the exact "<module>@<version>/"
// layout, go.mod present at the top level).
func buildModuleZip(t *testing.T, modulePath, version string) []byte {
	t.Helper()
	return buildModuleZipWith(t, modulePath, version, "1.21", "package foo\n")
}

// buildModuleZipWith is buildModuleZip with a chosen go directive and foo.go
// source, so two uploads of one version can carry different .mod and .zip
// bytes.
func buildModuleZipWith(t *testing.T, modulePath, version, goVersion, fooSource string) []byte {
	t.Helper()
	return buildModuleZipFiles(t, modulePath, version, map[string]string{
		"go.mod": "module " + modulePath + "\n\ngo " + goVersion + "\n",
		"foo.go": fooSource,
	})
}

// buildModuleZipFiles zips exactly the given files, so a test can leave out
// go.mod or write one that declares another module.
func buildModuleZipFiles(t *testing.T, modulePath, version string, files map[string]string) []byte {
	t.Helper()
	dir := t.TempDir()
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
	}
	var buf bytes.Buffer
	if err := zip.CreateFromDir(&buf, module.Version{Path: modulePath, Version: version}, dir); err != nil {
		t.Fatalf("CreateFromDir: %v", err)
	}
	return buf.Bytes()
}

// uploadBody builds the multipart body of an upload; an empty modulePath,
// version or nil zip leaves that field out.
func uploadBody(t *testing.T, modulePath, version string, zipBytes []byte) ([]byte, string) {
	t.Helper()
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	if modulePath != "" {
		if err := mw.WriteField("module", modulePath); err != nil {
			t.Fatalf("write module field: %v", err)
		}
	}
	if version != "" {
		if err := mw.WriteField("version", version); err != nil {
			t.Fatalf("write version field: %v", err)
		}
	}
	if zipBytes != nil {
		part, err := mw.CreateFormFile("zip", "module.zip")
		if err != nil {
			t.Fatalf("create zip field: %v", err)
		}
		if _, err := part.Write(zipBytes); err != nil {
			t.Fatalf("write zip bytes: %v", err)
		}
	}
	if err := mw.Close(); err != nil {
		t.Fatalf("close multipart writer: %v", err)
	}
	return body.Bytes(), mw.FormDataContentType()
}

func newUploadRequest(t *testing.T, token, path, modulePath, version string, zipBytes []byte) *http.Request {
	t.Helper()
	body, contentType := uploadBody(t, modulePath, version, zipBytes)
	req := httptest.NewRequest(http.MethodPost, path, bytes.NewReader(body))
	req.Header.Set("Content-Type", contentType)
	req.Header.Set("Authorization", "Bearer "+token)
	return req
}

// upload posts a module to the registry with the publisher token.
func (e *env) upload(t *testing.T, router http.Handler, registryID, modulePath, version string, zipBytes []byte) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, newUploadRequest(t, "kurra_test", e.uploadPath(registryID), modulePath, version, zipBytes))
	return rec
}

// mustUpload uploads to the main hosted registry and requires 201.
func (e *env) mustUpload(t *testing.T, router http.Handler, modulePath, version string, zipBytes []byte) {
	t.Helper()
	if rec := e.upload(t, router, e.hosted, modulePath, version, zipBytes); rec.Code != http.StatusCreated {
		t.Fatalf("upload %s@%s: status = %d, body = %s", modulePath, version, rec.Code, rec.Body.String())
	}
}

// get sends a GOPROXY request authenticated the way GOAUTH does: Bearer.
func get(router http.Handler, path string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, path, nil)
	req.Header.Set("Authorization", "Bearer kurra_test")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	return rec
}

// getBasic authenticates the way netrc does: HTTP Basic, the token as the
// password.
func getBasic(router http.Handler, path, token string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, path, nil)
	req.SetBasicAuth("any-user", token)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	return rec
}

func getWithToken(router http.Handler, path, token string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, path, nil)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	return rec
}

func serve(router http.Handler, req *http.Request) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	return rec
}

func requireStatus(t *testing.T, rec *httptest.ResponseRecorder, want int) {
	t.Helper()
	if rec.Code != want {
		t.Fatalf("status = %d, want %d (body: %s)", rec.Code, want, rec.Body.String())
	}
}

// moduleURL is a convenience for the registry-addressed path of a module's
// version file.
func moduleURL(slug, escapedModule, file string) string {
	return fmt.Sprintf("/go/%s/%s/@v/%s", slug, escapedModule, file)
}
