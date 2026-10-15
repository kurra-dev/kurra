package composerhosted_test

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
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
	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/composerhosted"
	"github.com/kurra-dev/kurra/internal/composerpackage"
	composerpackagepg "github.com/kurra-dev/kurra/internal/composerpackage/postgres"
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

// fakeStore is an in-memory composerpackage.Store with the semantics of the
// real one: the three-step upload with a pending claim, normalized version
// keys and tombstones.
type fakeStore struct {
	mu       sync.Mutex
	packages map[string]*composerpackage.Package // scope+name key
	// versions holds every upload of a package in any state, in the order
	// they were claimed.
	versions map[string][]*composerpackage.Version
	tombs    map[string]bool
	// clock, when set, is the time the store reads, so a test can move it.
	clock func() time.Time
}

func newFakeStore() *fakeStore {
	return &fakeStore{
		packages: map[string]*composerpackage.Package{},
		versions: map[string][]*composerpackage.Version{},
		tombs:    map[string]bool{},
	}
}

func (f *fakeStore) now() time.Time {
	if f.clock != nil {
		return f.clock()
	}
	return time.Now()
}

// bump records a change to the package the way the real store does: the
// revision increases and updated_at moves forward by at least a second.
func (f *fakeStore) bump(p *composerpackage.Package) {
	p.Revision++
	next := f.now()
	if min := p.UpdatedAt.Add(time.Second); next.Before(min) {
		next = min
	}
	p.UpdatedAt = next
}

// key scopes a package to its registry; the tenant is part of the key so a
// registry id of another tenant finds nothing, like the real store.
func key(tenantID, registryID, vendor, name string) string {
	return tenantID + "/" + registryID + "/" + vendor + "/" + name
}

func (f *fakeStore) GetPackage(_ context.Context, tenantID, registryID, vendor, name string) (composerpackage.Package, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	p, ok := f.packages[key(tenantID, registryID, vendor, name)]
	if !ok {
		return composerpackage.Package{}, composerpackage.ErrNotFound
	}
	return *p, nil
}

func (f *fakeStore) HostedNames(_ context.Context, tenantID string, names []string) (map[string]bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := map[string]bool{}
	for _, p := range f.packages {
		if p.TenantID != tenantID {
			continue
		}
		for _, n := range names {
			if strings.EqualFold(n, p.Vendor+"/"+p.Name) {
				out[n] = true
			}
		}
	}
	return out, nil
}

func (f *fakeStore) ListVersions(_ context.Context, tenantID, registryID, vendor, name string) (composerpackage.Package, []composerpackage.Version, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	k := key(tenantID, registryID, vendor, name)
	pkg, ok := f.packages[k]
	if !ok {
		return composerpackage.Package{}, nil, composerpackage.ErrNotFound
	}
	var out []composerpackage.Version
	known := false
	for _, v := range f.versions[k] {
		if v.State != composerpackage.StatePending {
			known = true
		}
		if v.State == composerpackage.StateReady {
			out = append(out, *v)
		}
	}
	if !known {
		return composerpackage.Package{}, nil, composerpackage.ErrNotFound
	}
	for i := 1; i < len(out); i++ {
		for j := i; j > 0 && out[j].PublishedAt.Before(out[j-1].PublishedAt); j-- {
			out[j], out[j-1] = out[j-1], out[j]
		}
	}
	return *pkg, out, nil
}

func (f *fakeStore) GetVersion(_ context.Context, tenantID, registryID, vendor, name, version string) (composerpackage.Version, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, v := range f.versions[key(tenantID, registryID, vendor, name)] {
		if v.Version == version && v.State == composerpackage.StateReady {
			return *v, nil
		}
	}
	return composerpackage.Version{}, composerpackage.ErrNotFound
}

