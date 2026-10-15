package terraformhosted_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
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
	"github.com/google/uuid"
	"github.com/uptrace/bun"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/db"
	"github.com/kurra-dev/kurra/internal/entitlement"
	orgpg "github.com/kurra-dev/kurra/internal/org/postgres"
	"github.com/kurra-dev/kurra/internal/ratelimit"
	"github.com/kurra-dev/kurra/internal/rbac"
	rbacpg "github.com/kurra-dev/kurra/internal/rbac/postgres"
	"github.com/kurra-dev/kurra/internal/rbac/rbactest"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/registries/hostlistener"
	registriespg "github.com/kurra-dev/kurra/internal/registries/postgres"
	"github.com/kurra-dev/kurra/internal/registry"
	tfregistry "github.com/kurra-dev/kurra/internal/registry/terraform"
	"github.com/kurra-dev/kurra/internal/reservations"
	reservationspg "github.com/kurra-dev/kurra/internal/reservations/postgres"
	"github.com/kurra-dev/kurra/internal/reservations/reservationstest"
	"github.com/kurra-dev/kurra/internal/signingkeys"
	signingkeyspg "github.com/kurra-dev/kurra/internal/signingkeys/postgres"
	"github.com/kurra-dev/kurra/internal/storage/memstore"
	"github.com/kurra-dev/kurra/internal/storage/storagetest"
	"github.com/kurra-dev/kurra/internal/tenancy"
	tenancypg "github.com/kurra-dev/kurra/internal/tenancy/postgres"
	"github.com/kurra-dev/kurra/internal/terraformhosted"
	"github.com/kurra-dev/kurra/internal/terraformpackage"
	terraformpackagepg "github.com/kurra-dev/kurra/internal/terraformpackage/postgres"
	"github.com/kurra-dev/kurra/internal/tombstones"
	tombstonespg "github.com/kurra-dev/kurra/internal/tombstones/postgres"
	"github.com/kurra-dev/kurra/internal/usage"
)

const baseDomain = "registry.test"

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// fakeStore is an in-memory terraformpackage.Store with the semantics of the
// real one: the three-step publish with a pending claim, canonical version
// keys and tombstones.
type fakeStore struct {
	mu       sync.Mutex
	packages map[string]*terraformpackage.Package
	versions map[string]map[string]*terraformpackage.Version // package key -> version key
	tombs    map[string]tombstones.Kind
}

func newFakeStore() *fakeStore {
	return &fakeStore{
		packages: map[string]*terraformpackage.Package{},
		versions: map[string]map[string]*terraformpackage.Version{},
		tombs:    map[string]tombstones.Kind{},
	}
}

// pkgKey scopes a module to its registry; the tenant is part of the key so a
// registry id of another tenant finds nothing, like the real store.
func pkgKey(tenantID, registryID, ns, name, system string) string {
	return strings.Join([]string{tenantID, registryID, ns, name, system}, "/")
}

func (f *fakeStore) ListVersions(_ context.Context, tenantID, registryID, ns, name, system string) (terraformpackage.Package, []terraformpackage.Version, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	k := pkgKey(tenantID, registryID, ns, name, system)
	pkg, ok := f.packages[k]
	if !ok {
		return terraformpackage.Package{}, nil, terraformpackage.ErrNotFound
	}
	var out []terraformpackage.Version
	for _, v := range f.versions[k] {
		if v.State == terraformpackage.StateReady {
			out = append(out, *v)
		}
	}
	if len(out) == 0 {
		return terraformpackage.Package{}, nil, terraformpackage.ErrNotFound
	}
	sort.Slice(out, func(i, j int) bool { return out[i].PublishedAt.Before(out[j].PublishedAt) })
	return *pkg, out, nil
}

func (f *fakeStore) GetVersion(_ context.Context, tenantID, registryID, ns, name, system, versionKey string) (terraformpackage.Version, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if v, ok := f.versions[pkgKey(tenantID, registryID, ns, name, system)][versionKey]; ok && v.State == terraformpackage.StateReady {
		return *v, nil
	}
	return terraformpackage.Version{}, terraformpackage.ErrNotFound
}

