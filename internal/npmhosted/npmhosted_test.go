package npmhosted_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/uptrace/bun"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/entitlement"
	"github.com/kurra-dev/kurra/internal/hosted"
	"github.com/kurra-dev/kurra/internal/npmhosted"
	"github.com/kurra-dev/kurra/internal/npmpackage"
	"github.com/kurra-dev/kurra/internal/ratelimit"
	"github.com/kurra-dev/kurra/internal/rbac"
	"github.com/kurra-dev/kurra/internal/rbac/rbactest"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/registry/npm"
	"github.com/kurra-dev/kurra/internal/reservations"
	"github.com/kurra-dev/kurra/internal/storage/memstore"
	"github.com/kurra-dev/kurra/internal/storage/storagetest"
	"github.com/kurra-dev/kurra/internal/tenancy"
	"github.com/kurra-dev/kurra/internal/tombstones"
	"github.com/kurra-dev/kurra/internal/usage"
)

// fakeNpmPackageStore is an in-memory npmpackage.Store, keyed by
// tenantID+"/"+name. Guarded by a mutex since nothing here rules out a
// future concurrent test.
type fakeNpmPackageStore struct {
	mu       sync.Mutex
	packages map[string]*npmpackage.Package
	versions map[string]map[string]npmpackage.Version // pkgKey -> version -> Version, any state
	// tombs is the tombstone kind of "pkgKey|versionKey".
	tombs map[string]string
}

func newFakeNpmPackageStore() *fakeNpmPackageStore {
	return &fakeNpmPackageStore{
		packages: make(map[string]*npmpackage.Package),
		versions: make(map[string]map[string]npmpackage.Version),
		tombs:    make(map[string]string),
	}
}

// byKey finds the version of a package with the canonical key of version, in
// any state.
func (f *fakeNpmPackageStore) byKey(pkgKey, version string) (npmpackage.Version, bool) {
	key, err := tombstones.CanonicalVersion(registries.NPM, version)
	if err != nil {
		return npmpackage.Version{}, false
	}
	for _, v := range f.versions[pkgKey] {
		if v.VersionKey == key {
			return v, true
		}
	}
	return npmpackage.Version{}, false
}

// readyVersions is the ready versions of a package, oldest first.
func (f *fakeNpmPackageStore) readyVersions(pkgKey string) []npmpackage.Version {
	var out []npmpackage.Version
	for _, v := range f.versions[pkgKey] {
		if v.State == npmpackage.StateReady {
			out = append(out, v)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt.Before(out[j].CreatedAt) })
	return out
}

func (f *fakeNpmPackageStore) readyNames(pkgKey string) []string {
	var out []string
	for _, v := range f.readyVersions(pkgKey) {
		out = append(out, v.Version)
	}
	return out
}

func (f *fakeNpmPackageStore) isReady(pkgKey, version string) bool {
	v, ok := f.versions[pkgKey][version]
	return ok && v.State == npmpackage.StateReady
}

func (f *fakeNpmPackageStore) tombstone(pkgKey string, v npmpackage.Version, kind string) {
	f.tombs[pkgKey+"|"+v.VersionKey] = kind
}

// npmPkgKey scopes a package to its registry; the tenant is part of the key
// so a registry id of another tenant finds nothing, like the real store.
func npmPkgKey(tenantID, registryID, name string) string {
	return tenantID + "/" + registryID + "/" + name
}

func (f *fakeNpmPackageStore) GetPackage(ctx context.Context, tenantID, registryID, name string) (npmpackage.Package, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	p, ok := f.packages[npmPkgKey(tenantID, registryID, name)]
	if !ok {
		return npmpackage.Package{}, npmpackage.ErrNotFound
	}
	return *p, nil
}

func (f *fakeNpmPackageStore) PublishVersion(ctx context.Context, tenantID, registryID, name string, v npmpackage.Version, distTags map[string]string, store func(ctx context.Context) error) (npmpackage.Package, npmpackage.Version, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	key := npmPkgKey(tenantID, registryID, name)
	if f.tombs[key+"|"+v.VersionKey] != "" {
		return npmpackage.Package{}, npmpackage.Version{}, npmpackage.ErrVersionRemoved
	}
	if _, exists := f.byKey(key, v.Version); exists {
		return npmpackage.Package{}, npmpackage.Version{}, npmpackage.ErrVersionExists
	}
	for _, target := range distTags {
		if !f.isReady(key, target) && target != v.Version {
			return npmpackage.Package{}, npmpackage.Version{}, npmpackage.ErrInvalidDistTag
		}
	}
	// Holding f.mu across store stands in for the claim's row lock.
	if err := store(ctx); err != nil {
		return npmpackage.Package{}, npmpackage.Version{}, err
	}
	p, ok := f.packages[key]
	if !ok {
		p = &npmpackage.Package{ID: key, TenantID: tenantID, RegistryID: registryID, Name: name, DistTags: map[string]string{}, Rev: 1, CreatedAt: time.Now()}
		f.packages[key] = p
		f.versions[key] = map[string]npmpackage.Version{}
	} else {
		p.Rev++
	}
	v.CreatedAt = time.Now()
	v.State = npmpackage.StateReady
	f.versions[key][v.Version] = v
	maps.Copy(p.DistTags, distTags)
	p.UpdatedAt = time.Now()
	return *p, v, nil
}

func (f *fakeNpmPackageStore) GetVersion(ctx context.Context, tenantID, registryID, name, version string) (npmpackage.Version, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	key := npmPkgKey(tenantID, registryID, name)
	if _, ok := f.packages[key]; !ok {
		return npmpackage.Version{}, npmpackage.ErrNotFound
	}
	v, ok := f.versions[key][version]
	if !ok || v.State != npmpackage.StateReady {
		return npmpackage.Version{}, npmpackage.ErrNotFound
	}
	return v, nil
}

func (f *fakeNpmPackageStore) ListVersions(ctx context.Context, tenantID, registryID, name string) ([]npmpackage.Version, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	key := npmPkgKey(tenantID, registryID, name)
	if _, ok := f.packages[key]; !ok {
		return nil, npmpackage.ErrNotFound
	}
	return f.readyVersions(key), nil
}