func (f *fakeStore) GetVersionByReference(_ context.Context, tenantID, registryID, vendor, name, version, reference string) (composerpackage.Version, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var best *composerpackage.Version
	for _, v := range f.versions[key(tenantID, registryID, vendor, name)] {
		if v.Version != version || v.Reference() != reference ||
			(v.State != composerpackage.StateReady && v.State != composerpackage.StateSuperseded) {
			continue
		}
		if best == nil || v.State == composerpackage.StateReady {
			best = v
		}
	}
	if best == nil {
		return composerpackage.Version{}, composerpackage.ErrNotFound
	}
	return *best, nil
}

func (f *fakeStore) ListNames(_ context.Context, tenantID, registryID string) ([]string, time.Time, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var names []string
	var modified time.Time
	for k, p := range f.packages {
		if p.TenantID != tenantID || p.RegistryID != registryID {
			continue
		}
		for _, v := range f.versions[k] {
			if v.State != composerpackage.StatePending {
				names = append(names, p.Vendor+"/"+p.Name)
				if p.UpdatedAt.After(modified) {
					modified = p.UpdatedAt
				}
				break
			}
		}
	}
	sort.Strings(names)
	return names, modified, nil
}

func (f *fakeStore) SetAbandoned(_ context.Context, tenantID, registryID, vendor, name string, abandoned bool, replacement string) (composerpackage.Package, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	p, ok := f.packages[key(tenantID, registryID, vendor, name)]
	if !ok {
		return composerpackage.Package{}, false, composerpackage.ErrNotFound
	}
	if !abandoned {
		replacement = ""
	}
	if p.Abandoned == abandoned && p.Replacement == replacement {
		return *p, false, nil
	}
	p.Abandoned, p.Replacement = abandoned, replacement
	f.bump(p)
	return *p, true, nil
}

// setRemovedAt moves the time a superseded upload of version was replaced, to
// age it past or inside the retention window.
func (f *fakeStore) setRemovedAt(tenantID, registryID, vendor, name, version string, at time.Time) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, v := range f.versions[key(tenantID, registryID, vendor, name)] {
		if v.Version == version && v.State == composerpackage.StateSuperseded {
			t := at
			v.RemovedAt = &t
		}
	}
}

