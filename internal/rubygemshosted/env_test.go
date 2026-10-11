package rubygemshosted_test

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/uptrace/bun"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/db"
	"github.com/kurra-dev/kurra/internal/entitlement"
	"github.com/kurra-dev/kurra/internal/hosted"
	orgpg "github.com/kurra-dev/kurra/internal/org/postgres"
	"github.com/kurra-dev/kurra/internal/ratelimit"
	rbacpg "github.com/kurra-dev/kurra/internal/rbac/postgres"
	"github.com/kurra-dev/kurra/internal/rbac/rbactest"
	"github.com/kurra-dev/kurra/internal/registries"
	registriespg "github.com/kurra-dev/kurra/internal/registries/postgres"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/registry/rubygems"
	reservationspg "github.com/kurra-dev/kurra/internal/reservations/postgres"
	"github.com/kurra-dev/kurra/internal/reservations/reservationstest"
	"github.com/kurra-dev/kurra/internal/rubygemshosted"
	"github.com/kurra-dev/kurra/internal/rubygemspackage"
	rubygemspackagepg "github.com/kurra-dev/kurra/internal/rubygemspackage/postgres"
	"github.com/kurra-dev/kurra/internal/storage/memstore"
	"github.com/kurra-dev/kurra/internal/storage/storagetest"
	"github.com/kurra-dev/kurra/internal/tenancy"
	tenancypg "github.com/kurra-dev/kurra/internal/tenancy/postgres"
	"github.com/kurra-dev/kurra/internal/tombstones"
	tombstonespg "github.com/kurra-dev/kurra/internal/tombstones/postgres"
	"github.com/kurra-dev/kurra/internal/usage"
)

// testGemFixture is a real gem built with `gem build` in a throwaway ruby
// container (kurra-test 1.0.0, runtime dep rake >= 12.0, < 14,
// required_ruby_version >= 2.7).
const testGemFixture = "testdata/kurra-test-1.0.0.gem"

// fakeStore is an in-memory rubygemspackage.Store with the semantics of the
// real one: the three-step push with a pending claim, canonical version keys
// and case-insensitive gem names, tombstones.
type fakeStore struct {
	mu       sync.Mutex
	packages map[string]*rubygemspackage.Package            // scope+name key
	versions map[string]map[string]*rubygemspackage.Version // scope+name key -> version key
	tombs    map[string]bool
}

func newFakeStore() *fakeStore {
	return &fakeStore{
		packages: map[string]*rubygemspackage.Package{},
		versions: map[string]map[string]*rubygemspackage.Version{},
		tombs:    map[string]bool{},
	}
}

// key scopes a gem to its registry; the tenant is part of the key so a
// registry id of another tenant finds nothing, like the real store.
func key(tenantID, registryID, name string) string {
	return tenantID + "/" + registryID + "/" + rubygemspackage.NameKey(name)
}

func (f *fakeStore) ListVersions(_ context.Context, tenantID, registryID, name string) (rubygemspackage.Package, []rubygemspackage.Version, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	k := key(tenantID, registryID, name)
	pkg, ok := f.packages[k]
	if !ok {
		return rubygemspackage.Package{}, nil, rubygemspackage.ErrNotFound
	}
	var out []rubygemspackage.Version
	for _, v := range f.versions[k] {
		if v.State == rubygemspackage.StateReady || v.Removed() {
			out = append(out, *v)
		}
	}
	if len(out) == 0 {
		return rubygemspackage.Package{}, nil, rubygemspackage.ErrNotFound
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt.Before(out[j].CreatedAt) })
	return *pkg, out, nil
}