func (f *fakeNpmPackageStore) SetDeprecations(ctx context.Context, tenantID, registryID, name string, rev int64, messages map[string]string) (npmpackage.Package, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	key := npmPkgKey(tenantID, registryID, name)
	p, ok := f.packages[key]
	if !ok {
		return npmpackage.Package{}, npmpackage.ErrNotFound
	}
	if p.Rev != rev {
		return npmpackage.Package{}, npmpackage.ErrRevConflict
	}
	for version := range messages {
		if !f.isReady(key, version) {
			return npmpackage.Package{}, npmpackage.ErrNotFound
		}
	}
	for version, message := range messages {
		v := f.versions[key][version]
		v.Deprecated = message
		f.versions[key][version] = v
	}
	p.Rev++
	return *p, nil
}

func (f *fakeNpmPackageStore) SetDistTag(ctx context.Context, tenantID, registryID, name, tag, version string) (npmpackage.Package, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	key := npmPkgKey(tenantID, registryID, name)
	p, ok := f.packages[key]
	if !ok {
		return npmpackage.Package{}, npmpackage.ErrNotFound
	}
	if !f.isReady(key, version) {
		return npmpackage.Package{}, npmpackage.ErrNotFound
	}
	if p.DistTags == nil {
		p.DistTags = map[string]string{}
	}
	p.DistTags[tag] = version
	p.Rev++
	p.UpdatedAt = time.Now()
	return *p, nil
}

func (f *fakeNpmPackageStore) DeleteDistTag(ctx context.Context, tenantID, registryID, name, tag string) (npmpackage.Package, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	key := npmPkgKey(tenantID, registryID, name)
	p, ok := f.packages[key]
	if !ok {
		return npmpackage.Package{}, npmpackage.ErrNotFound
	}
	if _, ok := p.DistTags[tag]; !ok {
		return npmpackage.Package{}, npmpackage.ErrNotFound
	}
	delete(p.DistTags, tag)
	p.Rev++
	p.UpdatedAt = time.Now()
	return *p, nil
}

func (f *fakeNpmPackageStore) RemoveVersion(ctx context.Context, tenantID, registryID, name, version string, r npmpackage.Removal) (npmpackage.Package, npmpackage.Version, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	key := npmPkgKey(tenantID, registryID, name)
	p, ok := f.packages[key]
	if !ok {
		return npmpackage.Package{}, npmpackage.Version{}, npmpackage.ErrNotFound
	}
	if r.Rev > 0 && p.Rev != r.Rev {
		return npmpackage.Package{}, npmpackage.Version{}, npmpackage.ErrRevConflict
	}
	v, ok := f.byKey(key, version)
	if !ok || v.State != npmpackage.StateReady {
		return npmpackage.Package{}, npmpackage.Version{}, npmpackage.ErrNotFound
	}
	remaining := slices.DeleteFunc(f.readyNames(key), func(s string) bool { return s == v.Version })
	tags, err := npmpackage.TagsAfterRemoval(p.DistTags, map[string]bool{v.Version: true}, remaining, r.DistTags)
	if err != nil {
		return npmpackage.Package{}, npmpackage.Version{}, err
	}
	f.markRemoved(key, v, r)
	p.DistTags = tags
	p.Rev++
	p.UpdatedAt = time.Now()
	return *p, f.versions[key][v.Version], nil
}

func (f *fakeNpmPackageStore) markRemoved(key string, v npmpackage.Version, r npmpackage.Removal) {
	now := time.Now()
	v.State, v.RemovedAt, v.RemovedBy = npmpackage.StateRemoved, &now, r.By
	f.versions[key][v.Version] = v
	f.tombstone(key, v, "removed")
}

func (f *fakeNpmPackageStore) RemovePackage(ctx context.Context, tenantID, registryID, name string, r npmpackage.Removal) (npmpackage.Package, []npmpackage.Version, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	key := npmPkgKey(tenantID, registryID, name)
	p, ok := f.packages[key]
	if !ok {
		return npmpackage.Package{}, nil, npmpackage.ErrNotFound
	}
	if r.Rev > 0 && p.Rev != r.Rev {
		return npmpackage.Package{}, nil, npmpackage.ErrRevConflict
	}
	ready := f.readyVersions(key)
	if len(ready) == 0 {
		return npmpackage.Package{}, nil, npmpackage.ErrNotFound
	}
	for _, v := range ready {
		f.markRemoved(key, v, r)
	}
	p.DistTags = map[string]string{}
	p.Rev++
	p.UpdatedAt = time.Now()
	return *p, ready, nil
}

func (f *fakeNpmPackageStore) RestoreVersion(ctx context.Context, tenantID, registryID, name, version string, notBefore time.Time) (npmpackage.Package, npmpackage.Version, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	key := npmPkgKey(tenantID, registryID, name)
	p, ok := f.packages[key]
	if !ok {
		return npmpackage.Package{}, npmpackage.Version{}, npmpackage.ErrNotFound
	}
	v, ok := f.byKey(key, version)
	switch {
	case !ok:
		return npmpackage.Package{}, npmpackage.Version{}, npmpackage.ErrNotFound
	case v.State == npmpackage.StatePurged:
		return npmpackage.Package{}, npmpackage.Version{}, npmpackage.ErrPurged
	case v.State != npmpackage.StateRemoved:
		return npmpackage.Package{}, npmpackage.Version{}, npmpackage.ErrNotRemoved
	case !v.RemovedAt.After(notBefore):
		return npmpackage.Package{}, npmpackage.Version{}, npmpackage.ErrRetentionEnded
	}
	v.State, v.RemovedAt, v.RemovedBy = npmpackage.StateReady, nil, ""
	f.versions[key][v.Version] = v
	delete(f.tombs, key+"|"+v.VersionKey)
	if npmpackage.LatestVersion(f.readyNames(key)) == v.Version && (npmpackage.IsStable(v.Version) || p.DistTags["latest"] == "") {
		p.DistTags["latest"] = v.Version
	}
	p.Rev++
	p.UpdatedAt = time.Now()
	return *p, v, nil
}