func (f *fakeStore) PublishVersion(ctx context.Context, tenantID, registryID, ns, name, system string, v terraformpackage.Version, store func(ctx context.Context) error) (terraformpackage.Package, terraformpackage.Version, error) {
	f.mu.Lock()
	k := pkgKey(tenantID, registryID, ns, name, system)
	if _, tombstoned := f.tombs[k+"|"+v.VersionKey]; tombstoned {
		f.mu.Unlock()
		return terraformpackage.Package{}, terraformpackage.Version{}, terraformpackage.ErrVersionRemoved
	}
	if prev, ok := f.versions[k][v.VersionKey]; ok {
		state := prev.State
		f.mu.Unlock()
		switch state {
		case terraformpackage.StatePending:
			return terraformpackage.Package{}, terraformpackage.Version{}, terraformpackage.ErrVersionPending
		case terraformpackage.StateReady:
			return terraformpackage.Package{}, terraformpackage.Version{}, terraformpackage.ErrVersionExists
		}
		return terraformpackage.Package{}, terraformpackage.Version{}, terraformpackage.ErrVersionRemoved
	}
	created := false
	pkg, ok := f.packages[k]
	if !ok {
		pkg = &terraformpackage.Package{ID: k, TenantID: tenantID, RegistryID: registryID, Namespace: ns, Name: name, System: system, CreatedAt: time.Now()}
		f.packages[k] = pkg
		f.versions[k] = map[string]*terraformpackage.Version{}
		created = true
	}
	claim := v
	claim.State, claim.CreatedAt = terraformpackage.StatePending, time.Now()
	since := claim.CreatedAt
	claim.PendingSince = &since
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
		return terraformpackage.Package{}, terraformpackage.Version{}, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	cur, ok := f.versions[k][v.VersionKey]
	if !ok || cur.State != terraformpackage.StatePending {
		return terraformpackage.Package{}, terraformpackage.Version{}, terraformpackage.ErrClaimLost
	}
	cur.State, cur.PublishedAt = terraformpackage.StateReady, time.Now()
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

func (f *fakeStore) tombstone(tenantID, registryID, ns, name, system, version string) {
	key, err := terraformpackage.VersionKey(version)
	if err != nil {
		panic(err)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.tombs[pkgKey(tenantID, registryID, ns, name, system)+"|"+key] = tombstones.KindPurged
}

var _ terraformpackage.Store = (*fakeStore)(nil)

// fakeProviders is an in-memory terraformpackage.ProviderStore.
type fakeProviders struct {
	mu        sync.Mutex
	providers map[string]*terraformpackage.Provider
	versions  map[string]map[string]*terraformpackage.ProviderVersion
	tombs     map[string]tombstones.Kind
}

func newFakeProviders() *fakeProviders {
	return &fakeProviders{
		providers: map[string]*terraformpackage.Provider{},
		versions:  map[string]map[string]*terraformpackage.ProviderVersion{},
		tombs:     map[string]tombstones.Kind{},
	}
}

func (f *fakeProviders) ListProviderVersions(_ context.Context, tenantID, registryID, ns, typ string) (terraformpackage.Provider, []terraformpackage.ProviderVersion, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	k := pkgKey(tenantID, registryID, ns, typ, "")
	p, ok := f.providers[k]
	if !ok {
		return terraformpackage.Provider{}, nil, terraformpackage.ErrNotFound
	}
	var out []terraformpackage.ProviderVersion
	for _, v := range f.versions[k] {
		if v.State == terraformpackage.StateReady {
			out = append(out, *v)
		}
	}
	if len(out) == 0 {
		return terraformpackage.Provider{}, nil, terraformpackage.ErrNotFound
	}
	sort.Slice(out, func(i, j int) bool { return out[i].PublishedAt.Before(out[j].PublishedAt) })
	return *p, out, nil
}

func (f *fakeProviders) GetProviderVersion(_ context.Context, tenantID, registryID, ns, typ, versionKey string) (terraformpackage.ProviderVersion, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if v, ok := f.versions[pkgKey(tenantID, registryID, ns, typ, "")][versionKey]; ok && v.State == terraformpackage.StateReady {
		return *v, nil
	}
	return terraformpackage.ProviderVersion{}, terraformpackage.ErrNotFound
}

func (f *fakeProviders) PublishProviderVersion(ctx context.Context, tenantID, registryID, ns, typ string, v terraformpackage.ProviderVersion, store func(ctx context.Context) error) (terraformpackage.Provider, terraformpackage.ProviderVersion, error) {
	f.mu.Lock()
	k := pkgKey(tenantID, registryID, ns, typ, "")
	if _, tombstoned := f.tombs[k+"|"+v.VersionKey]; tombstoned {
		f.mu.Unlock()
		return terraformpackage.Provider{}, terraformpackage.ProviderVersion{}, terraformpackage.ErrVersionRemoved
	}
	if prev, ok := f.versions[k][v.VersionKey]; ok {
		state := prev.State
		f.mu.Unlock()
		switch state {
		case terraformpackage.StatePending:
			return terraformpackage.Provider{}, terraformpackage.ProviderVersion{}, terraformpackage.ErrVersionPending
		case terraformpackage.StateReady:
			return terraformpackage.Provider{}, terraformpackage.ProviderVersion{}, terraformpackage.ErrVersionExists
		}
		return terraformpackage.Provider{}, terraformpackage.ProviderVersion{}, terraformpackage.ErrVersionRemoved
	}
	created := false
	p, ok := f.providers[k]
	if !ok {
		p = &terraformpackage.Provider{ID: k, TenantID: tenantID, RegistryID: registryID, Namespace: ns, Type: typ, CreatedAt: time.Now()}
		f.providers[k] = p
		f.versions[k] = map[string]*terraformpackage.ProviderVersion{}
		created = true
	}
	claim := v
	claim.State, claim.CreatedAt = terraformpackage.StatePending, time.Now()
	since := claim.CreatedAt
	claim.PendingSince = &since
	f.versions[k][v.VersionKey] = &claim
	f.mu.Unlock()

	if err := store(ctx); err != nil {
		f.mu.Lock()
		delete(f.versions[k], v.VersionKey)
		if created && len(f.versions[k]) == 0 {
			delete(f.providers, k)
			delete(f.versions, k)
		}
		f.mu.Unlock()
		return terraformpackage.Provider{}, terraformpackage.ProviderVersion{}, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	cur, ok := f.versions[k][v.VersionKey]
	if !ok || cur.State != terraformpackage.StatePending {
		return terraformpackage.Provider{}, terraformpackage.ProviderVersion{}, terraformpackage.ErrClaimLost
	}
	cur.State, cur.PublishedAt = terraformpackage.StateReady, time.Now()
	return *p, *cur, nil
}

func (f *fakeProviders) DeleteRegistryRows(_ context.Context, tenantID, registryID string) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for k := range f.providers {
		if strings.HasPrefix(k, tenantID+"/"+registryID+"/") {
			delete(f.providers, k)
			delete(f.versions, k)
			n++
		}
	}
	return n, nil
}

func (f *fakeProviders) tombstone(tenantID, registryID, ns, typ, version string) {
	key, err := terraformpackage.VersionKey(version)
	if err != nil {
		panic(err)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.tombs[pkgKey(tenantID, registryID, ns, typ, "")+"|"+key] = tombstones.KindPurged
}

var _ terraformpackage.ProviderStore = (*fakeProviders)(nil)

// fakeKeys is an in-memory signingkeys.Store.
type fakeKeys struct {
	mu   sync.Mutex
	keys []signingkeys.Key
}

func (f *fakeKeys) Add(_ context.Context, tenantID, registryID, label, addedBy string, parsed []signingkeys.ParsedKey) ([]signingkeys.Key, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []signingkeys.Key
	for _, p := range parsed {
		k := signingkeys.Key{
			ID: uuid.NewString(), TenantID: tenantID, RegistryID: registryID, KeyType: signingkeys.KeyTypeOpenPGP,
			Label: label, PublicKey: p.PublicKey, Fingerprint: p.Fingerprint, KeyID: p.KeyID, Algorithm: p.Algorithm,
			Bits: p.Bits, CreatedAtKey: p.CreatedAt, ExpiresAtKey: p.ExpiresAt, AddedBy: addedBy, AddedAt: time.Now(),
		}
		f.keys = append(f.keys, k)
		out = append(out, k)
	}
	return out, nil
}

func (f *fakeKeys) List(_ context.Context, tenantID, registryID string) ([]signingkeys.Key, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []signingkeys.Key
	for _, k := range f.keys {
		if k.TenantID == tenantID && k.RegistryID == registryID {
			out = append(out, k)
		}
	}
	return out, nil
}

func (f *fakeKeys) Revoke(_ context.Context, tenantID, registryID, id string) (signingkeys.Key, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for i, k := range f.keys {
		if k.TenantID == tenantID && k.RegistryID == registryID && k.ID == id {
			now := time.Now()
			f.keys[i].RevokedAt = &now
			return f.keys[i], nil
		}
	}
	return signingkeys.Key{}, signingkeys.ErrNotFound
}

var _ signingkeys.Store = (*fakeKeys)(nil)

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

// fakeRegistries is the registries.Store the resolver and the upload routes
// read.
type fakeRegistries struct {
	registries.Store
	mu   sync.Mutex
	rows []registries.Registry
}

func (f *fakeRegistries) add(r registries.Registry) registries.Registry {
	f.mu.Lock()
	defer f.mu.Unlock()
	r.Ecosystem = registries.Terraform
	r.Addressing = registries.AddressingHostname
	r.Hostname = r.Slug + "." + baseDomain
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

func (f *fakeRegistries) FindByHostname(_ context.Context, hostname string) (registries.Registry, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, r := range f.rows {
		if r.Hostname == hostname {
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
// upload routes refuse anything else.
const (
	hostedID    = "00000000-0000-4000-8000-000000000001"
	secondID    = "00000000-0000-4000-8000-000000000002"
	mirrorID    = "00000000-0000-4000-8000-000000000003"
	hostedSlug  = "acme"
	otherSlug   = "second"
	mirrorSlug  = "terraform-public"
	tokenOwner  = "kurra_test"  // a publisher in tenant t1
	tokenOther  = "kurra_other" // a publisher in tenant t2
	tokenReader = "kurra_read"  // a reader in tenant t1
	tokenAdmin  = "kurra_admin" // an administrator of tenant t1

	// tokenOtherAdmin is an administrator of tenant t2, which owns no
	// registries of t1.
	tokenOtherAdmin = "kurra_other_admin"
	// tokenDeleter holds terraform:pull and terraform:delete in tokenAdmin's
	// tenant, not terraform:publish or registries:admin.
	tokenDeleter = "kurra_deleter"
)

// env is the wiring of the hosted Terraform tests: tenant t1 with a hosted
// registry (hostedSlug), a second one (otherSlug) and a mirror registry
// (mirrorSlug) whose upstream counts the requests it gets.
type env struct {
	deps      api.Deps
	handler   *terraformhosted.Handler
	modules   terraformpackage.Store
	providers terraformpackage.ProviderStore
	fake      *fakeStore     // nil with a Postgres store
	fakeProv  *fakeProviders // nil with a Postgres store
	regs      *fakeRegistries
	blobs     *memstore.Store
	ent       *fakeEntitlement
	gateway   *cache.Gateway
	keys      signingkeys.Store
	// reservations is the store strict mode reads.
	reservations reservations.Store
	// namespace is the wiring enableNamespace adds.
	namespace *namespaceWiring
	// upstreamHits counts the requests that reached the fake registry.
	upstreamHits atomic.Int64
	// tenant, organization and the three registries (the Postgres env uses
	// real ids and hostnames).
	tenant, organization   string
	hosted, second, mirror registries.Registry
	removeRegistry         func()
	// ageRemovals moves the removal time of the main hosted registry's
	// removed versions back by d, to pass a retention period.
	ageRemovals func(d time.Duration)
	// backdatePending moves the claim time of the main hosted registry's
	// pending versions back by d, to make them stale.
	backdatePending func(d time.Duration)
	// tombstoneOf returns the kind of the tombstone on a module or provider
	// name and version of the main hosted registry.
	tombstoneOf func(name, version string) (tombstones.Kind, bool)
	// database is set by newPostgresEnv only.
	database          *bun.DB
	tombstoneModule   func(ns, name, system, version string)
	tombstoneProvider func(ns, typ, version string)
	admin, host       http.Handler
}

func newEnv(t *testing.T) *env {
	t.Helper()
	e := &env{blobs: memstore.New(), regs: &fakeRegistries{}, ent: &fakeEntitlement{}, tenant: "t1", organization: "org1"}
	e.ent.licensed.Store(true)
	e.reservations = &reservationstest.Reservations{Regs: e.regs}
	e.fake, e.fakeProv = newFakeStore(), newFakeProviders()
	e.modules, e.providers = e.fake, e.fakeProv
	e.keys = &fakeKeys{}
	e.tombstoneModule = func(ns, name, system, version string) {
		e.fake.tombstone(e.tenant, e.hosted.ID, ns, name, system, version)
	}
	e.tombstoneProvider = func(ns, typ, version string) { e.fakeProv.tombstone(e.tenant, e.hosted.ID, ns, typ, version) }
	e.removeRegistry = func() { e.regs.remove(e.hosted.ID) }
	e.ageRemovals = func(d time.Duration) {
		e.fake.backdateRemovals(e.tenant, e.hosted.ID, d)
		e.fakeProv.backdateRemovals(e.tenant, e.hosted.ID, d)
	}
	e.backdatePending = func(d time.Duration) {
		e.fake.backdatePending(e.tenant, e.hosted.ID, d)
		e.fakeProv.backdatePending(e.tenant, e.hosted.ID, d)
	}
	e.tombstoneOf = func(name, version string) (tombstones.Kind, bool) {
		key, err := terraformpackage.VersionKey(version)
		if err != nil {
			panic(err)
		}
		k, ok := e.fake.tombKind(e.tenant, e.hosted.ID, name, key)
		if !ok {
			k, ok = e.fakeProv.tombKind(e.tenant, e.hosted.ID, name, key)
		}
		return k, ok
	}

	e.hosted = e.regs.add(registries.Registry{ID: hostedID, TenantID: "t1", Kind: registries.KindHosted, Slug: hostedSlug, DisplayName: "acme"})
	e.second = e.regs.add(registries.Registry{ID: secondID, TenantID: "t1", Kind: registries.KindHosted, Slug: otherSlug, DisplayName: "second"})
	e.mirror = e.regs.add(registries.Registry{ID: mirrorID, TenantID: "t1", Kind: registries.KindMirror, Slug: mirrorSlug, DisplayName: "public", UpstreamURL: "https://registry.terraform.io"})
	e.build(t, map[string]auth.Principal{
		tokenOwner:  {TenantID: "t1", OrganizationID: "org1", UserID: "user-t1", Role: tenancy.RolePublisher, RoleID: string(tenancy.RolePublisher)},
		tokenOther:  {TenantID: "t2", OrganizationID: "org2", UserID: "user-t2", Role: tenancy.RolePublisher, RoleID: string(tenancy.RolePublisher)},
		tokenReader: {TenantID: "t1", OrganizationID: "org1", UserID: "user-reader", Role: tenancy.RoleReader, RoleID: string(tenancy.RoleReader)},
		tokenAdmin:  {TenantID: "t1", OrganizationID: "org1", UserID: "user-admin", Role: tenancy.RoleAdmin, RoleID: string(tenancy.RoleAdmin)},

		tokenOtherAdmin: {TenantID: "t2", OrganizationID: "org2", UserID: "user-t2-admin", Role: tenancy.RoleAdmin, RoleID: string(tenancy.RoleAdmin)},
	}, registries.NewResolver(e.regs, registries.WithResolverTTL(0)), e.regs)
	return e
}

// build wires the handler, the admin router and the host handler over the
// env's stores.
func (e *env) build(t *testing.T, principals map[string]auth.Principal, resolver *registries.Resolver, lookup registries.Store) {
	t.Helper()
	// The mirror's handlers use http.DefaultClient. Answering from a fake
	// transport keeps every test off the network and counts the requests that
	// would have gone to an upstream (its discovery document aside).
	previous := http.DefaultClient.Transport
	http.DefaultClient.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		body := `{"modules":[{"versions":[{"version":"1.0.0"}]}]}`
		if r.URL.Path == "/.well-known/terraform.json" {
			body = `{"providers.v1":"/v1/providers/","modules.v1":"/v1/modules/"}`
		} else {
			e.upstreamHits.Add(1)
		}
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": []string{"application/json"}},
			Body:       io.NopCloser(strings.NewReader(body)),
		}, nil
	})
	t.Cleanup(func() { http.DefaultClient.Transport = previous })

	reg := registry.NewManager()
	reg.Register(&tfregistry.Adapter{Client: &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		e.upstreamHits.Add(1)
		return nil, errors.New("no upstream in tests")
	})}})
	e.gateway = cache.New(reg, storagetest.Shared{Store: e.blobs})

	e.handler = &terraformhosted.Handler{
		Store: e.modules, Providers: e.providers, SigningKeys: e.keys,
		Gateway: e.gateway, Usage: &fakeUsageStore{}, Entitlement: e.ent,
		// Uploading needs a reservation store; the rest of the namespace and
		// trust wiring comes with enableNamespace.
		Reservations: e.reservations,
	}
	roles := rbactest.NewStore()
	if admin, ok := principals[tokenAdmin]; ok {
		role, err := roles.CreateRole(context.Background(), admin.TenantID, "deleter", "", rbactest.Keys(rbac.PermissionTerraformPull, rbac.PermissionTerraformDelete))
		if err != nil {
			t.Fatalf("CreateRole: %v", err)
		}
		deleter := admin
		deleter.UserID, deleter.Role, deleter.RoleID = "user-deleter", tenancy.RolePublisher, role.ID
		principals[tokenDeleter] = deleter
	}
	e.deps = api.Deps{
		Registry:             reg,
		Gateway:              e.gateway,
		Tokens:               &fakeTokenStore{principals: principals},
		PermissionResolver:   api.NewPermissionResolver(roles, nil),
		RegistryResolver:     resolver,
		Registries:           lookup,
		BaseURL:              "https://console.example.com",
		TerraformHosted:      e.handler,
		Usage:                &fakeUsageStore{},
		RateLimitTokens:      ratelimit.NewTokenBucket(),
		RateLimitConcurrency: ratelimit.NewConcurrencyLimiter(),
	}
	e.deps.ExtendRoutes = func(_ *gin.Engine, admin *gin.RouterGroup, d api.Deps) {
		e.handler.RegisterRoutes(admin, d.Registries)
	}
	e.admin = api.NewRouter(e.deps)
	parsed, err := registries.ParseBaseDomain(baseDomain)
	if err != nil {
		t.Fatal(err)
	}
	e.host = hostlistener.NewHandler(hostlistener.Config{
		BaseDomain: parsed, Resolver: resolver,
		Factories: map[string]hostlistener.HandlerFactory{
			registries.Terraform: func(hostlistener.Env) http.Handler { return api.NewTerraformHostHandler(e.deps) },
		},
	})
}

// newPostgresEnv is newEnv with the real Postgres stores, so the database's
// unique keys arbitrate concurrent uploads, and a fresh tenant owning two
// hosted registries and a mirror whose hostnames the resolver finds.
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
	suffix := strconv.FormatInt(time.Now().UnixNano(), 36)
	tenant, err := tenancypg.New(database, rbacpg.New(database)).CreateTenant(ctx, organization.ID, "Acme", "tf-hosted-"+suffix)
	if err != nil {
		t.Fatalf("CreateTenant: %v", err)
	}
	parsed, err := registries.ParseBaseDomain(baseDomain)
	if err != nil {
		t.Fatal(err)
	}
	regStore := registriespg.New(database, parsed)
	off := false
	create := func(kind registries.Kind, slug string) registries.Registry {
		reg := registries.Registry{TenantID: tenant.ID, Ecosystem: registries.Terraform, Kind: kind, Slug: slug, DisplayName: slug, UpstreamURL: map[bool]string{true: "https://registry.terraform.io"}[kind == registries.KindMirror]}
		if kind == registries.KindHosted {
			reg.StrictMode = &off
		}
		r, err := regStore.Create(ctx, reg)
		if err != nil {
			t.Fatalf("create %s registry %s: %v", kind, slug, err)
		}
		return r
	}

	e := &env{blobs: memstore.New(), regs: &fakeRegistries{}, ent: &fakeEntitlement{}, tenant: tenant.ID, organization: organization.ID}
	e.ent.licensed.Store(true)
	e.reservations = reservationspg.New(database)
	pg := terraformpackagepg.New(database)
	e.modules, e.providers = pg, terraformpackagepg.NewProviders(database)
	keyStore := signingkeyspg.New(database)
	e.keys = keyStore
	e.hosted = create(registries.KindHosted, "tfh-"+suffix)
	e.second = create(registries.KindHosted, "tfs-"+suffix)
	e.mirror = create(registries.KindMirror, "tfm-"+suffix)
	tombs := tombstonespg.New(database)
	e.tombstoneModule = func(ns, name, system, version string) {
		if _, _, err := tombs.Add(ctx, tenant.ID, e.hosted.ID, registries.Terraform, terraformpackage.ModuleName(ns, name, system), terraformpackage.DisplayVersion(version), tombstones.KindPurged, "test", ""); err != nil {
			t.Fatalf("add tombstone: %v", err)
		}
	}
	e.tombstoneProvider = func(ns, typ, version string) {
		if _, _, err := tombs.Add(ctx, tenant.ID, e.hosted.ID, registries.Terraform, terraformpackage.ProviderName(ns, typ), terraformpackage.DisplayVersion(version), tombstones.KindPurged, "test", ""); err != nil {
			t.Fatalf("add tombstone: %v", err)
		}
	}
	e.database = database
	e.ageRemovals = func(d time.Duration) {
		for _, table := range []string{"terraform_module_package_versions", "terraform_provider_versions"} {
			if _, err := database.NewRaw(`UPDATE `+table+` SET removed_at = removed_at - make_interval(secs => ?)
				WHERE state = 'removed' AND removed_at IS NOT NULL AND tenant_id = ? AND registry_id = ?`,
				d.Seconds(), tenant.ID, e.hosted.ID).Exec(ctx); err != nil {
				t.Fatalf("age removals: %v", err)
			}
		}
	}
	e.backdatePending = func(d time.Duration) {
		for _, table := range []string{"terraform_module_package_versions", "terraform_provider_versions"} {
			if _, err := database.NewRaw(`UPDATE `+table+` SET pending_since = pending_since - make_interval(secs => ?)
				WHERE state = 'pending' AND tenant_id = ? AND registry_id = ?`,
				d.Seconds(), tenant.ID, e.hosted.ID).Exec(ctx); err != nil {
				t.Fatalf("age pending claims: %v", err)
			}
		}
	}
	e.tombstoneOf = func(name, version string) (tombstones.Kind, bool) {
		page, err := tombs.List(ctx, tenant.ID, e.hosted.ID, tombstones.Filter{Name: name})
		if err != nil {
			t.Fatalf("list tombstones: %v", err)
		}
		key, err := terraformpackage.VersionKey(version)
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range page.Records {
			if r.VersionKey == key {
				return r.Kind, true
			}
		}
		return "", false
	}
	e.removeRegistry = func() {
		if _, err := regStore.Remove(ctx, tenant.ID, e.hosted.ID); err != nil {
			t.Fatalf("remove registry: %v", err)
		}
	}
	e.build(t, map[string]auth.Principal{
		tokenOwner:  {TenantID: tenant.ID, OrganizationID: organization.ID, UserID: "user-pg", Role: tenancy.RolePublisher, RoleID: string(tenancy.RolePublisher)},
		tokenReader: {TenantID: tenant.ID, OrganizationID: organization.ID, UserID: "user-pg-reader", Role: tenancy.RoleReader, RoleID: string(tenancy.RoleReader)},
		tokenAdmin:  {TenantID: tenant.ID, OrganizationID: organization.ID, UserID: "user-pg-admin", Role: tenancy.RoleAdmin, RoleID: string(tenancy.RoleAdmin)},
		// A publisher in a tenant that owns no registries.
		tokenOther:      {TenantID: "00000000-0000-0000-0000-0000000000a2", OrganizationID: "org2", UserID: "user-t2", Role: tenancy.RolePublisher, RoleID: string(tenancy.RolePublisher)},
		tokenOtherAdmin: {TenantID: "00000000-0000-0000-0000-0000000000a2", OrganizationID: "org2", UserID: "user-t2-admin", Role: tenancy.RoleAdmin, RoleID: string(tenancy.RoleAdmin)},
	}, registries.NewResolver(regStore, registries.WithResolverTTL(0)), regStore)
	return e
}

