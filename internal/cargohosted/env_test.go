package cargohosted_test

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/uptrace/bun"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/cargohosted"
	"github.com/kurra-dev/kurra/internal/cargopackage"
	cargopackagepg "github.com/kurra-dev/kurra/internal/cargopackage/postgres"
	"github.com/kurra-dev/kurra/internal/db"
	"github.com/kurra-dev/kurra/internal/entitlement"
	orgpg "github.com/kurra-dev/kurra/internal/org/postgres"
	"github.com/kurra-dev/kurra/internal/ratelimit"
	"github.com/kurra-dev/kurra/internal/rbac"
	rbacpg "github.com/kurra-dev/kurra/internal/rbac/postgres"
	"github.com/kurra-dev/kurra/internal/rbac/rbactest"
	"github.com/kurra-dev/kurra/internal/registries"
	registriespg "github.com/kurra-dev/kurra/internal/registries/postgres"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/registry/cargo"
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

// fakeStore is an in-memory cargopackage.Store with the semantics of the real
// one: the three-step publish with a pending claim, canonical version keys and
// crate names, tombstones.
type fakeStore struct {
	mu       sync.Mutex
	packages map[string]*cargopackage.Package            // scope+name key
	versions map[string]map[string]*cargopackage.Version // scope+name key -> version key
	tombs    map[string]bool
}

func newFakeStore() *fakeStore {
	return &fakeStore{
		packages: map[string]*cargopackage.Package{},
		versions: map[string]map[string]*cargopackage.Version{},
		tombs:    map[string]bool{},
	}
}

// key scopes a crate to its registry; the tenant is part of the key so a
// registry id of another tenant finds nothing, like the real store.
func key(tenantID, registryID, name string) string {
	return tenantID + "/" + registryID + "/" + cargopackage.NameKey(name)
}

func (f *fakeStore) GetPackage(_ context.Context, tenantID, registryID, name string) (cargopackage.Package, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	p, ok := f.packages[key(tenantID, registryID, name)]
	if !ok {
		return cargopackage.Package{}, cargopackage.ErrNotFound
	}
	return *p, nil
}

func (f *fakeStore) PublishVersion(ctx context.Context, tenantID, registryID, name string, v cargopackage.Version, store func(ctx context.Context) error) (cargopackage.Package, cargopackage.Version, error) {
	f.mu.Lock()
	k := key(tenantID, registryID, name)
	if f.tombs[k+"|"+v.VersionKey] {
		f.mu.Unlock()
		return cargopackage.Package{}, cargopackage.Version{}, cargopackage.ErrVersionRemoved
	}
	if prev, ok := f.versions[k][v.VersionKey]; ok {
		state := prev.State
		f.mu.Unlock()
		switch state {
		case cargopackage.StatePending:
			return cargopackage.Package{}, cargopackage.Version{}, cargopackage.ErrVersionPending
		case cargopackage.StateReady:
			return cargopackage.Package{}, cargopackage.Version{}, cargopackage.ErrVersionExists
		}
		return cargopackage.Package{}, cargopackage.Version{}, cargopackage.ErrVersionRemoved
	}
	created := false
	pkg, ok := f.packages[k]
	if !ok {
		pkg = &cargopackage.Package{ID: k, TenantID: tenantID, RegistryID: registryID, Name: name, Revision: 1, CreatedAt: time.Now()}
		f.packages[k] = pkg
		f.versions[k] = map[string]*cargopackage.Version{}
		created = true
	}
	claim := v
	claim.State, claim.CreatedAt = cargopackage.StatePending, time.Now()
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
		return cargopackage.Package{}, cargopackage.Version{}, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	cur, ok := f.versions[k][v.VersionKey]
	if !ok || cur.State != cargopackage.StatePending {
		return cargopackage.Package{}, cargopackage.Version{}, cargopackage.ErrClaimLost
	}
	cur.State = cargopackage.StateReady
	cur.PublishedAt = time.Now()
	pkg.UpdatedAt = time.Now()
	pkg.Revision++
	return *pkg, *cur, nil
}

func (f *fakeStore) GetVersion(_ context.Context, tenantID, registryID, name, version string) (cargopackage.Version, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, v := range f.versions[key(tenantID, registryID, name)] {
		if v.Version != version || v.State == cargopackage.StatePending {
			continue
		}
		if v.IsGone() {
			return cargopackage.Version{}, cargopackage.ErrRemoved
		}
		return *v, nil
	}
	return cargopackage.Version{}, cargopackage.ErrNotFound
}