func (f *fakeNpmPackageStore) PurgeVersion(ctx context.Context, tenantID, registryID, name, version, by string) (npmpackage.Version, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	key := npmPkgKey(tenantID, registryID, name)
	if _, ok := f.packages[key]; !ok {
		return npmpackage.Version{}, npmpackage.ErrNotFound
	}
	v, ok := f.byKey(key, version)
	switch {
	case !ok:
		return npmpackage.Version{}, npmpackage.ErrNotFound
	case v.State == npmpackage.StateRemoved:
		v.State = npmpackage.StatePurged
		f.versions[key][v.Version] = v
		f.tombstone(key, v, "purged")
	case v.State != npmpackage.StatePurged:
		return npmpackage.Version{}, npmpackage.ErrNotRemoved
	}
	return v, nil
}

func (f *fakeNpmPackageStore) PurgePackage(ctx context.Context, tenantID, registryID, name, by string) ([]npmpackage.Version, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	key := npmPkgKey(tenantID, registryID, name)
	if _, ok := f.packages[key]; !ok {
		return nil, npmpackage.ErrNotFound
	}
	var out []npmpackage.Version
	for _, v := range f.versions[key] {
		if v.State == npmpackage.StateReady || v.State == npmpackage.StatePending {
			return nil, npmpackage.ErrNotRemoved
		}
		out = append(out, v)
	}
	if len(out) == 0 {
		return nil, npmpackage.ErrNotFound
	}
	for i, v := range out {
		v.State = npmpackage.StatePurged
		f.versions[key][v.Version] = v
		f.tombstone(key, v, "purged")
		out[i] = v
	}
	return out, nil
}

func (f *fakeNpmPackageStore) ListStalePending(ctx context.Context, cutoff time.Time, limit int) ([]npmpackage.PendingClaim, error) {
	return nil, nil
}

func (f *fakeNpmPackageStore) ReapPending(ctx context.Context, claim npmpackage.PendingClaim, cutoff time.Time, deleteBlob func(ctx context.Context) error) (bool, error) {
	return false, nil
}

func (f *fakeNpmPackageStore) DeleteRegistryRows(ctx context.Context, tenantID, registryID string) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for key, p := range f.packages {
		if p.TenantID == tenantID && p.RegistryID == registryID {
			delete(f.packages, key)
			delete(f.versions, key)
			n++
		}
	}
	return n, nil
}

func (f *fakeNpmPackageStore) HostedNames(ctx context.Context, tenantID string, names []string) (map[string]bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make(map[string]bool)
	for _, p := range f.packages {
		if p.TenantID != tenantID {
			continue
		}
		for _, name := range names {
			if p.Name == name {
				out[name] = true
			}
		}
	}
	return out, nil
}

func (f *fakeNpmPackageStore) AllVersionsPurged(ctx context.Context, tenantID, name string) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for key, p := range f.packages {
		if p.TenantID != tenantID || p.Name != name {
			continue
		}
		for _, v := range f.versions[key] {
			if v.State != npmpackage.StatePurged {
				return false, nil
			}
		}
	}
	return true, nil
}

// globRegexp compiles a reservation glob ("*" any run of characters).
func globRegexp(glob string) *regexp.Regexp {
	return regexp.MustCompile("^" + strings.ReplaceAll(regexp.QuoteMeta(glob), `\*`, ".*") + "$")
}

// FindHostedName treats every tenant of the fake as one organisation.
func (f *fakeNpmPackageStore) FindHostedName(ctx context.Context, _ reservations.NameScope, tenantID string, globs []string, excludeRegistryID string) (reservations.HostedName, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for key, p := range f.packages {
		if p.RegistryID == excludeRegistryID {
			continue
		}
		held := false
		for _, v := range f.versions[key] {
			held = held || v.State != npmpackage.StatePurged
		}
		if !held {
			continue
		}
		for _, g := range globs {
			if globRegexp(g).MatchString(p.Name) {
				return reservations.HostedName{TenantID: p.TenantID, RegistryID: p.RegistryID, Name: p.Name}, true, nil
			}
		}
	}
	return reservations.HostedName{}, false, nil
}

var _ npmpackage.Store = (*fakeNpmPackageStore)(nil)

// fakeTokenStore/fakeUsageStore are the same minimal shape kurra's own
// internal/api test suite uses (see internal/api/oci_test.go) — kept as
// separate local copies rather than exported, since api.Deps/NewRouter
// are the only real seam between this package and kurra's, and these are
// trivial enough not to be worth an export.
type fakeTokenStore struct {
	validToken string
	principal  auth.Principal
	// others are further valid tokens and their principals.
	others map[string]auth.Principal
}

func (f *fakeTokenStore) CreateToken(ctx context.Context, tenantID, name string, role tenancy.Role, createdBy string) (auth.Token, error) {
	return auth.Token{}, nil
}

func (f *fakeTokenStore) VerifyToken(ctx context.Context, plaintext string) (auth.Principal, error) {
	if p, ok := f.others[plaintext]; ok {
		return p, nil
	}
	if plaintext != f.validToken {
		return auth.Principal{}, auth.ErrInvalidToken
	}
	return f.principal, nil
}

func (f *fakeTokenStore) RevokeToken(ctx context.Context, tenantID, id string) error { return nil }

func (f *fakeTokenStore) ListTokens(ctx context.Context, tenantID string, filter auth.TokenListFilter) (auth.TokenPage, error) {
	return auth.TokenPage{}, nil
}

type fakeUsageStore struct{ calls []string }

func (f *fakeUsageStore) RecordRequest(ctx context.Context, tenantID, ecosystem string, bytes int64, hit bool) error {
	f.calls = append(f.calls, ecosystem)
	return nil
}

func (f *fakeUsageStore) TenantUsage(ctx context.Context, tenantID string) ([]usage.Counters, error) {
	return nil, nil
}

// fakeEntitlement grants only the hosted-registry feature, and only while
// licensed, so a handler that checked any other feature would be denied.
type fakeEntitlement struct{ licensed bool }

func (f *fakeEntitlement) LimitsFor(ctx context.Context, organizationID string) (entitlement.Limits, error) {
	return entitlement.Limits{}, nil
}

func (f *fakeEntitlement) HasFeature(ctx context.Context, organizationID string, feature entitlement.Feature) (bool, error) {
	return f.licensed && feature == entitlement.FeatureHostedRegistry, nil
}

// newNpmPublishTestDeps builds api.Deps for a push-capable principal
// against npm's write path. Wires a real PermissionResolver (rbactest's
// fixture, mirroring the seeded system-role catalog): HasPermission fails
// closed with no resolver, so PUT/DELETE /npm/*pkg's npm:publish check
// would otherwise deny every request here regardless of the token's role.
func newNpmPublishTestDeps(t *testing.T) (api.Deps, *fakeNpmPackageStore) {
	t.Helper()
	env := newNpmEnv(t)
	return env.deps, env.packages
}