func (f *fakeStore) ListAllVersions(_ context.Context, tenantID, registryID string) ([]rubygemspackage.NamedVersion, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	prefix := tenantID + "/" + registryID + "/"
	var out []rubygemspackage.NamedVersion
	for k, pkg := range f.packages {
		if !strings.HasPrefix(k, prefix) {
			continue
		}
		for _, v := range f.versions[k] {
			if v.State == rubygemspackage.StateReady || v.Removed() {
				out = append(out, rubygemspackage.NamedVersion{Name: pkg.Name, Version: *v})
			}
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if ki, kj := rubygemspackage.NameKey(out[i].Name), rubygemspackage.NameKey(out[j].Name); ki != kj {
			return ki < kj
		}
		return out[i].CreatedAt.Before(out[j].CreatedAt)
	})
	return out, nil
}

func (f *fakeStore) GetByFilename(_ context.Context, tenantID, registryID, filename string) (rubygemspackage.NamedVersion, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	prefix := tenantID + "/" + registryID + "/"
	for k, pkg := range f.packages {
		if !strings.HasPrefix(k, prefix) {
			continue
		}
		for _, v := range f.versions[k] {
			if v.State == rubygemspackage.StateReady && v.Filename(pkg.Name) == filename {
				return rubygemspackage.NamedVersion{Name: pkg.Name, Version: *v}, nil
			}
		}
	}
	return rubygemspackage.NamedVersion{}, rubygemspackage.ErrNotFound
}

func (f *fakeStore) PublishVersion(ctx context.Context, tenantID, registryID, name string, v rubygemspackage.Version, store func(ctx context.Context) error) (rubygemspackage.Package, rubygemspackage.Version, error) {
	f.mu.Lock()
	k := key(tenantID, registryID, name)
	if pkg, ok := f.packages[k]; ok && pkg.Name != name {
		f.mu.Unlock()
		return rubygemspackage.Package{}, rubygemspackage.Version{}, rubygemspackage.ErrNameTaken
	}
	if f.tombs[k+"|"+v.VersionKey] {
		f.mu.Unlock()
		return rubygemspackage.Package{}, rubygemspackage.Version{}, rubygemspackage.ErrVersionRemoved
	}
	if prev, ok := f.versions[k][v.VersionKey]; ok {
		state := prev.State
		f.mu.Unlock()
		switch state {
		case rubygemspackage.StatePending:
			return rubygemspackage.Package{}, rubygemspackage.Version{}, rubygemspackage.ErrVersionPending
		case rubygemspackage.StateReady:
			return rubygemspackage.Package{}, rubygemspackage.Version{}, rubygemspackage.ErrVersionExists
		}
		return rubygemspackage.Package{}, rubygemspackage.Version{}, rubygemspackage.ErrVersionRemoved
	}
	created := false
	pkg, ok := f.packages[k]
	if !ok {
		pkg = &rubygemspackage.Package{ID: k, TenantID: tenantID, RegistryID: registryID, Name: name, CreatedAt: time.Now()}
		f.packages[k] = pkg
		f.versions[k] = map[string]*rubygemspackage.Version{}
		created = true
	}
	claim := v
	claim.Platform = rubygemspackage.NormalizePlatform(v.Platform)
	claim.State, claim.CreatedAt = rubygemspackage.StatePending, time.Now()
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
		return rubygemspackage.Package{}, rubygemspackage.Version{}, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	cur, ok := f.versions[k][v.VersionKey]
	if !ok || cur.State != rubygemspackage.StatePending {
		return rubygemspackage.Package{}, rubygemspackage.Version{}, rubygemspackage.ErrClaimLost
	}
	cur.State = rubygemspackage.StateReady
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

// tombstone records a permanent tombstone for name, version and platform.
func (f *fakeStore) tombstone(tenantID, registryID, name, version, platform string) {
	versionKey, err := rubygemspackage.ParseVersion(version, platform)
	if err != nil {
		panic(err)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.tombs[key(tenantID, registryID, name)+"|"+versionKey] = true
}

var _ rubygemspackage.Store = (*fakeStore)(nil)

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

// recordingAudit keeps the audit events the handler records.
type recordingAudit struct {
	mu     sync.Mutex
	events []audit.Event
}

func (r *recordingAudit) Record(_ context.Context, e audit.Event) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.events = append(r.events, e)
	return nil
}

// actions returns the audit actions recorded so far, in order.
func (r *recordingAudit) actions() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]string, len(r.events))
	for i, e := range r.events {
		out[i] = e.Action
	}
	return out
}

