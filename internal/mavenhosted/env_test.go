package mavenhosted_test

import (
	"bytes"
	"context"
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
	"github.com/kurra-dev/kurra/internal/db"
	"github.com/kurra-dev/kurra/internal/entitlement"
	"github.com/kurra-dev/kurra/internal/mavenhosted"
	"github.com/kurra-dev/kurra/internal/mavenpackage"
	mavenpackagepg "github.com/kurra-dev/kurra/internal/mavenpackage/postgres"
	orgpg "github.com/kurra-dev/kurra/internal/org/postgres"
	"github.com/kurra-dev/kurra/internal/ratelimit"
	"github.com/kurra-dev/kurra/internal/rbac"
	rbacpg "github.com/kurra-dev/kurra/internal/rbac/postgres"
	"github.com/kurra-dev/kurra/internal/rbac/rbactest"
	"github.com/kurra-dev/kurra/internal/registries"
	registriespg "github.com/kurra-dev/kurra/internal/registries/postgres"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/registry/maven"
	reservationspg "github.com/kurra-dev/kurra/internal/reservations/postgres"
	"github.com/kurra-dev/kurra/internal/reservations/reservationstest"
	"github.com/kurra-dev/kurra/internal/signingkeys"
	"github.com/kurra-dev/kurra/internal/storage/memstore"
	"github.com/kurra-dev/kurra/internal/storage/storagetest"
	"github.com/kurra-dev/kurra/internal/tenancy"
	tenancypg "github.com/kurra-dev/kurra/internal/tenancy/postgres"
	"github.com/kurra-dev/kurra/internal/tombstones"
	tombstonespg "github.com/kurra-dev/kurra/internal/tombstones/postgres"
	"github.com/kurra-dev/kurra/internal/usage"
)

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

// fakeSigningKeys is the signingkeys.Store the handler reads.
type fakeSigningKeys struct {
	signingkeys.Store
	mu   sync.Mutex
	keys map[string][]signingkeys.Key // by registry id
}

func (f *fakeSigningKeys) add(registryID string, key signingkeys.Key) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.keys == nil {
		f.keys = map[string][]signingkeys.Key{}
	}
	f.keys[registryID] = append(f.keys[registryID], key)
}

func (f *fakeSigningKeys) List(_ context.Context, _, registryID string) ([]signingkeys.Key, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]signingkeys.Key(nil), f.keys[registryID]...), nil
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
		r.ID = fmt.Sprintf("00000000-0000-0000-0000-%012d", len(f.rows)+100)
	}
	r.Ecosystem = registries.Maven
	r.Addressing = registries.AddressingPath
	r.State = registries.StateActive
	r.RetentionDays = 30
	if r.Kind == registries.KindHosted && r.StrictMode == nil {
		// Strict mode is off unless a test turns it on, so the deploy tests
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
	hostedSlug  = "main"
	secondSlug  = "second"
	mirrorSlug  = "maven-central"
	tokenA      = "kurra_test"   // a publisher in tenant t1: one pipeline
	tokenB      = "kurra_pipe_b" // another publisher in t1: a second pipeline
	tokenOther  = "kurra_other"  // a publisher in tenant t2
	tokenReader = "kurra_read"   // a reader in tenant t1
	tokenAdmin  = "kurra_admin"  // an administrator of tenant t1
	// tokenDeleter holds maven:pull and maven:delete in tenant t1, not
	// maven:publish or registries:admin. newEnv only.
	tokenDeleter = "kurra_deleter"
	publicBase   = "https://kurra.example.com"
)

// env is the router wiring of the hosted Maven tests: tenant t1 with a hosted
// registry (hostedSlug), a second one (secondSlug) and a mirror (mirrorSlug)
// whose upstream counts the requests it gets.
type env struct {
	deps     api.Deps
	handler  *mavenhosted.Handler
	packages mavenpackage.Store
	fake     *fakeStore // nil with a Postgres store
	regs     *fakeRegistries
	blobs    *memstore.Store
	ent      *fakeEntitlement
	keys     *fakeSigningKeys
	gateway  *cache.Gateway
	// upstreamHits counts the requests that reached the fake repo1.maven.org.
	upstreamHits atomic.Int64
	// upstreamOverride, when set, answers the fake repo1.maven.org instead of
	// its built-in handler (enableNamespace sets it).
	upstreamOverride atomic.Pointer[http.Handler]
	// upstream is the controllable upstream enableNamespace installs, and
	// namespace its wiring.
	upstream  *fakeUpstream
	namespace *namespaceWiring
	// tenant, hosted and second are the tenant and the two hosted registries
	// the requests of the tests address (the Postgres env uses real ids).
	tenant, hosted, second string
	mirror                 string
	// newHosted creates another hosted registry of the tenant.
	newHosted func(slug string, settings map[string]any) registries.Registry
	// tombstone records a permanent tombstone for a release of the hosted
	// registry, as a removal does.
	tombstone func(groupID, artifactID, version string)
	// removeRegistry soft-removes the hosted registry.
	removeRegistry func()
	// ageRemovals moves the removal time of the removed versions of an
	// artifact back by d, to pass a retention period.
	ageRemovals func(groupID, artifactID string, d time.Duration)
	// ageClaims moves the claim time of every pending file of the hosted
	// registry back by d, as if the deploys had stalled that long.
	ageClaims func(d time.Duration)
	// database is set by newPostgresEnv only.
	database *bun.DB
}

