package nugethosted_test

import (
	"archive/zip"
	"bytes"
	"context"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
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
	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/db"
	"github.com/kurra-dev/kurra/internal/entitlement"
	"github.com/kurra-dev/kurra/internal/nugethosted"
	"github.com/kurra-dev/kurra/internal/nugetpackage"
	nugetpackagepg "github.com/kurra-dev/kurra/internal/nugetpackage/postgres"
	orgpg "github.com/kurra-dev/kurra/internal/org/postgres"
	"github.com/kurra-dev/kurra/internal/ratelimit"
	"github.com/kurra-dev/kurra/internal/rbac"
	rbacpg "github.com/kurra-dev/kurra/internal/rbac/postgres"
	"github.com/kurra-dev/kurra/internal/rbac/rbactest"
	"github.com/kurra-dev/kurra/internal/registries"
	registriespg "github.com/kurra-dev/kurra/internal/registries/postgres"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/registry/nuget"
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

// fakeStore is an in-memory nugetpackage.Store with the semantics of the real
// one: the three-step push with a pending claim, canonical version keys and
// case-insensitive ids, tombstones.
type fakeStore struct {
	mu       sync.Mutex
	packages map[string]*nugetpackage.Package            // scope+id key
	versions map[string]map[string]*nugetpackage.Version // scope+id key -> version key
	tombs    map[string]bool
}

func newFakeStore() *fakeStore {
	return &fakeStore{
		packages: map[string]*nugetpackage.Package{},
		versions: map[string]map[string]*nugetpackage.Version{},
		tombs:    map[string]bool{},
	}
}

// key scopes a package to its registry; the tenant is part of the key so a
// registry id of another tenant finds nothing, like the real store.
func key(tenantID, registryID, id string) string {
	return tenantID + "/" + registryID + "/" + nugetpackage.IDKey(id)
}

func (f *fakeStore) GetPackage(_ context.Context, tenantID, registryID, id string) (nugetpackage.Package, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	pkg, ok := f.packages[key(tenantID, registryID, id)]
	if !ok {
		return nugetpackage.Package{}, nugetpackage.ErrNotFound
	}
	return *pkg, nil
}

// bump records a change to the package the way the real store does.
func bump(pkg *nugetpackage.Package) {
	pkg.Revision++
	next := time.Now()
	if earliest := pkg.UpdatedAt.Add(time.Second); next.Before(earliest) {
		next = earliest
	}
	pkg.UpdatedAt = next
}

func (f *fakeStore) ListVersions(_ context.Context, tenantID, registryID, id string) (nugetpackage.Package, []nugetpackage.Version, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	k := key(tenantID, registryID, id)
	pkg, ok := f.packages[k]
	if !ok {
		return nugetpackage.Package{}, nil, nugetpackage.ErrNotFound
	}
	var out []nugetpackage.Version
	for _, v := range f.versions[k] {
		if v.State == nugetpackage.StateReady {
			out = append(out, *v)
		}
	}
	if len(out) == 0 {
		return nugetpackage.Package{}, nil, nugetpackage.ErrNotFound
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt.Before(out[j].CreatedAt) })
	return *pkg, out, nil
}