// Slugs and ids of the registries newNpmEnv creates for tenant t1.
const (
	hostedSlug = "main"
	hostedID   = "reg-main"
	mirrorID   = "reg-npmjs"
	mirrorSlug = "npmjs"
)

// fakeRegistries is a registries.Store holding rows in memory; only what the
// request resolver reads is implemented.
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
		// Strict mode is off unless a test turns it on, so the publish
		// tests need no reservations.
		off := false
		r.StrictMode = &off
	}
	f.rows = append(f.rows, r)
	return r
}

// Get and GetAny are the admin API's lookups; the fake keeps no removed rows
// apart from their state.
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

// npmEnv is the router wiring of the hosted npm tests: tenant t1 with a
// hosted registry (hostedSlug) and a mirror registry (mirrorSlug).
type npmEnv struct {
	deps     api.Deps
	packages *fakeNpmPackageStore
	regs     *fakeRegistries
	resolver *registries.Resolver
	blobs    *memstore.Store
	audits   *recordingAudit
	ent      *fakeEntitlement
	// upstream is the fake registry the default mirror (mirrorSlug)
	// points at.
	upstream    *fakeNpmUpstream
	mirrorRegID string
	mirror      registries.Registry

	// The namespace and trust stores (see wireNamespace).
	reservations reservations.Store
	everHosted   reservations.EverHostedStore
	overrides    reservations.OverrideStore
	denier       *reservations.Denier
	guardrail    *reservations.Guardrail
	prober       *npmhosted.Prober

	// Set only by newPostgresNpmEnv: the real store and the ids packages
	// are written under.
	pgStore    npmpackage.Store
	tenantID   string
	registryID string
	database   *bun.DB
}

// store is the package store holding the env's packages and the tenant and
// registry they live under.
func (e *npmEnv) store() (npmpackage.Store, string, string) {
	if e.pgStore != nil {
		return e.pgStore, e.tenantID, e.registryID
	}
	return e.packages, "t1", hostedID
}

// addHosted creates another hosted npm registry.
func (e *npmEnv) addHosted(tenantID, slug string) registries.Registry {
	return e.regs.add(registries.Registry{TenantID: tenantID, Ecosystem: registries.NPM, Kind: registries.KindHosted, Slug: slug, DisplayName: slug})
}

func newNpmEnv(t *testing.T) *npmEnv {
	t.Helper()
	blobs := memstore.New()
	reg := registry.NewManager()
	reg.Register(npm.New())
	packages := newFakeNpmPackageStore()
	gw := cache.New(reg, storagetest.Shared{Store: blobs})

	regs := &fakeRegistries{}
	regs.add(registries.Registry{ID: hostedID, TenantID: "t1", Ecosystem: registries.NPM, Kind: registries.KindHosted, Slug: hostedSlug, DisplayName: "main"})
	upstream := newFakeNpmUpstream(t)
	mirrorReg := regs.add(registries.Registry{ID: mirrorID, TenantID: "t1", Ecosystem: registries.NPM, Kind: registries.KindMirror, Slug: mirrorSlug, DisplayName: "npmjs", UpstreamURL: upstream.URL})
	resolver := registries.NewResolver(regs)

	rbacStore := rbactest.NewStore()
	unpublisher, err := rbacStore.CreateRole(t.Context(), "t1", "unpublisher", "", []string{string(rbac.PermissionNPMDelete), string(rbac.PermissionNPMPull)})
	if err != nil {
		t.Fatal(err)
	}
	publishOnly, err := rbacStore.CreateRole(t.Context(), "t1", "publish-only", "", []string{string(rbac.PermissionNPMPublish)})
	if err != nil {
		t.Fatal(err)
	}
	audits := &recordingAudit{}
	ent := &fakeEntitlement{licensed: true}

	deps := api.Deps{
		Registry: reg,
		Gateway:  gw,
		Tokens: &fakeTokenStore{
			validToken: "kurra_test",
			// RoleID set too — resolvePrincipalPermissions resolves by
			// RoleID, and rbactest's system-role "id" is
			// just the role's name (see its doc).
			principal: auth.Principal{TenantID: "t1", UserID: "user-member", Role: tenancy.RolePublisher, RoleID: string(tenancy.RolePublisher)},
			others: map[string]auth.Principal{
				// An administrator holds every permission, npm:delete included.
				tokenAdmin: {TenantID: "t1", UserID: "user-admin", Role: tenancy.RoleAdmin, RoleID: string(tenancy.RoleAdmin)},
				// A token with npm:delete and the pull permission to see what it removes.
				tokenUnpublish: {TenantID: "t1", UserID: "user-unpublisher", Role: tenancy.Role(unpublisher.Name), RoleID: unpublisher.ID},
				// A token that may publish but not pull.
				tokenNoPull:   {TenantID: "t1", UserID: "user-publisher", Role: tenancy.Role(publishOnly.Name), RoleID: publishOnly.ID},
				tokenReadOnly: {TenantID: "t1", UserID: "user-reader", Role: tenancy.RoleReader, RoleID: string(tenancy.RoleReader)},
			},
		},
		PermissionResolver:   api.NewPermissionResolver(rbacStore, nil),
		RegistryResolver:     resolver,
		Registries:           regs,
		BaseURL:              "https://kurra.example.com",
		NpmHosted:            &npmhosted.Handler{Store: packages, Gateway: gw, Usage: &fakeUsageStore{}, Entitlement: ent, Governance: hosted.NewDefault(audits, nil, nil), BaseURL: "https://kurra.example.com"},
		Usage:                &fakeUsageStore{},
		RateLimitTokens:      ratelimit.NewTokenBucket(),
		RateLimitConcurrency: ratelimit.NewConcurrencyLimiter(),
	}
	env := &npmEnv{deps: deps, packages: packages, regs: regs, resolver: resolver, blobs: blobs, audits: audits, ent: ent, upstream: upstream, mirrorRegID: mirrorID, mirror: mirrorReg}
	env.wireNamespace(&fakeReservations{regs: regs}, &fakeEverHosted{}, &fakeOverrides{})
	return env
}