func (f *fakeStore) ListVersions(_ context.Context, tenantID, registryID, name string) (cargopackage.Package, []cargopackage.Version, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	k := key(tenantID, registryID, name)
	pkg, ok := f.packages[k]
	if !ok {
		return cargopackage.Package{}, nil, cargopackage.ErrNotFound
	}
	var out []cargopackage.Version
	for _, v := range f.versions[k] {
		if v.State != cargopackage.StatePending {
			out = append(out, *v)
		}
	}
	if len(out) == 0 {
		return cargopackage.Package{}, nil, cargopackage.ErrNotFound
	}
	sortByPublished(out)
	return *pkg, out, nil
}

func sortByPublished(vs []cargopackage.Version) {
	for i := 1; i < len(vs); i++ {
		for j := i; j > 0 && vs[j].PublishedAt.Before(vs[j-1].PublishedAt); j-- {
			vs[j], vs[j-1] = vs[j-1], vs[j]
		}
	}
}

func (f *fakeStore) SetYanked(_ context.Context, tenantID, registryID, name, version string, yanked bool) (cargopackage.Version, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	k := key(tenantID, registryID, name)
	for _, v := range f.versions[k] {
		if v.Version == version && v.State != cargopackage.StatePending {
			if v.IsGone() {
				return cargopackage.Version{}, false, cargopackage.ErrRemoved
			}
			if v.Yanked == yanked {
				return *v, false, nil
			}
			v.Yanked = yanked
			f.packages[k].Revision++
			f.packages[k].UpdatedAt = time.Now()
			return *v, true, nil
		}
	}
	return cargopackage.Version{}, false, cargopackage.ErrNotFound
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

// tombstone records a permanent tombstone for name and version.
func (f *fakeStore) tombstone(tenantID, registryID, name, version string) {
	versionKey, err := cargopackage.ParseVersion(version)
	if err != nil {
		panic(err)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.tombs[key(tenantID, registryID, name)+"|"+versionKey] = true
}

var _ cargopackage.Store = (*fakeStore)(nil)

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

// fakeEntitlement grants only FeatureHostedRegistry, and only while licensed
// is set.
type fakeEntitlement struct{ licensed atomic.Bool }

func (f *fakeEntitlement) LimitsFor(context.Context, string) (entitlement.Limits, error) {
	return entitlement.Limits{}, nil
}
func (f *fakeEntitlement) HasFeature(_ context.Context, _ string, feature entitlement.Feature) (bool, error) {
	return f.licensed.Load() && feature == entitlement.FeatureHostedRegistry, nil
}

// fakeRegistries is the registries.Store the resolver reads.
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
	r.Ecosystem = registries.Cargo
	r.Addressing = registries.AddressingPath
	r.State = registries.StateActive
	r.RetentionDays = 30
	if r.Kind == registries.KindHosted && r.StrictMode == nil {
		// Strict mode is off unless a test turns it on, so the publish
		// tests need no reservations.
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

// The registries and tokens of newEnv.
const (
	hostedID    = "reg-hosted"
	hostedSlug  = "main"
	mirrorID    = "reg-mirror"
	mirrorSlug  = "crates"
	tokenOther  = "kurra_other" // a publisher in tenant t2
	tokenReader = "kurra_read"  // a reader in tenant t1
	tokenAdmin  = "kurra_admin" // an administrator of tenant t1
	// tokenDeleter holds cargo:pull and cargo:delete in tenant t1, not
	// cargo:publish or registries:admin. newEnv only.
	tokenDeleter = "kurra_deleter"
	publicBase   = "https://kurra.example.com"
)

// env is the router wiring of the hosted Cargo tests: tenant t1 with a hosted
// registry (hostedSlug) and a mirror registry (mirrorSlug) whose upstream
// counts the requests it gets.
type env struct {
	deps     api.Deps
	handler  *cargohosted.Handler
	packages cargopackage.Store
	fake     *fakeStore // nil with a Postgres store
	regs     *fakeRegistries
	blobs    *memstore.Store
	ent      *fakeEntitlement
	gateway  *cache.Gateway
	// upstreamHits counts the requests that reached the fake crates.io.
	upstreamHits atomic.Int64
	// upstream is the fake crates.io the mirror points at; it serves only foo
	// until a test adds names.
	upstream *fakeUpstream
	// namespace is set by enableNamespace.
	namespace *namespaceWiring
	// tenant and hosted are the tenant and hosted registry the requests of
	// the tests address (the Postgres env uses real ids).
	tenant, hosted string
	// tombstone records a permanent tombstone for a version of the hosted
	// registry, as a removal does.
	tombstone func(name, version string)
	// ageRemovals moves the removal time of a crate's removed versions back
	// by d, to pass a retention period.
	ageRemovals func(name string, d time.Duration)
	// database is set by newPostgresEnv only.
	database *bun.DB
}

func newEnv(t *testing.T) *env {
	t.Helper()
	e := &env{blobs: memstore.New(), regs: &fakeRegistries{}, ent: &fakeEntitlement{}, tenant: "t1", hosted: hostedID}
	e.ent.licensed.Store(true)
	e.fake = newFakeStore()
	e.packages = e.fake
	e.tombstone = func(name, version string) { e.fake.tombstone(e.tenant, e.hosted, name, version) }
	e.ageRemovals = func(name string, d time.Duration) { e.fake.backdateRemovals(e.tenant, e.hosted, name, d) }

	e.upstream = newFakeUpstream(t, &e.upstreamHits)
	e.upstream.setPublic("foo")
	upstream := e.upstream.Server

	reg := registry.NewManager()
	reg.Register(&cargo.Adapter{Upstream: upstream.URL, IndexUpstream: upstream.URL, Client: upstream.Client()})
	e.gateway = cache.New(reg, storagetest.Shared{Store: e.blobs})

	e.regs.add(registries.Registry{ID: hostedID, TenantID: "t1", Kind: registries.KindHosted, Slug: hostedSlug, DisplayName: "main"})
	e.regs.add(registries.Registry{ID: mirrorID, TenantID: "t1", Kind: registries.KindMirror, Slug: mirrorSlug, DisplayName: "crates", UpstreamURL: upstream.URL})

	e.handler = &cargohosted.Handler{Store: e.packages, Gateway: e.gateway, Usage: &fakeUsageStore{}, Entitlement: e.ent}
	// Publishing needs a reservation store; the guardrail and the rest of the
	// namespace and trust wiring come with enableNamespace.
	e.handler.Reservations = &reservationstest.Reservations{Regs: e.regs}
	roles := rbactest.NewStore()
	deleter, err := roles.CreateRole(context.Background(), "t1", "deleter", "", rbactest.Keys(rbac.PermissionCargoPull, rbac.PermissionCargoDelete))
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
		BaseURL:              publicBase,
		CargoHosted:          e.handler,
		Usage:                &fakeUsageStore{},
		RateLimitTokens:      ratelimit.NewTokenBucket(),
		RateLimitConcurrency: ratelimit.NewConcurrencyLimiter(),
		ExtendRoutes: func(_ *gin.Engine, admin *gin.RouterGroup, d api.Deps) {
			e.handler.RegisterRoutes(admin, d.Registries)
		},
	}
	return e
}

// newPostgresEnv is newEnv with the real Postgres store, so the database's
// unique keys arbitrate concurrent publishes, and a fresh tenant owning a
// hosted registry "main" (and a mirror "crates", whose slug the resolver
// finds). KURRA_TEST_DATABASE_URL unset self-skips.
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
	tenant, err := tenancypg.New(database, rbacpg.New(database)).CreateTenant(ctx, organization.ID, "Acme", "cargo-hosted-"+strconv.FormatInt(time.Now().UnixNano(), 36))
	if err != nil {
		t.Fatalf("CreateTenant: %v", err)
	}
	regStore := registriespg.New(database, "")
	off := false
	hostedReg, err := regStore.Create(ctx, registries.Registry{TenantID: tenant.ID, Ecosystem: registries.Cargo, Kind: registries.KindHosted, Slug: hostedSlug, DisplayName: "main", StrictMode: &off})
	if err != nil {
		t.Fatalf("create hosted registry: %v", err)
	}

	e := newEnv(t)
	e.deps.Tokens = &fakeTokenStore{principals: map[string]auth.Principal{
		"kurra_test": {TenantID: tenant.ID, OrganizationID: organization.ID, UserID: "user-pg", Role: tenancy.RolePublisher, RoleID: string(tenancy.RolePublisher)},
		tokenReader:  {TenantID: tenant.ID, OrganizationID: organization.ID, UserID: "user-pg-reader", Role: tenancy.RoleReader, RoleID: string(tenancy.RoleReader)},
		tokenAdmin:   {TenantID: tenant.ID, OrganizationID: organization.ID, UserID: "user-pg-admin", Role: tenancy.RoleAdmin, RoleID: string(tenancy.RoleAdmin)},
	}}
	e.deps.Registries = regStore
	e.database = database
	e.ageRemovals = func(name string, d time.Duration) {
		_, err := database.NewRaw("UPDATE cargo_package_versions SET removed_at = removed_at - make_interval(secs => ?) WHERE removed_at IS NOT NULL AND tenant_id = ? AND registry_id = ? AND package_id IN (SELECT id FROM cargo_packages WHERE name_key = ?)",
			d.Seconds(), tenant.ID, hostedReg.ID, cargopackage.NameKey(name)).Exec(ctx)
		if err != nil {
			t.Fatalf("age removals: %v", err)
		}
	}
	e.deps.RegistryResolver = registries.NewResolver(regStore)
	e.packages = cargopackagepg.New(database)
	e.fake = nil
	e.handler.Store = e.packages
	e.handler.Reservations = reservationspg.New(database)
	// A mirror registry of the new tenant for the routes that dispatch on it.
	if _, err := regStore.Create(ctx, registries.Registry{TenantID: tenant.ID, Ecosystem: registries.Cargo, Kind: registries.KindMirror, Slug: mirrorSlug, DisplayName: "crates", UpstreamURL: e.upstream.URL}); err != nil {
		t.Fatalf("create mirror registry: %v", err)
	}
	e.tenant, e.hosted = tenant.ID, hostedReg.ID
	tombs := tombstonespg.New(database)
	e.tombstone = func(name, version string) {
		if _, _, err := tombs.Add(ctx, tenant.ID, hostedReg.ID, registries.Cargo, name, version, tombstones.KindPurged, "test", ""); err != nil {
			t.Fatalf("add tombstone: %v", err)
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

// hostedURL is the path prefix of the main hosted registry.
const hostedURL = "/cargo/" + hostedSlug

// publishSpec describes one `cargo publish`; zero fields take defaults.
type publishSpec struct {
	token, slug string
	meta        map[string]any
	crate       []byte
}

func (s publishSpec) body(t *testing.T) []byte {
	t.Helper()
	crate := s.crate
	if crate == nil {
		crate = []byte("crate-bytes")
	}
	return buildPublishBody(t, s.meta, crate)
}

// buildPublishBody frames a cargo publish request exactly as a real
// `cargo publish` does: <u32 LE metadata length><metadata JSON><u32 LE
// crate length><crate bytes>.
func buildPublishBody(t *testing.T, metadata map[string]any, crateBytes []byte) []byte {
	t.Helper()
	metaJSON, err := json.Marshal(metadata)
	if err != nil {
		t.Fatalf("marshal metadata: %v", err)
	}
	var buf bytes.Buffer
	buf.Write(binary.LittleEndian.AppendUint32(nil, uint32(len(metaJSON))))
	buf.Write(metaJSON)
	buf.Write(binary.LittleEndian.AppendUint32(nil, uint32(len(crateBytes))))
	buf.Write(crateBytes)
	return buf.Bytes()
}

func meta(name, version string) map[string]any {
	return map[string]any{"name": name, "vers": version, "deps": []any{}, "features": map[string]any{}}
}

// doCargoRequest authenticates the way a real `cargo` client does: the raw
// token in the Authorization header, no "Bearer " prefix.
func doCargoRequest(router http.Handler, method, path, token string, body []byte) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, bytes.NewReader(body))
	req.Header.Set("Authorization", token)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	return rec
}

// publish sends spec to the registry it names (the hosted one by default).
func publish(t *testing.T, router http.Handler, s publishSpec) *httptest.ResponseRecorder {
	t.Helper()
	if s.token == "" {
		s.token = "kurra_test"
	}
	if s.slug == "" {
		s.slug = hostedSlug
	}
	return doCargoRequest(router, http.MethodPut, "/cargo/"+s.slug+"/api/v1/crates/new", s.token, s.body(t))
}

// mustPublish publishes and requires 200.
func mustPublish(t *testing.T, router http.Handler, s publishSpec) {
	t.Helper()
	if rec := publish(t, router, s); rec.Code != http.StatusOK {
		t.Fatalf("publish: status = %d, body = %s", rec.Code, rec.Body.String())
	}
}

func get(router http.Handler, path, token string) *httptest.ResponseRecorder {
	return doCargoRequest(router, http.MethodGet, path, token, nil)
}

// errorDetail returns errors[0].detail of a Cargo error body, failing the test
// if the body is not in that shape.
func errorDetail(t *testing.T, rec *httptest.ResponseRecorder) string {
	t.Helper()
	var body struct {
		Errors []struct {
			Detail string `json:"detail"`
		} `json:"errors"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || len(body.Errors) == 0 || body.Errors[0].Detail == "" {
		t.Fatalf("body = %q, want cargo's {\"errors\":[{\"detail\"}]}", rec.Body.String())
	}
	return body.Errors[0].Detail
}

func requireStatus(t *testing.T, rec *httptest.ResponseRecorder, want int) {
	t.Helper()
	if rec.Code != want {
		t.Fatalf("status = %d, want %d (body: %s)", rec.Code, want, rec.Body.String())
	}
}

// requireCargoError requires status and a Cargo error body.
func requireCargoError(t *testing.T, rec *httptest.ResponseRecorder, want int) string {
	t.Helper()
	requireStatus(t, rec, want)
	return errorDetail(t, rec)
}