func (f *fakeStore) GetVersion(_ context.Context, tenantID, registryID, id, version string) (nugetpackage.Package, nugetpackage.Version, error) {
	versionKey, err := nugetpackage.ParseVersion(version)
	if err != nil {
		return nugetpackage.Package{}, nugetpackage.Version{}, nugetpackage.ErrNotFound
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	k := key(tenantID, registryID, id)
	if v, ok := f.versions[k][versionKey]; ok && v.State == nugetpackage.StateReady {
		return *f.packages[k], *v, nil
	}
	return nugetpackage.Package{}, nugetpackage.Version{}, nugetpackage.ErrNotFound
}

func (f *fakeStore) Search(_ context.Context, tenantID, registryID, q string) ([]nugetpackage.NamedVersion, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	prefix := tenantID + "/" + registryID + "/"
	words := strings.Fields(strings.ToLower(q))
	var out []nugetpackage.NamedVersion
	for k, pkg := range f.packages {
		if !strings.HasPrefix(k, prefix) {
			continue
		}
		matches := func(word string) bool {
			if strings.Contains(pkg.Key, word) {
				return true
			}
			for _, v := range f.versions[k] {
				if v.State == nugetpackage.StateReady && v.Listed &&
					(strings.Contains(strings.ToLower(v.Metadata.Title), word) || strings.Contains(strings.ToLower(v.Metadata.Tags), word)) {
					return true
				}
			}
			return false
		}
		all := true
		for _, w := range words {
			all = all && matches(w)
		}
		if !all {
			continue
		}
		for _, v := range f.versions[k] {
			if v.State == nugetpackage.StateReady && v.Listed {
				out = append(out, nugetpackage.NamedVersion{Key: pkg.Key, DisplayID: pkg.DisplayID, Version: *v})
			}
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Key != out[j].Key {
			return out[i].Key < out[j].Key
		}
		return out[i].CreatedAt.Before(out[j].CreatedAt)
	})
	return out, nil
}

func (f *fakeStore) PublishVersion(ctx context.Context, tenantID, registryID, id string, v nugetpackage.Version, store func(ctx context.Context) error) (nugetpackage.Package, nugetpackage.Version, error) {
	f.mu.Lock()
	k := key(tenantID, registryID, id)
	if f.tombs[k+"|"+v.VersionKey] {
		f.mu.Unlock()
		return nugetpackage.Package{}, nugetpackage.Version{}, nugetpackage.ErrVersionRemoved
	}
	if prev, ok := f.versions[k][v.VersionKey]; ok {
		state := prev.State
		f.mu.Unlock()
		switch state {
		case nugetpackage.StatePending:
			return nugetpackage.Package{}, nugetpackage.Version{}, nugetpackage.ErrVersionPending
		case nugetpackage.StateReady:
			return nugetpackage.Package{}, nugetpackage.Version{}, nugetpackage.ErrVersionExists
		}
		return nugetpackage.Package{}, nugetpackage.Version{}, nugetpackage.ErrVersionRemoved
	}
	created := false
	pkg, ok := f.packages[k]
	if !ok {
		pkg = &nugetpackage.Package{ID: k, TenantID: tenantID, RegistryID: registryID, Key: nugetpackage.IDKey(id), DisplayID: id, Revision: 1, CreatedAt: time.Now(), UpdatedAt: time.Now()}
		f.packages[k] = pkg
		f.versions[k] = map[string]*nugetpackage.Version{}
		created = true
	}
	claim := v
	claim.ID = fmt.Sprintf("%s|%s", k, v.VersionKey)
	claim.Listed = true
	claim.State, claim.CreatedAt = nugetpackage.StatePending, time.Now()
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
		return nugetpackage.Package{}, nugetpackage.Version{}, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	cur, ok := f.versions[k][v.VersionKey]
	if !ok || cur.State != nugetpackage.StatePending {
		return nugetpackage.Package{}, nugetpackage.Version{}, nugetpackage.ErrClaimLost
	}
	cur.State = nugetpackage.StateReady
	cur.PublishedAt = time.Now()
	bump(pkg)
	return *pkg, *cur, nil
}

func (f *fakeStore) SetListed(_ context.Context, tenantID, registryID, id, version string, listed bool) (nugetpackage.Version, bool, error) {
	return f.updateReady(tenantID, registryID, id, version, func(v *nugetpackage.Version) bool {
		if v.Listed == listed {
			return false
		}
		v.Listed = listed
		return true
	})
}

func (f *fakeStore) SetDeprecation(_ context.Context, tenantID, registryID, id, version string, d *nugetpackage.Deprecation) (nugetpackage.Version, bool, error) {
	return f.updateReady(tenantID, registryID, id, version, func(v *nugetpackage.Version) bool {
		if reflect.DeepEqual(v.Deprecation, d) {
			return false
		}
		v.Deprecation = d
		return true
	})
}

func (f *fakeStore) updateReady(tenantID, registryID, id, version string, apply func(*nugetpackage.Version) bool) (nugetpackage.Version, bool, error) {
	versionKey, err := nugetpackage.ParseVersion(version)
	if err != nil {
		return nugetpackage.Version{}, false, nugetpackage.ErrNotFound
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	k := key(tenantID, registryID, id)
	v, ok := f.versions[k][versionKey]
	if !ok || v.State != nugetpackage.StateReady {
		return nugetpackage.Version{}, false, nugetpackage.ErrNotFound
	}
	changed := apply(v)
	if changed {
		bump(f.packages[k])
	}
	return *v, changed, nil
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

// tombstone records a permanent tombstone for id and version.
func (f *fakeStore) tombstone(tenantID, registryID, id, version string) {
	versionKey, err := nugetpackage.ParseVersion(version)
	if err != nil {
		panic(err)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.tombs[key(tenantID, registryID, id)+"|"+versionKey] = true
}

var _ nugetpackage.Store = (*fakeStore)(nil)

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
	r.Ecosystem = registries.NuGet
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

// The registries and tokens of newEnv.
const (
	hostedID    = "00000000-0000-0000-0000-00000000a001"
	hostedSlug  = "main"
	mirrorID    = "00000000-0000-0000-0000-00000000a003"
	secondID    = "00000000-0000-0000-0000-00000000a002"
	mirrorSlug  = "nuget-org"
	otherSlug   = "second"
	tokenOther  = "kurra_other" // a publisher in tenant t2
	tokenReader = "kurra_read"  // a reader in tenant t1
	tokenAdmin  = "kurra_admin" // an administrator of tenant t1
	// tokenDeleter holds nuget:pull and nuget:delete in tenant t1, not
	// nuget:publish or registries:admin. newEnv only.
	tokenDeleter = "kurra_deleter"
	publicBase   = "https://kurra.example.com"
)

// env is the router wiring of the hosted NuGet tests: tenant t1 with a hosted
// registry (hostedSlug), a second one (otherSlug) and a mirror registry
// (mirrorSlug) whose upstream counts the requests it gets.
type env struct {
	deps     api.Deps
	handler  *nugethosted.Handler
	packages nugetpackage.Store
	fake     *fakeStore // nil with a Postgres store
	regs     *fakeRegistries
	blobs    *memstore.Store
	ent      *fakeEntitlement
	gov      *recordingGovernance
	gateway  *cache.Gateway
	// upstreamHits counts the requests that reached the fake nuget.org.
	upstreamHits atomic.Int64
	// upstream is the fake nuget.org the mirror points at.
	upstream *fakeUpstream
	// namespace is set by enableNamespace.
	namespace *namespaceWiring
	// upstreamIndexURL is the service index of the fake nuget.org, the
	// upstream_url of the mirror registries.
	upstreamIndexURL string
	// tenant, hosted and second are the tenant and the two hosted registries
	// the requests of the tests address (the Postgres env uses real ids).
	tenant, hosted, second string
	// mirror is the id of the tenant's mirror registry.
	mirror string
	// tombstone records a permanent tombstone for a version of the hosted
	// registry, as a removal does.
	tombstone func(id, version string)
	// removeRegistry soft-removes the hosted registry.
	removeRegistry func()
	// ageRemovals moves the removal time of a package's removed versions back
	// by d, to pass a retention period.
	ageRemovals func(id string, d time.Duration)
	// database is set by newPostgresEnv only.
	database *bun.DB
}

func newEnv(t *testing.T) *env {
	t.Helper()
	e := &env{blobs: memstore.New(), regs: &fakeRegistries{}, ent: &fakeEntitlement{}, tenant: "t1", hosted: hostedID, second: secondID, mirror: mirrorID}
	e.ent.licensed.Store(true)
	e.fake = newFakeStore()
	e.packages = e.fake
	e.tombstone = func(id, version string) { e.fake.tombstone(e.tenant, e.hosted, id, version) }
	e.removeRegistry = func() { e.regs.remove(e.hosted) }
	e.ageRemovals = func(id string, d time.Duration) { e.fake.backdateRemovals(e.tenant, e.hosted, id, d) }

	e.upstream = newFakeUpstream(t, &e.upstreamHits)
	upstream := e.upstream.Server

	reg := registry.NewManager()
	reg.Register(&nuget.Adapter{Upstream: upstream.URL, IndexUpstream: upstream.URL + "/v3/index.json", Client: upstream.Client()})
	e.gateway = cache.New(reg, storagetest.Shared{Store: e.blobs})

	e.regs.add(registries.Registry{ID: hostedID, TenantID: "t1", Kind: registries.KindHosted, Slug: hostedSlug, DisplayName: "main"})
	e.regs.add(registries.Registry{ID: secondID, TenantID: "t1", Kind: registries.KindHosted, Slug: otherSlug, DisplayName: "second"})
	e.upstreamIndexURL = upstream.URL + "/v3/index.json"
	e.regs.add(registries.Registry{ID: mirrorID, TenantID: "t1", Kind: registries.KindMirror, Slug: mirrorSlug, DisplayName: "nuget", UpstreamURL: e.upstreamIndexURL})

	e.gov = &recordingGovernance{}
	e.handler = &nugethosted.Handler{
		Store: e.packages, Gateway: e.gateway, Usage: &fakeUsageStore{}, Governance: e.gov, Entitlement: e.ent,
		// Pushing needs a reservation store; the guardrail and the rest of
		// the namespace and trust wiring come with enableNamespace.
		Reservations: &reservationstest.Reservations{Regs: e.regs},
	}
	roles := rbactest.NewStore()
	deleter, err := roles.CreateRole(context.Background(), "t1", "deleter", "", rbactest.Keys(rbac.PermissionNuGetPull, rbac.PermissionNuGetDelete))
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
		NuGetHosted:          e.handler,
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
	tenant, err := tenancypg.New(database, rbacpg.New(database)).CreateTenant(ctx, organization.ID, "Acme", "nuget-hosted-"+strconv.FormatInt(time.Now().UnixNano(), 36))
	if err != nil {
		t.Fatalf("CreateTenant: %v", err)
	}
	regStore := registriespg.New(database, "")
	off := false
	create := func(kind registries.Kind, slug, upstream string) registries.Registry {
		reg := registries.Registry{TenantID: tenant.ID, Ecosystem: registries.NuGet, Kind: kind, Slug: slug, DisplayName: slug, UpstreamURL: upstream}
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
	e.ageRemovals = func(id string, d time.Duration) {
		_, err := database.NewRaw(`UPDATE nuget_package_versions SET removed_at = removed_at - make_interval(secs => ?)
			WHERE state = 'removed' AND removed_at IS NOT NULL AND tenant_id = ? AND registry_id = ?
			AND package_id IN (SELECT id FROM nuget_packages WHERE package_key = ?)`,
			d.Seconds(), tenant.ID, hostedReg.ID, nugetpackage.IDKey(id)).Exec(ctx)
		if err != nil {
			t.Fatalf("age removals: %v", err)
		}
	}
	e.packages = nugetpackagepg.New(database)
	e.fake = nil
	e.handler.Store = e.packages
	e.handler.Reservations = reservationspg.New(database)
	// A mirror registry of the new tenant for the routes that dispatch on it.
	mirrorReg := create(registries.KindMirror, mirrorSlug, e.upstreamIndexURL)
	e.tenant, e.hosted, e.second, e.mirror = tenant.ID, hostedReg.ID, secondReg.ID, mirrorReg.ID
	tombs := tombstonespg.New(database)
	e.tombstone = func(id, version string) {
		if _, _, err := tombs.Add(ctx, tenant.ID, hostedReg.ID, registries.NuGet, id, version, tombstones.KindPurged, "test", ""); err != nil {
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
const hostedURL = "/nuget/" + hostedSlug

// request sends a request with the publisher token as a Bearer credential, the
// way a script does; body may be nil.
func request(router http.Handler, method, path, token string, body []byte, header http.Header) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, bytes.NewReader(body))
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	for k, vs := range header {
		for _, v := range vs {
			req.Header.Set(k, v)
		}
	}
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	return rec
}

func get(router http.Handler, path string) *httptest.ResponseRecorder {
	return request(router, http.MethodGet, path, "kurra_test", nil, nil)
}

// multipartBody wraps nupkg as NuGet.Client sends it: one part named
// "package".
func multipartBody(t *testing.T, name string, nupkg []byte) ([]byte, string) {
	t.Helper()
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	part, err := mw.CreateFormFile(name, "package.nupkg")
	if err != nil {
		t.Fatalf("create form file: %v", err)
	}
	if _, err := part.Write(nupkg); err != nil {
		t.Fatalf("write form file: %v", err)
	}
	if err := mw.Close(); err != nil {
		t.Fatalf("close multipart writer: %v", err)
	}
	return body.Bytes(), mw.FormDataContentType()
}

// newPush builds a push request to the registry at prefix, the way
// `dotnet nuget push -k` sends it: X-NuGet-ApiKey and a trailing slash.
func newPush(t *testing.T, prefix, token string, nupkg []byte) *http.Request {
	t.Helper()
	body, ct := multipartBody(t, "package", nupkg)
	req := httptest.NewRequest(http.MethodPut, prefix+"/v3/push/", bytes.NewReader(body))
	req.Header.Set("Content-Type", ct)
	req.Header.Set("X-NuGet-ApiKey", token)
	return req
}

func push(router http.Handler, prefix string, nupkg []byte, t *testing.T) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, newPush(t, prefix, "kurra_test", nupkg))
	return rec
}

// mustPush pushes to the main hosted registry and requires 201.
func mustPush(t *testing.T, router http.Handler, nupkg []byte) {
	t.Helper()
	if rec := push(router, hostedURL, nupkg, t); rec.Code != http.StatusCreated {
		t.Fatalf("push: status = %d, body = %s", rec.Code, rec.Body.String())
	}
}

func requireStatus(t *testing.T, rec *httptest.ResponseRecorder, want int) {
	t.Helper()
	if rec.Code != want {
		t.Fatalf("status = %d, want %d (body: %s)", rec.Code, want, rec.Body.String())
	}
}

// pkgOpts describes a package for buildNupkg; zero fields take defaults.
type pkgOpts struct {
	id, version string
	description string
	authors     string
	title, tags string
	// deps are dependency groups as raw nuspec XML inside <dependencies>.
	deps string
	// packageTypes is raw XML inside <packageTypes>.
	packageTypes string
	// raw replaces the whole nuspec file.
	raw string
	// nuspecName is the entry name of the nuspec (default id + ".nuspec").
	nuspecName string
	// omitNuspec leaves the nuspec out; extraNuspec adds a second one.
	omitNuspec, extraNuspec bool
	// omit leaves out these metadata elements.
	omitAuthors, omitDescription bool
}

func (o pkgOpts) withDefaults() pkgOpts {
	if o.id == "" {
		o.id = "Acme.Widgets"
	}
	if o.version == "" {
		o.version = "1.0.0"
	}
	if o.description == "" {
		o.description = "A test package"
	}
	if o.authors == "" {
		o.authors = "Acme"
	}
	if o.nuspecName == "" {
		o.nuspecName = o.id + ".nuspec"
	}
	return o
}

func nuspecXML(o pkgOpts) string {
	if o.raw != "" {
		return o.raw
	}
	var b strings.Builder
	b.WriteString(`<?xml version="1.0"?>` + "\n" + `<package xmlns="http://schemas.microsoft.com/packaging/2013/05/nuspec.xsd">` + "\n  <metadata>\n")
	b.WriteString("    <id>" + o.id + "</id>\n    <version>" + o.version + "</version>\n")
	if !o.omitAuthors {
		b.WriteString("    <authors>" + o.authors + "</authors>\n")
	}
	if !o.omitDescription {
		b.WriteString("    <description>" + o.description + "</description>\n")
	}
	if o.title != "" {
		b.WriteString("    <title>" + o.title + "</title>\n")
	}
	if o.tags != "" {
		b.WriteString("    <tags>" + o.tags + "</tags>\n")
	}
	if o.packageTypes != "" {
		b.WriteString("    <packageTypes>" + o.packageTypes + "</packageTypes>\n")
	}
	if o.deps != "" {
		b.WriteString("    <dependencies>" + o.deps + "</dependencies>\n")
	}
	b.WriteString("  </metadata>\n</package>")
	return b.String()
}

// buildNupkg builds a real .nupkg: a zip with the nuspec at its root and a
// placeholder lib file.
func buildNupkg(t *testing.T, o pkgOpts) []byte {
	t.Helper()
	o = o.withDefaults()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	add := func(name, body string) {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatalf("create %s: %v", name, err)
		}
		if _, err := w.Write([]byte(body)); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
	}
	if !o.omitNuspec {
		add(o.nuspecName, nuspecXML(o))
	}
	if o.extraNuspec {
		add("Other.nuspec", nuspecXML(o))
	}
	add("lib/net8.0/_._", "")
	if err := zw.Close(); err != nil {
		t.Fatalf("close zip: %v", err)
	}
	return buf.Bytes()
}

// simple builds a package with just an id and version.
func simple(t *testing.T, id, version string) []byte {
	t.Helper()
	return buildNupkg(t, pkgOpts{id: id, version: version})
}