// Tokens of newNpmEnv besides kurra_test (a publisher: it can publish, deprecate
// and tag, but not unpublish).
const (
	tokenAdmin     = "kurra_admin"
	tokenUnpublish = "kurra_unpublish"
	tokenReadOnly  = "kurra_read"
	tokenNoPull    = "kurra_nopull"
)

// recordingAudit is the audit sink of the hosted governance seam.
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

func (r *recordingAudit) all() []audit.Event {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]audit.Event(nil), r.events...)
}

func buildNpmPublishBody(name, version, tarballContent string) []byte {
	body, _ := json.Marshal(map[string]any{
		"name":      name,
		"dist-tags": map[string]string{"latest": version},
		"versions": map[string]any{
			version: map[string]any{
				"name":    name,
				"version": version,
			},
		},
		"_attachments": map[string]any{
			name + "-" + version + ".tgz": map[string]any{
				"content_type": "application/octet-stream",
				"data":         base64.StdEncoding.EncodeToString([]byte(tarballContent)),
			},
		},
	})
	return body
}

func doNpmRequest(router http.Handler, method, path, token string, body []byte) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, bytes.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	return rec
}

func TestNpmPublish_CreatesVersion_AndGetServesPublishedPackument(t *testing.T) {
	deps, _ := newNpmPublishTestDeps(t)
	router := api.NewRouter(deps)

	rec := doNpmRequest(router, http.MethodPut, "/npm/main/left-pad", "kurra_test", buildNpmPublishBody("left-pad", "1.0.0", "tarball-bytes"))
	if rec.Code != http.StatusCreated {
		t.Fatalf("publish status = %d, body = %s", rec.Code, rec.Body.String())
	}

	rec = doNpmRequest(router, http.MethodGet, "/npm/main/left-pad", "kurra_test", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("packument GET status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var doc map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &doc); err != nil {
		t.Fatalf("invalid packument JSON: %v", err)
	}
	if doc["name"] != "left-pad" {
		t.Fatalf("packument name = %v, want left-pad", doc["name"])
	}

	rec = doNpmRequest(router, http.MethodGet, "/npm/main/left-pad/-/left-pad-1.0.0.tgz", "kurra_test", nil)
	if rec.Code != http.StatusOK || rec.Body.String() != "tarball-bytes" {
		t.Fatalf("tarball GET: status = %d, body = %q", rec.Code, rec.Body.String())
	}
}

// fakeCatalogRecorder is a minimal catalog.Recorder — same convention as
// internal/cache/populate_direct_test.go's own (package-private there, so
// duplicated rather than imported). Records the last RecordCache call for
// this test to inspect.
type fakeCatalogRecorder struct {
	mu     sync.Mutex
	calls  int
	art    registry.Artifact
	sha256 string
	sri    string
}

func (f *fakeCatalogRecorder) RecordCache(ctx context.Context, tenantID, storageKey string, art registry.Artifact, sizeBytes int64, sha256, sha1, sri string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	f.art, f.sha256, f.sri = art, sha256, sri
	return nil
}

func (f *fakeCatalogRecorder) RecordAccess(ctx context.Context, storageKey string) error { return nil }

// Regression test: HandlePublish used to write the tarball straight to
// storage via Gateway.PutDirect, which never touches Gateway.Catalog —
// so a self-published npm package never got a cached_artifacts row at
// all, and the console's package-detail page (checksums,
// Vulnerabilities, Attestations — everything lookupArtifactHandler reads
// off Deps.Catalog) 404s for it. Switching to Gateway.PopulateFromBytes
// (same store+hash+RecordCache bookkeeping every proxied fetch already
// gets) is the fix; this pins the wiring so it can't silently regress
// back to PutDirect.
func TestNpmPublish_RecordsCatalogEntry(t *testing.T) {
	deps, _ := newNpmPublishTestDeps(t)
	recorder := &fakeCatalogRecorder{}
	deps.Gateway.Catalog = recorder
	router := api.NewRouter(deps)

	rec := doNpmRequest(router, http.MethodPut, "/npm/main/left-pad", "kurra_test", buildNpmPublishBody("left-pad", "1.0.0", "tarball-bytes"))
	if rec.Code != http.StatusCreated {
		t.Fatalf("publish status = %d, body = %s", rec.Code, rec.Body.String())
	}

	if recorder.calls != 1 {
		t.Fatalf("RecordCache calls = %d, want 1", recorder.calls)
	}
	if recorder.art.Ecosystem != "npm-published" || recorder.art.Name != "left-pad" {
		t.Fatalf("recorded art = %+v, want ecosystem npm-published, name left-pad", recorder.art)
	}
	if recorder.sha256 == "" || recorder.sri == "" {
		t.Fatalf("recorded sha256/sri = %q/%q, want both populated", recorder.sha256, recorder.sri)
	}
}

func TestNpmPublish_DuplicateVersion_Returns409(t *testing.T) {
	deps, _ := newNpmPublishTestDeps(t)
	router := api.NewRouter(deps)

	rec := doNpmRequest(router, http.MethodPut, "/npm/main/left-pad", "kurra_test", buildNpmPublishBody("left-pad", "1.0.0", "v1"))
	if rec.Code != http.StatusCreated {
		t.Fatalf("first publish status = %d, body = %s", rec.Code, rec.Body.String())
	}

	rec = doNpmRequest(router, http.MethodPut, "/npm/main/left-pad", "kurra_test", buildNpmPublishBody("left-pad", "1.0.0", "v2-different-bytes"))
	if rec.Code != http.StatusConflict {
		t.Fatalf("republish status = %d, want 409, body = %s", rec.Code, rec.Body.String())
	}

	// The rejected republish must not touch the original tarball.
	rec = doNpmRequest(router, http.MethodGet, "/npm/main/left-pad/-/left-pad-1.0.0.tgz", "kurra_test", nil)
	if rec.Code != http.StatusOK || rec.Body.String() != "v1" {
		t.Fatalf("original tarball after rejected republish: status = %d, body = %q, want 200 %q", rec.Code, rec.Body.String(), "v1")
	}
}

func TestNpmPublish_ReadOnlyTokenForbidden(t *testing.T) {
	deps, _ := newNpmPublishTestDeps(t)
	deps.Tokens = &fakeTokenStore{
		validToken: "kurra_readonly",
		principal:  auth.Principal{TenantID: "t1", Role: tenancy.RoleReader, RoleID: string(tenancy.RoleReader)},
	}
	router := api.NewRouter(deps)

	rec := doNpmRequest(router, http.MethodPut, "/npm/main/left-pad", "kurra_readonly", buildNpmPublishBody("left-pad", "1.0.0", "v1"))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("publish with a reader token: status = %d, want 403, body = %s", rec.Code, rec.Body.String())
	}
}