// last returns the most recent event, failing the test when there is none.
func (r *recordingAudit) last(t *testing.T) audit.Event {
	t.Helper()
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.events) == 0 {
		t.Fatal("no audit event was recorded")
	}
	return r.events[len(r.events)-1]
}

// recordingUsage keeps the bytes of each metered read.
type recordingUsage struct {
	mu    sync.Mutex
	reads []int64
}

func (r *recordingUsage) RecordRequest(_ context.Context, _, _ string, bytes int64, _ bool) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.reads = append(r.reads, bytes)
	return nil
}

// count is the number of metered requests that served bytes, which are the
// downloads: a publish is metered with none.
func (r *recordingUsage) count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	n := 0
	for _, b := range r.reads {
		if b > 0 {
			n++
		}
	}
	return n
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
	r.Ecosystem = registries.RubyGems
	r.Addressing = registries.AddressingPath
	r.State = registries.StateActive
	r.RetentionDays = 30
	if r.Kind == registries.KindHosted && r.StrictMode == nil {
		// Strict mode is off unless a test turns it on, so the push tests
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
	mirrorSlug  = "rubygems"
	otherSlug   = "second"
	tokenOther  = "kurra_other" // a publisher in tenant t2
	tokenReader = "kurra_read"  // a reader in tenant t1
	tokenAdmin  = "kurra_admin" // an administrator of tenant t1
	publicBase  = "https://kurra.example.com"
)

// env is the router wiring of the hosted RubyGems tests: tenant t1 with a
// hosted registry (hostedSlug), a second one (otherSlug) and a mirror registry
// (mirrorSlug) whose upstream counts the requests it gets.
type env struct {
	deps     api.Deps
	handler  *rubygemshosted.Handler
	packages rubygemspackage.Store
	fake     *fakeStore // nil with a Postgres store
	regs     *fakeRegistries
	blobs    *memstore.Store
	ent      *fakeEntitlement
	audit    *recordingAudit
	metered  *recordingUsage
	gateway  *cache.Gateway
	// upstreamHits counts the requests that reached the fake rubygems.org.
	upstreamHits atomic.Int64
	// upstream is the fake rubygems.org the mirror points at.
	upstream *fakeUpstream
	// namespace is set by enableNamespace.
	namespace *namespaceWiring
	// tenant, hosted and second are the tenant and the two hosted registries
	// the requests of the tests address (the Postgres env uses real ids).
	tenant, hosted, second string
	// tombstone records a permanent tombstone for a version of the hosted
	// registry, as a removal does.
	tombstone func(name, version, platform string)
	// removeRegistry soft-removes the hosted registry.
	removeRegistry func()
	// ageRemovals moves the removal time of a gem's removed versions back by
	// d, to pass a retention period.
	ageRemovals func(name string, d time.Duration)
	// database is set by newPostgresEnv only.
	database *bun.DB
}