func (f *fakeStore) PublishVersion(ctx context.Context, tenantID, registryID, vendor, name string, v composerpackage.Version, store func(ctx context.Context) error) (composerpackage.Package, composerpackage.Version, error) {
	f.mu.Lock()
	k := key(tenantID, registryID, vendor, name)
	if !v.Dev && f.tombs[k+"|"+v.VersionKey] {
		f.mu.Unlock()
		return composerpackage.Package{}, composerpackage.Version{}, composerpackage.ErrVersionRemoved
	}
	for _, prev := range f.versions[k] {
		if prev.VersionKey != v.VersionKey || prev.Dev != v.Dev {
			continue
		}
		// A dev version conflicts only with another pending upload of it.
		if v.Dev && prev.State != composerpackage.StatePending {
			continue
		}
		state := prev.State
		f.mu.Unlock()
		switch state {
		case composerpackage.StatePending:
			return composerpackage.Package{}, composerpackage.Version{}, composerpackage.ErrVersionPending
		case composerpackage.StateReady:
			return composerpackage.Package{}, composerpackage.Version{}, composerpackage.ErrVersionExists
		}
		return composerpackage.Package{}, composerpackage.Version{}, composerpackage.ErrVersionRemoved
	}
	created := false
	pkg, ok := f.packages[k]
	if !ok {
		pkg = &composerpackage.Package{ID: k, TenantID: tenantID, RegistryID: registryID, Vendor: vendor, Name: name, Revision: 1, CreatedAt: f.now(), UpdatedAt: f.now()}
		f.packages[k] = pkg
		created = true
	}
	claim := v
	claim.State, claim.CreatedAt = composerpackage.StatePending, f.now()
	f.versions[k] = append(f.versions[k], &claim)
	f.mu.Unlock()

	if err := store(ctx); err != nil {
		f.mu.Lock()
		f.dropClaim(k, &claim)
		if created && len(f.versions[k]) == 0 {
			delete(f.packages, k)
			delete(f.versions, k)
		}
		f.mu.Unlock()
		return composerpackage.Package{}, composerpackage.Version{}, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if claim.State != composerpackage.StatePending {
		return composerpackage.Package{}, composerpackage.Version{}, composerpackage.ErrClaimLost
	}
	supersedes := ""
	if v.Dev {
		for _, prev := range f.versions[k] {
			if prev != &claim && prev.Dev && prev.VersionKey == v.VersionKey && prev.State == composerpackage.StateReady {
				at := f.now()
				prev.State, prev.RemovedAt = composerpackage.StateSuperseded, &at
				supersedes = prev.ContentDigest
			}
		}
	}
	claim.State, claim.PublishedAt = composerpackage.StateReady, f.now()
	claim.Supersedes = supersedes
	f.bump(pkg)
	return *pkg, claim, nil
}

// dropClaim removes a pending claim from the package's uploads.
func (f *fakeStore) dropClaim(k string, claim *composerpackage.Version) {
	kept := f.versions[k][:0]
	for _, v := range f.versions[k] {
		if v != claim {
			kept = append(kept, v)
		}
	}
	f.versions[k] = kept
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
func (f *fakeStore) tombstone(tenantID, registryID, vendor, name, version string) {
	versionKey, _, err := composerpackage.ParseVersion(version)
	if err != nil {
		panic(err)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.tombs[key(tenantID, registryID, vendor, name)+"|"+versionKey] = true
}

var _ composerpackage.Store = (*fakeStore)(nil)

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
		r.Ecosystem = registries.Composer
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
	mirrorSlug  = "packagist"
	tokenOther  = "kurra_other" // a publisher in tenant t2
	tokenReader = "kurra_read"  // a reader in tenant t1
	tokenAdmin  = "kurra_admin" // an administrator of tenant t1
	// tokenDeleter holds composer:pull and composer:delete in tenant t1, not
	// composer:publish or registries:admin. newEnv only.
	tokenDeleter = "kurra_deleter"
	publicBase   = "https://kurra.example.com"
)

// env is the router wiring of the hosted Composer tests: tenant t1 with a
// hosted registry (hostedSlug), a second one (otherSlug) and a mirror registry
// (mirrorSlug) whose upstream counts the requests it gets.
type env struct {
	deps     api.Deps
	handler  *composerhosted.Handler
	packages composerpackage.Store
	fake     *fakeStore // nil with a Postgres store
	regs     *fakeRegistries
	blobs    *memstore.Store
	ent      *fakeEntitlement
	gateway  *cache.Gateway
	// upstreamHits counts the requests that reached the fake Packagist.
	upstreamHits atomic.Int64
	// upstream is the fake Packagist the mirror points at.
	upstream *fakeUpstream
	// namespace is set by enableNamespace.
	namespace *namespaceWiring
	// tenant, hosted, second and mirror are the tenant and its registries
	// (the Postgres env uses real ids).
	tenant, hosted, second, mirror string
	// tombstone records a permanent tombstone for a version of the hosted
	// registry, as a removal does.
	tombstone func(name, version string)
	// removeRegistry soft-removes the hosted registry.
	removeRegistry func()
	// removeVersion marks every upload of a version of the main hosted
	// registry removed and bumps the package's revision, as an
	// administrator's removal does.
	removeVersion func(name, version string)
	// ageSuperseded sets the time the superseded uploads of a dev version of
	// the main hosted registry were replaced.
	ageSuperseded func(name, version string, at time.Time)
	// ageRemovals moves the removal time of a package's removed uploads back
	// by d, to pass a retention period.
	ageRemovals func(name string, d time.Duration)
	// database is set by newPostgresEnv only.
	database *bun.DB
	// gov records the events the handler reports through the governance seam.
	gov *recorder
}

func newEnv(t *testing.T) *env {
	t.Helper()
	e := &env{blobs: memstore.New(), regs: &fakeRegistries{}, ent: &fakeEntitlement{}, tenant: "t1", hosted: hostedID, second: secondID, mirror: mirrorID}
	e.ent.licensed.Store(true)
	e.fake = newFakeStore()
	e.packages = e.fake
	e.tombstone = func(name, version string) {
		vendor, pkg, _ := strings.Cut(name, "/")
		e.fake.tombstone(e.tenant, e.hosted, vendor, pkg, version)
	}
	e.removeRegistry = func() { e.regs.remove(e.hosted) }
	e.removeVersion = func(name, version string) {
		vendor, pkg, _ := strings.Cut(name, "/")
		e.fake.mu.Lock()
		defer e.fake.mu.Unlock()
		k := key(e.tenant, e.hosted, vendor, pkg)
		for _, v := range e.fake.versions[k] {
			if v.Version == version && v.State != composerpackage.StatePending {
				v.State = composerpackage.StateRemoved
			}
		}
		e.fake.bump(e.fake.packages[k])
	}
	e.ageSuperseded = func(name, version string, at time.Time) {
		vendor, pkg, _ := strings.Cut(name, "/")
		e.fake.setRemovedAt(e.tenant, e.hosted, vendor, pkg, version, at)
	}
	e.ageRemovals = func(name string, d time.Duration) {
		vendor, pkg, _ := strings.Cut(name, "/")
		e.fake.backdateRemovals(e.tenant, e.hosted, vendor, pkg, d)
	}
	e.gov = &recorder{}

	e.upstream = newFakeUpstream(t, &e.upstreamHits)
	upstream := e.upstream.Server

	reg := registry.NewManager()
	e.gateway = cache.New(reg, storagetest.Shared{Store: e.blobs})

	e.regs.add(registries.Registry{ID: hostedID, TenantID: "t1", Kind: registries.KindHosted, Slug: hostedSlug, DisplayName: "corp"})
	e.regs.add(registries.Registry{ID: secondID, TenantID: "t1", Kind: registries.KindHosted, Slug: otherSlug, DisplayName: "second"})
	e.regs.add(registries.Registry{ID: mirrorID, TenantID: "t1", Kind: registries.KindMirror, Slug: mirrorSlug, DisplayName: "packagist", UpstreamURL: upstream.URL})

	e.handler = &composerhosted.Handler{
		Store: e.packages, Gateway: e.gateway, Usage: &fakeUsageStore{}, Governance: e.gov, Entitlement: e.ent, BaseURL: publicBase,
		// Uploading needs a reservation store; the guardrail and the rest of
		// the namespace and trust wiring come with enableNamespace.
		Reservations: &reservationstest.Reservations{Regs: e.regs},
	}
	roles := rbactest.NewStore()
	deleter, err := roles.CreateRole(context.Background(), "t1", "deleter", "", rbactest.Keys(rbac.PermissionComposerPull, rbac.PermissionComposerDelete))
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
		ComposerHosted:       e.handler,
		Usage:                &fakeUsageStore{},
		UpstreamHTTPClient:   upstream.Client(),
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
	tenant, err := tenancypg.New(database, rbacpg.New(database)).CreateTenant(ctx, organization.ID, "Acme", "composer-hosted-"+strconv.FormatInt(time.Now().UnixNano(), 36))
	if err != nil {
		t.Fatalf("CreateTenant: %v", err)
	}
	regStore := registriespg.New(database, "")
	off := false
	create := func(kind registries.Kind, slug, upstream string) registries.Registry {
		reg := registries.Registry{TenantID: tenant.ID, Ecosystem: registries.Composer, Kind: kind, Slug: slug, DisplayName: slug, UpstreamURL: upstream}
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
		vendor, pkg, _ := strings.Cut(name, "/")
		_, err := database.NewRaw(`UPDATE composer_package_versions SET removed_at = removed_at - make_interval(secs => ?)
			WHERE state = 'removed' AND removed_at IS NOT NULL AND tenant_id = ? AND registry_id = ?
			AND package_id IN (SELECT id FROM composer_packages WHERE vendor = ? AND name = ?)`,
			d.Seconds(), tenant.ID, hostedReg.ID, vendor, pkg).Exec(ctx)
		if err != nil {
			t.Fatalf("age removals: %v", err)
		}
	}
	e.packages = composerpackagepg.New(database)
	e.fake = nil
	e.handler.Store = e.packages
	e.handler.Reservations = reservationspg.New(database)
	// A mirror registry of the new tenant, pointed at the fake Packagist.
	mirrorReg := create(registries.KindMirror, mirrorSlug, e.regs.rows[2].UpstreamURL)
	e.tenant, e.hosted, e.second, e.mirror = tenant.ID, hostedReg.ID, secondReg.ID, mirrorReg.ID
	tombs := tombstonespg.New(database)
	e.tombstone = func(name, version string) {
		if _, _, err := tombs.Add(ctx, tenant.ID, hostedReg.ID, registries.Composer, name, version, tombstones.KindPurged, "test", ""); err != nil {
			t.Fatalf("add tombstone: %v", err)
		}
	}
	e.removeRegistry = func() {
		if _, err := regStore.Remove(ctx, tenant.ID, hostedReg.ID); err != nil {
			t.Fatalf("remove registry: %v", err)
		}
	}
	e.removeVersion = func(name, version string) {
		vendor, pkg, _ := strings.Cut(name, "/")
		if _, err := database.ExecContext(ctx, `UPDATE composer_package_versions v SET state = 'removed', removed_at = now()
			FROM composer_packages p WHERE v.package_id = p.id AND p.registry_id = ? AND p.vendor = ? AND p.name = ? AND v.version = ? AND v.state <> 'pending'`,
			hostedReg.ID, vendor, pkg, version); err != nil {
			t.Fatalf("remove version: %v", err)
		}
		if _, err := database.ExecContext(ctx, `UPDATE composer_packages SET revision = revision + 1, updated_at = GREATEST(now(), updated_at + interval '1 second')
			WHERE registry_id = ? AND vendor = ? AND name = ?`, hostedReg.ID, vendor, pkg); err != nil {
			t.Fatalf("bump package: %v", err)
		}
	}
	e.ageSuperseded = func(name, version string, at time.Time) {
		vendor, pkg, _ := strings.Cut(name, "/")
		if _, err := database.ExecContext(ctx, `UPDATE composer_package_versions v SET removed_at = ?
			FROM composer_packages p WHERE v.package_id = p.id AND p.registry_id = ? AND p.vendor = ? AND p.name = ? AND v.version = ? AND v.state = 'superseded'`,
			at, hostedReg.ID, vendor, pkg, version); err != nil {
			t.Fatalf("age superseded: %v", err)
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
	return "/api/v1/tenants/" + e.tenant + "/registries/" + registryID + "/composer-packages"
}

// composerPath is the registry-addressed path of a hosted registry.
func composerPath(slug, rest string) string { return "/composer/" + slug + "/" + rest }

// zipPath is the request path of the dist URL the hosted registry's p2 document
// gives version of name, found in the plain or ~dev document as the version
// belongs.
func (e *env) zipPath(t *testing.T, router http.Handler, name, version string) string {
	t.Helper()
	doc := "p2/" + name + ".json"
	if strings.HasPrefix(version, "dev-") || strings.HasSuffix(version, "-dev") {
		doc = "p2/" + name + "~dev.json"
	}
	rec := get(router, composerPath(hostedSlug, doc), "kurra_test")
	requireStatus(t, rec, http.StatusOK)
	for _, entry := range decodeP2(t, rec.Body.Bytes(), name) {
		if entry["version"] == version {
			dist, _ := entry["dist"].(map[string]any)
			return strings.TrimPrefix(dist["url"].(string), publicBase)
		}
	}
	t.Fatalf("%s has no version %s in %s: %s", name, version, doc, rec.Body.String())
	return ""
}

// noSuchRef is a well-formed reference no upload has.
const noSuchRef = "0000000000000000000000000000000000000000"

// zipSpec describes a package zip; zero fields take defaults.
type zipSpec struct {
	// manifest is written as composer.json when not nil; otherwise one is
	// built from name and extra.
	manifest map[string]any
	name     string
	extra    map[string]any
	// dir wraps every entry in one top-level directory, as a GitHub archive
	// does.
	dir string
	// payload adds a README.md so two zips of one package differ.
	payload string
	// files are further entries.
	files map[string]string
}

// buildZip builds a package zip.
func buildZip(t *testing.T, s zipSpec) []byte {
	t.Helper()
	manifest := s.manifest
	if manifest == nil {
		manifest = map[string]any{"name": s.name, "type": "library"}
		for k, v := range s.extra {
			manifest[k] = v
		}
	}
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	add := func(name, content string) {
		w, err := zw.Create(s.dir + name)
		if err != nil {
			t.Fatalf("create %s: %v", name, err)
		}
		if _, err := w.Write([]byte(content)); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
	}
	raw, err := json.Marshal(manifest)
	if err != nil {
		t.Fatalf("marshal composer.json: %v", err)
	}
	add("composer.json", string(raw))
	if s.payload != "" {
		add("README.md", s.payload)
	}
	for name, content := range s.files {
		add(name, content)
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("close zip: %v", err)
	}
	return buf.Bytes()
}

// buildZipEntries zips exactly the given entries, in name order.
func buildZipEntries(t *testing.T, entries map[string]string) []byte {
	t.Helper()
	names := make([]string, 0, len(entries))
	for name := range entries {
		names = append(names, name)
	}
	sort.Strings(names)
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, name := range names {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatalf("create %s: %v", name, err)
		}
		if _, err := w.Write([]byte(entries[name])); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("close zip: %v", err)
	}
	return buf.Bytes()
}

// incompressible returns n bytes of random data as a string, so a zip holding
// it is about n bytes whatever the compression.
func incompressible(t *testing.T, n int) string {
	t.Helper()
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// pkgZip is a plain package zip for name.
func pkgZip(t *testing.T, name string) []byte { return buildZip(t, zipSpec{name: name}) }

// uploadBody builds the multipart body of an upload; an empty version or nil
// zip leaves that field out.
func uploadBody(t *testing.T, version string, zipBytes []byte) ([]byte, string) {
	t.Helper()
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	if version != "" {
		if err := mw.WriteField("version", version); err != nil {
			t.Fatalf("write version field: %v", err)
		}
	}
	if zipBytes != nil {
		part, err := mw.CreateFormFile("zip", "package.zip")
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

func newUploadRequest(t *testing.T, token, path, version string, zipBytes []byte) *http.Request {
	t.Helper()
	body, contentType := uploadBody(t, version, zipBytes)
	req := httptest.NewRequest(http.MethodPost, path, bytes.NewReader(body))
	req.Header.Set("Content-Type", contentType)
	req.Header.Set("Authorization", "Bearer "+token)
	return req
}

// upload posts a package to the registry with the publisher token.
func (e *env) upload(t *testing.T, router http.Handler, registryID, version string, zipBytes []byte) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, newUploadRequest(t, "kurra_test", e.uploadPath(registryID), version, zipBytes))
	return rec
}

// mustUpload uploads to the main hosted registry and requires 201.
func (e *env) mustUpload(t *testing.T, router http.Handler, version string, zipBytes []byte) {
	t.Helper()
	if rec := e.upload(t, router, e.hosted, version, zipBytes); rec.Code != http.StatusCreated {
		t.Fatalf("upload %s: status = %d, body = %s", version, rec.Code, rec.Body.String())
	}
}

// get sends a repository request authenticated the way Composer does: HTTP
// Basic with the token as the password.
func get(router http.Handler, path, token string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, path, nil)
	if token != "" {
		req.SetBasicAuth("token", token)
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