// TestNpmPublish_RejectsPathTraversalInNameOrVersion is the regression
// test for the security-audit finding that the decoded package name and
// the version string (an attacker-controlled JSON map key) flowed
// straight into the storage key with no traversal check.
func TestNpmPublish_RejectsPathTraversalInNameOrVersion(t *testing.T) {
	deps, _ := newNpmPublishTestDeps(t)
	router := api.NewRouter(deps)

	t.Run("traversal in the URL-decoded package name", func(t *testing.T) {
		rec := doNpmRequest(router, http.MethodPut, "/npm/main/..%2f..%2f..%2fetc%2fevil", "kurra_test", buildNpmPublishBody("../../../etc/evil", "1.0.0", "tarball-bytes"))
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("status = %d, want 400 (body: %s)", rec.Code, rec.Body.String())
		}
	})

	t.Run("traversal in the version", func(t *testing.T) {
		body, _ := json.Marshal(map[string]any{
			"name":      "left-pad",
			"dist-tags": map[string]string{"latest": "../../../1.0.0"},
			"versions": map[string]any{
				"../../../1.0.0": map[string]any{"name": "left-pad", "version": "../../../1.0.0"},
			},
			"_attachments": map[string]any{
				"left-pad-1.0.0.tgz": map[string]any{
					"content_type": "application/octet-stream",
					"data":         base64.StdEncoding.EncodeToString([]byte("tarball-bytes")),
				},
			},
		})
		rec := doNpmRequest(router, http.MethodPut, "/npm/main/left-pad", "kurra_test", body)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("status = %d, want 400 (body: %s)", rec.Code, rec.Body.String())
		}
	})
}

func TestNpmPublish_TenantIsolation(t *testing.T) {
	deps, packages := newNpmPublishTestDeps(t)
	router := api.NewRouter(deps)

	rec := doNpmRequest(router, http.MethodPut, "/npm/main/left-pad", "kurra_test", buildNpmPublishBody("left-pad", "1.0.0", "t1-bytes"))
	if rec.Code != http.StatusCreated {
		t.Fatalf("publish status = %d, body = %s", rec.Code, rec.Body.String())
	}

	if _, err := packages.GetPackage(t.Context(), "t2", hostedID, "left-pad"); err == nil {
		t.Fatal("expected tenant t2 to have no visibility into tenant t1's published package")
	}
}

func TestNpmDistTag_AddListDelete(t *testing.T) {
	deps, _ := newNpmPublishTestDeps(t)
	router := api.NewRouter(deps)

	doNpmRequest(router, http.MethodPut, "/npm/main/left-pad", "kurra_test", buildNpmPublishBody("left-pad", "1.0.0", "v1"))

	rec := doNpmRequest(router, http.MethodPut, "/npm/main/-/package/left-pad/dist-tags/beta", "kurra_test", []byte(`"1.0.0"`))
	if rec.Code != http.StatusOK {
		t.Fatalf("dist-tag add status = %d, body = %s", rec.Code, rec.Body.String())
	}

	rec = doNpmRequest(router, http.MethodGet, "/npm/main/-/package/left-pad/dist-tags", "kurra_test", nil)
	var tags map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &tags); err != nil {
		t.Fatalf("invalid JSON: %v", err)
	}
	if tags["beta"] != "1.0.0" || tags["latest"] != "1.0.0" {
		t.Fatalf("unexpected dist-tags: %v", tags)
	}

	rec = doNpmRequest(router, http.MethodDelete, "/npm/main/-/package/left-pad/dist-tags/beta", "kurra_test", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("dist-tag delete status = %d, body = %s", rec.Code, rec.Body.String())
	}
	rec = doNpmRequest(router, http.MethodGet, "/npm/main/-/package/left-pad/dist-tags", "kurra_test", nil)
	tags = nil // json.Unmarshal merges into an existing map rather than replacing it
	_ = json.Unmarshal(rec.Body.Bytes(), &tags)
	if _, ok := tags["beta"]; ok {
		t.Fatalf("expected beta tag to be gone: %v", tags)
	}
}

func TestNpmDeprecate_SetsAndClearsMessage(t *testing.T) {
	deps, _ := newNpmPublishTestDeps(t)
	router := api.NewRouter(deps)
	doNpmRequest(router, http.MethodPut, "/npm/main/left-pad", "kurra_test", buildNpmPublishBody("left-pad", "1.0.0", "v1"))

	deprecateBody, _ := json.Marshal(map[string]any{
		"name": "left-pad",
		"_rev": currentRev(t, router, "left-pad"),
		"versions": map[string]any{
			"1.0.0": map[string]any{"name": "left-pad", "version": "1.0.0", "deprecated": "no longer maintained"},
		},
	})
	rec := doNpmRequest(router, http.MethodPut, "/npm/main/left-pad", "kurra_test", deprecateBody)
	if rec.Code != http.StatusOK {
		t.Fatalf("deprecate status = %d, body = %s", rec.Code, rec.Body.String())
	}

	rec = doNpmRequest(router, http.MethodGet, "/npm/main/left-pad", "kurra_test", nil)
	var doc map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &doc)
	v := doc["versions"].(map[string]any)["1.0.0"].(map[string]any)
	if v["deprecated"] != "no longer maintained" {
		t.Fatalf("expected deprecated message, got %v", v["deprecated"])
	}
}