func newEnv(t *testing.T) *env {
	t.Helper()
	e := &env{blobs: memstore.New(), regs: &fakeRegistries{}, ent: &fakeEntitlement{}, tenant: "t1", hosted: hostedID, second: "reg-second"}
	e.ent.licensed.Store(true)
	e.fake = newFakeStore()
	e.packages = e.fake
	e.tombstone = func(name, version, platform string) { e.fake.tombstone(e.tenant, e.hosted, name, version, platform) }
	e.removeRegistry = func() { e.regs.remove(e.hosted) }
	e.ageRemovals = func(name string, d time.Duration) { e.fake.backdateRemovals(e.tenant, e.hosted, name, d) }

	e.upstream = newFakeUpstream(t, &e.upstreamHits)
	upstream := e.upstream.Server

	reg := registry.NewManager()
	reg.Register(&rubygems.Adapter{Upstream: upstream.URL, Client: upstream.Client()})
	e.gateway = cache.New(reg, storagetest.Shared{Store: e.blobs})

	e.regs.add(registries.Registry{ID: hostedID, TenantID: "t1", Kind: registries.KindHosted, Slug: hostedSlug, DisplayName: "main"})
	e.regs.add(registries.Registry{ID: "reg-second", TenantID: "t1", Kind: registries.KindHosted, Slug: otherSlug, DisplayName: "second"})
	e.regs.add(registries.Registry{ID: mirrorID, TenantID: "t1", Kind: registries.KindMirror, Slug: mirrorSlug, DisplayName: "rubygems", UpstreamURL: upstream.URL})

	e.audit, e.metered = &recordingAudit{}, &recordingUsage{}
	e.handler = &rubygemshosted.Handler{
		Store: e.packages, Gateway: e.gateway, Usage: &fakeUsageStore{}, Entitlement: e.ent,
		Governance: hosted.NewDefault(e.audit, e.metered, nil),
		// Pushing needs a reservation store; the guardrail and the rest of
		// the namespace and trust wiring come with enableNamespace.
		Reservations: &reservationstest.Reservations{Regs: e.regs},
	}
	e.deps = api.Deps{
		Registry: reg,
		Gateway:  e.gateway,
		Tokens: &fakeTokenStore{principals: map[string]auth.Principal{
			"kurra_test": {TenantID: "t1", OrganizationID: "org1", UserID: "user-t1", Role: tenancy.RolePublisher, RoleID: string(tenancy.RolePublisher)},
			tokenOther:   {TenantID: "t2", OrganizationID: "org2", UserID: "user-t2", Role: tenancy.RolePublisher, RoleID: string(tenancy.RolePublisher)},
			tokenReader:  {TenantID: "t1", OrganizationID: "org1", UserID: "user-reader", Role: tenancy.RoleReader, RoleID: string(tenancy.RoleReader)},
			tokenAdmin:   {TenantID: "t1", OrganizationID: "org1", UserID: "user-admin", Role: tenancy.RoleAdmin, RoleID: string(tenancy.RoleAdmin)},
		}},
		PermissionResolver:   api.NewPermissionResolver(rbactest.NewStore(), nil),
		RegistryResolver:     registries.NewResolver(e.regs, registries.WithResolverTTL(0)),
		Registries:           e.regs,
		BaseURL:              publicBase,
		RubyGemsHosted:       e.handler,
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
// unique keys arbitrate concurrent pushes, and a fresh tenant owning two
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
	tenant, err := tenancypg.New(database, rbacpg.New(database)).CreateTenant(ctx, organization.ID, "Acme", "rubygems-hosted-"+strconv.FormatInt(time.Now().UnixNano(), 36))
	if err != nil {
		t.Fatalf("CreateTenant: %v", err)
	}
	regStore := registriespg.New(database, "")
	off := false
	create := func(kind registries.Kind, slug, upstream string) registries.Registry {
		reg := registries.Registry{TenantID: tenant.ID, Ecosystem: registries.RubyGems, Kind: kind, Slug: slug, DisplayName: slug, UpstreamURL: upstream}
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
	e.ageRemovals = func(name string, d time.Duration) {
		_, err := database.NewRaw("UPDATE rubygems_package_versions SET removed_at = removed_at - make_interval(secs => ?) WHERE removed_at IS NOT NULL AND tenant_id = ? AND registry_id = ? AND package_id IN (SELECT id FROM rubygems_packages WHERE name_key = ?)",
			d.Seconds(), tenant.ID, hostedReg.ID, rubygemspackage.NameKey(name)).Exec(ctx)
		if err != nil {
			t.Fatalf("age removals: %v", err)
		}
	}
	e.packages = rubygemspackagepg.New(database)
	e.fake = nil
	e.handler.Store = e.packages
	e.handler.Reservations = reservationspg.New(database)
	// A mirror registry of the new tenant for the routes that dispatch on it.
	create(registries.KindMirror, mirrorSlug, e.upstream.URL)
	e.tenant, e.hosted, e.second = tenant.ID, hostedReg.ID, secondReg.ID
	tombs := tombstonespg.New(database)
	e.tombstone = func(name, version, platform string) {
		if _, _, err := tombs.Add(ctx, tenant.ID, hostedReg.ID, registries.RubyGems, name, rubygemspackage.TombstoneVersion(version, platform), tombstones.KindPurged, "test", ""); err != nil {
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

// hostedURL is the path prefix of the main hosted registry.
const hostedURL = "/rubygems/" + hostedSlug

// request sends a request authenticated the way `gem push`/`gem yank` do: the
// raw token in the Authorization header.
func request(router http.Handler, method, path, token string, body []byte, form url.Values) *httptest.ResponseRecorder {
	if form != nil {
		body = []byte(form.Encode())
	}
	req := httptest.NewRequest(method, path, bytes.NewReader(body))
	if token != "" {
		req.Header.Set("Authorization", token)
	}
	if form != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	return rec
}

// requestBasic authenticates the way bundler does: HTTP Basic, the token as
// the password.
func requestBasic(router http.Handler, path, token string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, path, nil)
	req.SetBasicAuth("x", token)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	return rec
}

func get(router http.Handler, path string) *httptest.ResponseRecorder {
	return request(router, http.MethodGet, path, "kurra_test", nil, nil)
}

// push posts gem to the registry at prefix with the publisher token.
func push(router http.Handler, prefix string, gem []byte) *httptest.ResponseRecorder {
	return request(router, http.MethodPost, prefix+"/api/v1/gems", "kurra_test", gem, nil)
}

// mustPush pushes to the main hosted registry and requires 200.
func mustPush(t *testing.T, router http.Handler, gem []byte) {
	t.Helper()
	if rec := push(router, hostedURL, gem); rec.Code != http.StatusOK {
		t.Fatalf("push: status = %d, body = %s", rec.Code, rec.Body.String())
	}
}

func requireStatus(t *testing.T, rec *httptest.ResponseRecorder, want int) {
	t.Helper()
	if rec.Code != want {
		t.Fatalf("status = %d, want %d (body: %s)", rec.Code, want, rec.Body.String())
	}
}

func fixture(t *testing.T) []byte {
	t.Helper()
	b, err := os.ReadFile(testGemFixture)
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}
	return b
}

// gemOpts describes a gem for buildGem; zero fields take defaults.
type gemOpts struct {
	name, version, platform string
	payload                 string
	// deps are runtime dependencies as {name, requirement}.
	deps [][2]string
	// dev is a development dependency, which the index leaves out.
	dev           string
	rubyReq       string
	checksums     string // "" or "valid" (SHA256 and SHA512), "bad" (a wrong SHA256), "none" omits the entry
	checksumBytes []byte // replaces the checksums.yaml.gz entry's bytes
	dataBytes     []byte // replaces the data.tar.gz entry's bytes
	metaBytes     []byte // replaces the metadata.gz entry's bytes
	omit          []string
	extraNames    []string // additional tar entries with these names
	duplicate     string   // an entry written twice
}

func (o gemOpts) withDefaults() gemOpts {
	if o.name == "" {
		o.name = "kurra-test"
	}
	if o.version == "" {
		o.version = "1.0.0"
	}
	if o.platform == "" {
		o.platform = "ruby"
	}
	if o.payload == "" {
		o.payload = "payload"
	}
	return o
}

func gzipBytes(t *testing.T, b []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	if _, err := zw.Write(b); err != nil {
		t.Fatalf("gzip: %v", err)
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("gzip: %v", err)
	}
	return buf.Bytes()
}

// specYAML is a gemspec the way Ruby's serializer writes it, including the
// shared requirement alias.
func specYAML(o gemOpts) string {
	var b strings.Builder
	b.WriteString("--- !ruby/object:Gem::Specification\n")
	b.WriteString("name: " + o.name + "\n")
	b.WriteString("version: !ruby/object:Gem::Version\n  version: '" + o.version + "'\n")
	b.WriteString("platform: " + o.platform + "\n")
	if o.deps == nil && o.dev == "" {
		b.WriteString("dependencies: []\n")
	} else {
		b.WriteString("dependencies:\n")
	}
	for i, d := range o.deps {
		fmt.Fprintf(&b, "- !ruby/object:Gem::Dependency\n  name: %s\n  requirement: &id%03d !ruby/object:Gem::Requirement\n    requirements:\n    - - \">=\"\n      - !ruby/object:Gem::Version\n        version: '%s'\n  type: :runtime\n  prerelease: false\n  version_requirements: *id%03d\n", d[0], i+1, d[1], i+1)
	}
	if o.dev != "" {
		fmt.Fprintf(&b, "- !ruby/object:Gem::Dependency\n  name: %s\n  requirement: !ruby/object:Gem::Requirement\n    requirements:\n    - - \">=\"\n      - !ruby/object:Gem::Version\n        version: '0'\n  type: :development\n  prerelease: false\n", o.dev)
	}
	if o.rubyReq != "" {
		b.WriteString("required_ruby_version: !ruby/object:Gem::Requirement\n  requirements:\n  - - \">=\"\n    - !ruby/object:Gem::Version\n      version: '" + o.rubyReq + "'\n")
	}
	return b.String()
}

// buildGem builds a .gem: a tar of metadata.gz, data.tar.gz and checksums.yaml.gz,
// as `gem build` writes them. data.tar.gz is a gzip of the payload, so two
// pushes of one name and version can carry different bytes.
func buildGem(t *testing.T, o gemOpts) []byte {
	t.Helper()
	o = o.withDefaults()
	meta := o.metaBytes
	if meta == nil {
		meta = gzipBytes(t, []byte(specYAML(o)))
	}
	data := o.dataBytes
	if data == nil {
		data = gzipBytes(t, []byte(o.payload))
	}

	entries := []struct {
		name string
		body []byte
	}{{"metadata.gz", meta}, {"data.tar.gz", data}}
	if o.checksums != "none" {
		sum := func(b []byte) (string, string) {
			s2, s5 := sha256.Sum256(b), sha512.Sum512(b)
			return hex.EncodeToString(s2[:]), hex.EncodeToString(s5[:])
		}
		mSHA256, mSHA512 := sum(meta)
		dSHA256, dSHA512 := sum(data)
		if o.checksums == "bad" {
			dSHA256 = strings.Repeat("0", 64)
		}
		y := gzipBytes(t, []byte(fmt.Sprintf("---\nSHA256:\n  metadata.gz: %s\n  data.tar.gz: %s\nSHA512:\n  metadata.gz: %s\n  data.tar.gz: %s\n", mSHA256, dSHA256, mSHA512, dSHA512)))
		if o.checksumBytes != nil {
			y = o.checksumBytes
		}
		entries = append(entries, struct {
			name string
			body []byte
		}{"checksums.yaml.gz", y})
	}
	for _, n := range o.extraNames {
		entries = append(entries, struct {
			name string
			body []byte
		}{n, []byte("extra")})
	}
	if o.duplicate != "" {
		for _, e := range entries {
			if e.name == o.duplicate {
				entries = append(entries, e)
				break
			}
		}
	}

	var gem bytes.Buffer
	tw := tar.NewWriter(&gem)
	for _, e := range entries {
		skip := false
		for _, om := range o.omit {
			skip = skip || om == e.name
		}
		if skip {
			continue
		}
		if err := tw.WriteHeader(&tar.Header{Name: e.name, Mode: 0o644, Size: int64(len(e.body))}); err != nil {
			t.Fatalf("tar header: %v", err)
		}
		if _, err := tw.Write(e.body); err != nil {
			t.Fatalf("tar write: %v", err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatalf("tar close: %v", err)
	}
	return gem.Bytes()
}