func newEnv(t *testing.T) *env {
	t.Helper()
	e := &env{blobs: memstore.New(), regs: &fakeRegistries{}, ent: &fakeEntitlement{}, keys: &fakeSigningKeys{}, tenant: "t1"}
	e.ent.licensed.Store(true)
	e.fake = newFakeStore()
	e.packages = e.fake
	e.tombstone = func(g, a, v string) { e.fake.tombstone(e.tenant, e.hosted, g, a, v) }
	e.removeRegistry = func() { e.regs.remove(e.hosted) }
	e.ageRemovals = func(g, a string, d time.Duration) { e.fake.backdateRemovals(e.tenant, e.hosted, g, a, d) }
	e.ageClaims = func(d time.Duration) { e.fake.backdateClaims(e.tenant, e.hosted, d) }

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		e.upstreamHits.Add(1)
		if h := e.upstreamOverride.Load(); h != nil {
			(*h).ServeHTTP(w, r)
			return
		}
		switch {
		case strings.HasSuffix(r.URL.Path, "maven-metadata.xml"):
			w.Header().Set("Content-Type", "application/xml")
			_, _ = w.Write([]byte("<metadata><groupId>org.public</groupId></metadata>"))
		case strings.HasSuffix(r.URL.Path, ".jar"):
			_, _ = w.Write([]byte("public-jar"))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(upstream.Close)

	reg := registry.NewManager()
	reg.Register(&maven.Adapter{Upstream: upstream.URL, Client: upstream.Client()})
	e.gateway = cache.New(reg, storagetest.Shared{Store: e.blobs})

	e.hosted, e.second, e.mirror = "00000000-0000-0000-0000-00000000a001", "00000000-0000-0000-0000-00000000a002", "00000000-0000-0000-0000-00000000a003"
	e.regs.add(registries.Registry{ID: e.hosted, TenantID: "t1", Kind: registries.KindHosted, Slug: hostedSlug, DisplayName: "main"})
	e.regs.add(registries.Registry{ID: e.second, TenantID: "t1", Kind: registries.KindHosted, Slug: secondSlug, DisplayName: "second"})
	e.regs.add(registries.Registry{ID: e.mirror, TenantID: "t1", Kind: registries.KindMirror, Slug: mirrorSlug, DisplayName: "central", UpstreamURL: upstream.URL})
	e.newHosted = func(slug string, settings map[string]any) registries.Registry {
		return e.regs.add(registries.Registry{TenantID: e.tenant, Kind: registries.KindHosted, Slug: slug, DisplayName: slug, Settings: settings})
	}

	e.handler = &mavenhosted.Handler{
		Store: e.packages, Gateway: e.gateway, Usage: &fakeUsageStore{}, Entitlement: e.ent, SigningKeys: e.keys,
		// Deploying needs a reservation store; the guardrail and the rest of
		// the namespace and trust wiring come with enableNamespace.
		Reservations: &reservationstest.Reservations{Regs: e.regs},
	}
	roles := rbactest.NewStore()
	deleter, err := roles.CreateRole(context.Background(), "t1", "deleter", "", rbactest.Keys(rbac.PermissionMavenPull, rbac.PermissionMavenDelete))
	if err != nil {
		t.Fatalf("CreateRole: %v", err)
	}
	e.deps = api.Deps{
		Registry: reg,
		Gateway:  e.gateway,
		Tokens: &fakeTokenStore{principals: map[string]auth.Principal{
			tokenA:       {TenantID: "t1", OrganizationID: "org1", UserID: "user-a", TokenID: "tok-a", Role: tenancy.RolePublisher, RoleID: string(tenancy.RolePublisher)},
			tokenB:       {TenantID: "t1", OrganizationID: "org1", UserID: "user-b", TokenID: "tok-b", Role: tenancy.RolePublisher, RoleID: string(tenancy.RolePublisher)},
			tokenOther:   {TenantID: "t2", OrganizationID: "org2", UserID: "user-t2", TokenID: "tok-o", Role: tenancy.RolePublisher, RoleID: string(tenancy.RolePublisher)},
			tokenReader:  {TenantID: "t1", OrganizationID: "org1", UserID: "user-reader", TokenID: "tok-r", Role: tenancy.RoleReader, RoleID: string(tenancy.RoleReader)},
			tokenAdmin:   {TenantID: "t1", OrganizationID: "org1", UserID: "user-admin", TokenID: "tok-admin", Role: tenancy.RoleAdmin, RoleID: string(tenancy.RoleAdmin)},
			tokenDeleter: {TenantID: "t1", OrganizationID: "org1", UserID: "user-deleter", TokenID: "tok-d", Role: tenancy.RolePublisher, RoleID: deleter.ID},
		}},
		PermissionResolver:   api.NewPermissionResolver(roles, nil),
		RegistryResolver:     registries.NewResolver(e.regs, registries.WithResolverTTL(0)),
		Registries:           e.regs,
		BaseURL:              publicBase,
		MavenHosted:          e.handler,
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
// unique keys arbitrate concurrent deploys, and a fresh tenant owning two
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
	tenant, err := tenancypg.New(database, rbacpg.New(database)).CreateTenant(ctx, organization.ID, "Acme", "maven-hosted-"+strconv.FormatInt(time.Now().UnixNano(), 36))
	if err != nil {
		t.Fatalf("CreateTenant: %v", err)
	}
	regStore := registriespg.New(database, "")
	off := false
	create := func(kind registries.Kind, slug, upstream string, settings map[string]any) registries.Registry {
		reg := registries.Registry{TenantID: tenant.ID, Ecosystem: registries.Maven, Kind: kind, Slug: slug, DisplayName: slug, UpstreamURL: upstream, Settings: settings}
		if kind == registries.KindHosted {
			reg.StrictMode = &off
		}
		r, err := regStore.Create(ctx, reg)
		if err != nil {
			t.Fatalf("create %s registry %s: %v", kind, slug, err)
		}
		return r
	}
	hostedReg := create(registries.KindHosted, hostedSlug, "", nil)
	secondReg := create(registries.KindHosted, secondSlug, "", nil)

	e := newEnv(t)
	e.deps.Tokens = &fakeTokenStore{principals: map[string]auth.Principal{
		tokenA:      {TenantID: tenant.ID, OrganizationID: organization.ID, UserID: "user-pg-a", TokenID: "tok-a", Role: tenancy.RolePublisher, RoleID: string(tenancy.RolePublisher)},
		tokenB:      {TenantID: tenant.ID, OrganizationID: organization.ID, UserID: "user-pg-b", TokenID: "tok-b", Role: tenancy.RolePublisher, RoleID: string(tenancy.RolePublisher)},
		tokenReader: {TenantID: tenant.ID, OrganizationID: organization.ID, UserID: "user-pg-reader", TokenID: "tok-r", Role: tenancy.RoleReader, RoleID: string(tenancy.RoleReader)},
		tokenAdmin:  {TenantID: tenant.ID, OrganizationID: organization.ID, UserID: "user-pg-admin", TokenID: "tok-admin", Role: tenancy.RoleAdmin, RoleID: string(tenancy.RoleAdmin)},
		// A publisher in a tenant that owns no registries.
		tokenOther: {TenantID: "00000000-0000-0000-0000-0000000000a2", OrganizationID: "org2", UserID: "user-t2", TokenID: "tok-o", Role: tenancy.RolePublisher, RoleID: string(tenancy.RolePublisher)},
	}}
	e.deps.RegistryResolver = registries.NewResolver(regStore, registries.WithResolverTTL(0))
	e.deps.Registries = regStore
	e.database = database
	e.packages = mavenpackagepg.New(database)
	e.fake = nil
	e.handler.Store = e.packages
	e.handler.Reservations = reservationspg.New(database)
	upstreamURL := e.regs.rows[2].UpstreamURL
	mirrorReg := create(registries.KindMirror, mirrorSlug, upstreamURL, nil)
	e.tenant, e.hosted, e.second, e.mirror = tenant.ID, hostedReg.ID, secondReg.ID, mirrorReg.ID
	e.newHosted = func(slug string, settings map[string]any) registries.Registry {
		return create(registries.KindHosted, slug, "", settings)
	}
	e.ageRemovals = func(g, a string, d time.Duration) {
		_, err := database.NewRaw(`UPDATE maven_package_versions SET removed_at = removed_at - make_interval(secs => ?)
			WHERE state = 'removed' AND removed_at IS NOT NULL AND tenant_id = ? AND registry_id = ?
			AND package_id IN (SELECT id FROM maven_packages WHERE group_id = ? AND artifact_id = ?)`,
			d.Seconds(), tenant.ID, hostedReg.ID, g, a).Exec(ctx)
		if err != nil {
			t.Fatalf("age removals: %v", err)
		}
	}
	e.ageClaims = func(d time.Duration) {
		_, err := database.NewRaw(`UPDATE maven_package_files SET claimed_at = claimed_at - make_interval(secs => ?)
			WHERE state = 'pending' AND tenant_id = ? AND registry_id = ?`, d.Seconds(), tenant.ID, hostedReg.ID).Exec(ctx)
		if err != nil {
			t.Fatalf("age claims: %v", err)
		}
	}
	tombs := tombstonespg.New(database)
	e.tombstone = func(g, a, v string) {
		if _, _, err := tombs.Add(ctx, tenant.ID, hostedReg.ID, registries.Maven, g+":"+a, v, tombstones.KindPurged, "test", ""); err != nil {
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

// The coordinates the tests deploy.
const (
	hostedURL = "/maven/" + hostedSlug
	groupID   = "com.acme"
	artifact  = "billing"
	gaDir     = "com/acme/billing/"
)

// filePath is the registry-relative layout path of a file of a version.
func filePath(version, name string) string { return gaDir + version + "/" + name }

// request sends a request authenticated the way Maven does, with the token as
// the Basic password.
func request(router http.Handler, method, path, token string, body []byte, header http.Header) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, bytes.NewReader(body))
	if token != "" {
		req.SetBasicAuth("ci", token)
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

// adminRequest sends an admin-API request, which takes the token as a Bearer
// credential.
func adminRequest(router http.Handler, method, path, token string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, nil)
	req.Header.Set("Authorization", "Bearer "+token)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	return rec
}

func get(router http.Handler, path string) *httptest.ResponseRecorder {
	return request(router, http.MethodGet, path, tokenA, nil, nil)
}

func put(router http.Handler, path, token string, body []byte) *httptest.ResponseRecorder {
	return request(router, http.MethodPut, path, token, body, nil)
}

// mustPut deploys one file as pipeline A to the main hosted registry and
// requires 201.
func mustPut(t *testing.T, router http.Handler, path string, body []byte) {
	t.Helper()
	if rec := put(router, hostedURL+"/"+path, tokenA, body); rec.Code != http.StatusCreated {
		t.Fatalf("PUT %s: status = %d, body = %s", path, rec.Code, rec.Body.String())
	}
}

func requireStatus(t *testing.T, rec *httptest.ResponseRecorder, want int) {
	t.Helper()
	if rec.Code != want {
		t.Fatalf("status = %d, want %d (body: %s)", rec.Code, want, rec.Body.String())
	}
}

// artifactMetadata is the maven-metadata.xml Maven uploads at the artifact
// level after a deploy, listing versions.
func artifactMetadata(versions ...string) []byte {
	var b strings.Builder
	b.WriteString(`<?xml version="1.0" encoding="UTF-8"?><metadata><groupId>` + groupID + `</groupId><artifactId>` + artifact + `</artifactId><versioning>`)
	b.WriteString(`<latest>` + versions[len(versions)-1] + `</latest><release>` + versions[len(versions)-1] + `</release><versions>`)
	for _, v := range versions {
		b.WriteString("<version>" + v + "</version>")
	}
	b.WriteString(`</versions><lastUpdated>20260101000000</lastUpdated></versioning></metadata>`)
	return []byte(b.String())
}

// deployRelease deploys the pom and jar of a release the way mvn does (pom
// first, then the rest, then the metadata) and requires every PUT to succeed.
func deployRelease(t *testing.T, router http.Handler, version string) {
	t.Helper()
	mustPut(t, router, filePath(version, artifact+"-"+version+".pom"), []byte("<project>"+version+"</project>"))
	mustPut(t, router, filePath(version, artifact+"-"+version+".jar"), []byte("jar-"+version))
	mustPut(t, router, gaDir+"maven-metadata.xml", artifactMetadata(version))
}