func TestNpmUnpublish_WholePackage(t *testing.T) {
	deps, packages := newNpmPublishTestDeps(t)
	router := api.NewRouter(deps)
	doNpmRequest(router, http.MethodPut, "/npm/main/left-pad", "kurra_test", buildNpmPublishBody("left-pad", "1.0.0", "v1"))

	rec := doNpmRequest(router, http.MethodDelete, "/npm/main/left-pad/-rev/"+currentRev(t, router, "left-pad"), tokenAdmin, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("unpublish status = %d, body = %s", rec.Code, rec.Body.String())
	}
	// The package is removed, not deleted: nothing is served, but the row
	// keeps the name with this registry.
	if rec := doNpmRequest(router, http.MethodGet, "/npm/main/left-pad", "kurra_test", nil); rec.Code != http.StatusNotFound {
		t.Fatalf("packument after unpublish: status = %d, want 404", rec.Code)
	}
	if _, err := packages.GetPackage(t.Context(), "t1", hostedID, "left-pad"); err != nil {
		t.Fatalf("the package row must stay so the name remains the registry's: %v", err)
	}
}

func TestNpmUnpublish_OneOfSeveralVersions_ViaPublishPayload(t *testing.T) {
	deps, packages := newNpmPublishTestDeps(t)
	router := api.NewRouter(deps)
	doNpmRequest(router, http.MethodPut, "/npm/main/left-pad", "kurra_test", buildNpmPublishBody("left-pad", "1.0.0", "v1"))
	doNpmRequest(router, http.MethodPut, "/npm/main/left-pad", "kurra_test", buildNpmPublishBody("left-pad", "1.1.0", "v2"))

	// Real npm CLI's own wire shape for "unpublish one of several
	// versions": PUT to the package's own -rev path with the full
	// packument minus that version.
	body, _ := json.Marshal(map[string]any{
		"_id":       "left-pad",
		"name":      "left-pad",
		"dist-tags": map[string]string{"latest": "1.1.0"},
		"versions": map[string]any{
			"1.1.0": map[string]any{"name": "left-pad", "version": "1.1.0"},
		},
	})
	rec := doNpmRequest(router, http.MethodPut, "/npm/main/left-pad/-rev/"+currentRev(t, router, "left-pad"), tokenAdmin, body)
	if rec.Code != http.StatusOK {
		t.Fatalf("unpublish-via-PUT status = %d, body = %s", rec.Code, rec.Body.String())
	}

	if _, err := packages.GetVersion(t.Context(), "t1", hostedID, "left-pad", "1.0.0"); err == nil {
		t.Fatal("expected 1.0.0 to be unpublished")
	}
	if _, err := packages.GetVersion(t.Context(), "t1", hostedID, "left-pad", "1.1.0"); err != nil {
		t.Fatalf("expected 1.1.0 to remain published: %v", err)
	}
	pkg, err := packages.GetPackage(t.Context(), "t1", hostedID, "left-pad")
	if err != nil {
		t.Fatalf("expected the package to still exist: %v", err)
	}
	if pkg.DistTags["latest"] != "1.1.0" {
		t.Fatalf("expected latest to be repointed to 1.1.0, got %v", pkg.DistTags)
	}
}

// `npm owner add` PUTs {_id,_rev,maintainers} to the -rev
// path; it must never be read as "unpublish every version".
func TestNpmOwnerAdd_PutWithoutVersions_IsRejectedAndDestroysNothing(t *testing.T) {
	deps, packages := newNpmPublishTestDeps(t)
	router := api.NewRouter(deps)
	doNpmRequest(router, http.MethodPut, "/npm/main/left-pad", "kurra_test", buildNpmPublishBody("left-pad", "1.0.0", "v1"))
	doNpmRequest(router, http.MethodPut, "/npm/main/left-pad", "kurra_test", buildNpmPublishBody("left-pad", "1.1.0", "v2"))

	body, _ := json.Marshal(map[string]any{
		"_id":         "left-pad",
		"_rev":        "1-kurra",
		"maintainers": []map[string]string{{"name": "alice", "email": "alice@example.com"}},
	})
	rec := doNpmRequest(router, http.MethodPut, "/npm/main/left-pad/-rev/1-kurra", "kurra_test", body)
	if rec.Code != http.StatusNotImplemented {
		t.Fatalf("owner PUT status = %d, want 501, body = %s", rec.Code, rec.Body.String())
	}
	var errBody map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &errBody); err != nil || errBody["error"] == "" {
		t.Fatalf("want a JSON error body, got %q", rec.Body.String())
	}

	for _, v := range []string{"1.0.0", "1.1.0"} {
		if _, err := packages.GetVersion(t.Context(), "t1", hostedID, "left-pad", v); err != nil {
			t.Fatalf("version %s was removed by the owner PUT: %v", v, err)
		}
	}
}

// A -rev PUT dropping more than one version is not a single-version
// unpublish; refuse it rather than guess.
func TestNpmUnpublish_ViaPublishPayload_MultipleRemovalsConflict(t *testing.T) {
	deps, packages := newNpmPublishTestDeps(t)
	router := api.NewRouter(deps)
	doNpmRequest(router, http.MethodPut, "/npm/main/left-pad", "kurra_test", buildNpmPublishBody("left-pad", "1.0.0", "v1"))
	doNpmRequest(router, http.MethodPut, "/npm/main/left-pad", "kurra_test", buildNpmPublishBody("left-pad", "1.1.0", "v2"))
	doNpmRequest(router, http.MethodPut, "/npm/main/left-pad", "kurra_test", buildNpmPublishBody("left-pad", "1.2.0", "v3"))

	body, _ := json.Marshal(map[string]any{
		"_id":      "left-pad",
		"name":     "left-pad",
		"versions": map[string]any{"1.2.0": map[string]any{"name": "left-pad", "version": "1.2.0"}},
	})
	rec := doNpmRequest(router, http.MethodPut, "/npm/main/left-pad/-rev/"+currentRev(t, router, "left-pad"), tokenAdmin, body)
	if rec.Code != http.StatusConflict {
		t.Fatalf("status = %d, want 409, body = %s", rec.Code, rec.Body.String())
	}
	for _, v := range []string{"1.0.0", "1.1.0", "1.2.0"} {
		if _, err := packages.GetVersion(t.Context(), "t1", hostedID, "left-pad", v); err != nil {
			t.Fatalf("version %s was removed: %v", v, err)
		}
	}
}

// lapse flips the organization to unlicensed, as when a license expires
// after content was published.
func lapse(deps api.Deps) {
	deps.NpmHosted.(*npmhosted.Handler).Entitlement = &fakeEntitlement{licensed: false}
}