// eachStore runs fn against the in-memory stores and, when a database is
// available, the Postgres ones.
func eachStore(t *testing.T, fn func(t *testing.T, e *env)) {
	t.Helper()
	t.Run("fake", func(t *testing.T) { fn(t, newEnv(t)) })
	t.Run("postgres", func(t *testing.T) { fn(t, newPostgresEnv(t)) })
}

// registerKey registers the public key of s on a registry of the env's
// tenant.
func (e *env) registerKey(t *testing.T, registryID string, s signer) signingkeys.Key {
	t.Helper()
	parsed, err := signingkeys.Parse([]byte(s.armor))
	if err != nil {
		t.Fatalf("parse key: %v", err)
	}
	keys, err := e.keys.Add(context.Background(), e.tenant, registryID, "test key", "tester", parsed)
	if err != nil {
		t.Fatalf("add key: %v", err)
	}
	return keys[0]
}

// moduleUploadPath is the admin upload route of a registry of the env's
// tenant.
func (e *env) moduleUploadPath(registryID string) string {
	return "/api/v1/tenants/" + e.tenant + "/registries/" + registryID + "/terraform-modules"
}

func (e *env) providerUploadPath(registryID string) string {
	return "/api/v1/tenants/" + e.tenant + "/registries/" + registryID + "/terraform-providers"
}