// A lapsed tenant cannot publish, deprecate or touch dist-tags; each
// refusal is a 403 in the {"error": ...} shape the npm client prints,
// carrying the quota_exceeded code, and changes nothing.
func TestNpmPublish_LapsedOrgIsForbiddenFromWrites(t *testing.T) {
	deps, packages := newNpmPublishTestDeps(t)
	router := api.NewRouter(deps)
	doNpmRequest(router, http.MethodPut, "/npm/main/left-pad", "kurra_test", buildNpmPublishBody("left-pad", "1.0.0", "v1"))
	doNpmRequest(router, http.MethodPut, "/npm/main/left-pad", "kurra_test", buildNpmPublishBody("left-pad", "1.1.0", "v2"))
	lapse(deps)

	deprecateBody, _ := json.Marshal(map[string]any{
		"name":     "left-pad",
		"versions": map[string]any{"1.0.0": map[string]any{"name": "left-pad", "version": "1.0.0", "deprecated": "old"}},
	})
	cases := []struct {
		name   string
		method string
		path   string
		body   []byte
	}{
		{"publish", http.MethodPut, "/npm/main/left-pad", buildNpmPublishBody("left-pad", "1.2.0", "v3")},
		{"publish new package", http.MethodPut, "/npm/main/right-pad", buildNpmPublishBody("right-pad", "1.0.0", "v1")},
		{"deprecate", http.MethodPut, "/npm/main/left-pad", deprecateBody},
		{"dist-tag add", http.MethodPut, "/npm/main/-/package/left-pad/dist-tags/beta", []byte(`"1.0.0"`)},
		{"dist-tag rm", http.MethodDelete, "/npm/main/-/package/left-pad/dist-tags/latest", nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := doNpmRequest(router, tc.method, tc.path, "kurra_test", tc.body)
			if rec.Code != http.StatusForbidden {
				t.Fatalf("status = %d, want 403 (body: %s)", rec.Code, rec.Body.String())
			}
			var body map[string]string
			if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || body["error"] == "" {
				t.Fatalf("want a JSON {\"error\": ...} body, got %q", rec.Body.String())
			}
			if body["code"] != api.CodeQuotaExceeded {
				t.Fatalf("code = %q, want %q", body["code"], api.CodeQuotaExceeded)
			}
		})
	}

	if _, err := packages.GetVersion(t.Context(), "t1", hostedID, "left-pad", "1.2.0"); err == nil {
		t.Fatal("a refused publish stored a version")
	}
	if _, err := packages.GetPackage(t.Context(), "t1", hostedID, "right-pad"); err == nil {
		t.Fatal("a refused publish created a package")
	}
	v, err := packages.GetVersion(t.Context(), "t1", hostedID, "left-pad", "1.0.0")
	if err != nil || v.Deprecated != "" {
		t.Fatalf("a refused deprecate changed the version: %+v, %v", v, err)
	}
	pkg, _ := packages.GetPackage(t.Context(), "t1", hostedID, "left-pad")
	if _, ok := pkg.DistTags["beta"]; ok || pkg.DistTags["latest"] != "1.1.0" {
		t.Fatalf("a refused dist-tag write changed the tags: %v", pkg.DistTags)
	}
}

// A lapsed tenant keeps reading what it published: packument, tarball and
// dist-tag listing.
func TestNpmPublish_LapsedOrgCanStillReadAlreadyPublishedPackage(t *testing.T) {
	deps, _ := newNpmPublishTestDeps(t)
	router := api.NewRouter(deps)
	doNpmRequest(router, http.MethodPut, "/npm/main/left-pad", "kurra_test", buildNpmPublishBody("left-pad", "1.0.0", "v1"))
	lapse(deps)

	for _, path := range []string{
		"/npm/main/left-pad",
		"/npm/main/left-pad/-/left-pad-1.0.0.tgz",
		"/npm/main/-/package/left-pad/dist-tags",
	} {
		rec := doNpmRequest(router, http.MethodGet, path, "kurra_test", nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s status = %d, want 200 (body: %s)", path, rec.Code, rec.Body.String())
		}
	}
}

// A lapsed tenant can still unpublish, both the whole package and one of
// several versions.
func TestNpmUnpublish_LapsedOrgCanStillUnpublish(t *testing.T) {
	deps, packages := newNpmPublishTestDeps(t)
	router := api.NewRouter(deps)
	doNpmRequest(router, http.MethodPut, "/npm/main/left-pad", "kurra_test", buildNpmPublishBody("left-pad", "1.0.0", "v1"))
	doNpmRequest(router, http.MethodPut, "/npm/main/left-pad", "kurra_test", buildNpmPublishBody("left-pad", "1.1.0", "v2"))
	doNpmRequest(router, http.MethodPut, "/npm/main/right-pad", "kurra_test", buildNpmPublishBody("right-pad", "1.0.0", "v1"))
	lapse(deps)

	body, _ := json.Marshal(map[string]any{
		"_id":       "left-pad",
		"name":      "left-pad",
		"dist-tags": map[string]string{"latest": "1.1.0"},
		"versions":  map[string]any{"1.1.0": map[string]any{"name": "left-pad", "version": "1.1.0"}},
	})
	rec := doNpmRequest(router, http.MethodPut, "/npm/main/left-pad/-rev/"+currentRev(t, router, "left-pad"), tokenAdmin, body)
	if rec.Code != http.StatusOK {
		t.Fatalf("unpublish one version status = %d, want 200 (body: %s)", rec.Code, rec.Body.String())
	}
	if _, err := packages.GetVersion(t.Context(), "t1", hostedID, "left-pad", "1.0.0"); err == nil {
		t.Fatal("expected 1.0.0 to be unpublished")
	}

	rec = doNpmRequest(router, http.MethodDelete, "/npm/main/right-pad/-rev/"+currentRev(t, router, "right-pad"), tokenAdmin, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("unpublish package status = %d, want 200 (body: %s)", rec.Code, rec.Body.String())
	}
	if rec := doNpmRequest(router, http.MethodGet, "/npm/main/right-pad", "kurra_test", nil); rec.Code != http.StatusNotFound {
		t.Fatalf("right-pad after unpublish: status = %d, want 404", rec.Code)
	}
}

func (f *fakeTokenStore) LastUsedForUsers(ctx context.Context, tenantID string, userIDs []string) (map[string]time.Time, error) {
	return nil, nil
}