// file is one part of a multipart upload.
type file struct {
	field, name string
	data        []byte
}

// multipartBody builds a multipart body from fields and files.
func multipartBody(t *testing.T, fields [][2]string, files []file) ([]byte, string) {
	t.Helper()
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	for _, f := range fields {
		if err := mw.WriteField(f[0], f[1]); err != nil {
			t.Fatal(err)
		}
	}
	for _, f := range files {
		part, err := mw.CreateFormFile(f.field, f.name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := part.Write(f.data); err != nil {
			t.Fatal(err)
		}
	}
	if err := mw.Close(); err != nil {
		t.Fatal(err)
	}
	return body.Bytes(), mw.FormDataContentType()
}

func (e *env) post(t *testing.T, token, path string, fields [][2]string, files []file) *httptest.ResponseRecorder {
	t.Helper()
	body, contentType := multipartBody(t, fields, files)
	req := httptest.NewRequest(http.MethodPost, path, bytes.NewReader(body))
	req.Header.Set("Content-Type", contentType)
	req.Header.Set("Authorization", "Bearer "+token)
	rec := httptest.NewRecorder()
	e.admin.ServeHTTP(rec, req)
	return rec
}

// uploadModule posts a module archive with the owner token.
func (e *env) uploadModule(t *testing.T, registryID, ns, name, system, version string, archive []byte) *httptest.ResponseRecorder {
	t.Helper()
	fields := [][2]string{{"namespace", ns}, {"name", name}, {"system", system}, {"version", version}}
	var files []file
	if archive != nil {
		files = []file{{"archive", "module.tar.gz", archive}}
	}
	return e.post(t, tokenOwner, e.moduleUploadPath(registryID), fields, files)
}

// mustUploadModule uploads to the main hosted registry and requires 201.
func (e *env) mustUploadModule(t *testing.T, ns, name, system, version string, archive []byte) {
	t.Helper()
	if rec := e.uploadModule(t, e.hosted.ID, ns, name, system, version, archive); rec.Code != http.StatusCreated {
		t.Fatalf("upload %s/%s/%s@%s: status = %d, body = %s", ns, name, system, version, rec.Code, rec.Body.String())
	}
}

// get sends a registry protocol request to a registry's hostname, as the host
// listener would receive it.
func (e *env) get(reg registries.Registry, path, token string) *httptest.ResponseRecorder {
	return e.request(reg, http.MethodGet, path, token)
}

func (e *env) request(reg registries.Registry, method, path, token string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, nil)
	req.Host = reg.Hostname
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	e.host.ServeHTTP(rec, req)
	return rec
}

// httpGet builds a GET request for host, with a bearer token when one is given.
func httpGet(host, path, token string) *http.Request {
	req := httptest.NewRequest(http.MethodGet, path, nil)
	req.Host = host
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	return req
}

func serve(h http.Handler, req *http.Request) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func requireStatus(t *testing.T, rec *httptest.ResponseRecorder, want int) {
	t.Helper()
	if rec.Code != want {
		t.Fatalf("status = %d, want %d (body: %s)", rec.Code, want, rec.Body.String())
	}
}

func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func describe(rec *httptest.ResponseRecorder) string {
	return fmt.Sprintf("status %d, body %s", rec.Code, rec.Body.String())
}
