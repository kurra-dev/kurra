package helmvirtual

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"mime/multipart"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/entitlement"
	"github.com/kurra-dev/kurra/internal/helmchart"
	"github.com/kurra-dev/kurra/internal/helmregistry"
	"github.com/kurra-dev/kurra/internal/manifesttag"
	"github.com/kurra-dev/kurra/internal/org"
	"github.com/kurra-dev/kurra/internal/ratelimit"
	"github.com/kurra-dev/kurra/internal/rbac/rbactest"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/storage"
	"github.com/kurra-dev/kurra/internal/storage/memstore"
	"github.com/kurra-dev/kurra/internal/tenancy"
	"github.com/kurra-dev/kurra/internal/upstream"
	"github.com/kurra-dev/kurra/internal/usage"
)

// This file collects test fixtures shared across oci_test.go,
// classic_test.go, gc_test.go, sync_test.go, and quota_test.go — ported
// from kurra's own internal/api/helmregistry_*_test.go, plus a few small
// local replacements (fakeTokenStore, fakeUsageStore, fakeUpstreamStore)
// for fixtures that lived in kurra's internal/api/oci_test.go, which this
// package can no longer reach directly.

// fakeHelmRegistryStore is an in-memory helmregistry.Store, keyed by
// hostname and id.
type fakeHelmRegistryStore struct {
	byHostname map[string]helmregistry.Registry
	byID       map[string]helmregistry.Registry
}

func newFakeHelmRegistryStore() *fakeHelmRegistryStore {
	return &fakeHelmRegistryStore{
		byHostname: make(map[string]helmregistry.Registry),
		byID:       make(map[string]helmregistry.Registry),
	}
}

func (f *fakeHelmRegistryStore) CreateRegistry(ctx context.Context, tenantID, name, hostname string) (helmregistry.Registry, error) {
	if _, ok := f.byHostname[hostname]; ok {
		return helmregistry.Registry{}, helmregistry.ErrHostnameTaken
	}
	r := helmregistry.Registry{ID: fmt.Sprintf("r%d", len(f.byID)+1), TenantID: tenantID, Name: name, Hostname: hostname}
	f.byHostname[hostname] = r
	f.byID[r.ID] = r
	return r, nil
}

func (f *fakeHelmRegistryStore) GetRegistry(ctx context.Context, tenantID, id string) (helmregistry.Registry, error) {
	r, ok := f.byID[id]
	if !ok || r.TenantID != tenantID {
		return helmregistry.Registry{}, helmregistry.ErrNotFound
	}
	return r, nil
}

func (f *fakeHelmRegistryStore) GetRegistryByHostname(ctx context.Context, hostname string) (helmregistry.Registry, error) {
	r, ok := f.byHostname[hostname]
	if !ok {
		return helmregistry.Registry{}, helmregistry.ErrNotFound
	}
	return r, nil
}

func (f *fakeHelmRegistryStore) ListRegistries(ctx context.Context, tenantID string) ([]helmregistry.Registry, error) {
	var out []helmregistry.Registry
	for _, r := range f.byID {
		if r.TenantID == tenantID {
			out = append(out, r)
		}
	}
	return out, nil
}

func (f *fakeHelmRegistryStore) DeleteRegistry(ctx context.Context, tenantID, id string) error {
	r, ok := f.byID[id]
	if !ok || r.TenantID != tenantID {
		return helmregistry.ErrNotFound
	}
	delete(f.byID, id)
	delete(f.byHostname, r.Hostname)
	return nil
}

// fakeManifestTagStore is an in-memory manifesttag.Store. Guarded by a
// mutex — unlike the real postgres.Store, a bare map isn't safe for the
// concurrent access it actually gets: gc.go/sync.go's GC and catalog-sync
// passes run in a goroutine detached from the request that triggered
// them, so a test that fires two of those in close succession (e.g.
// overwriting a chart version twice) genuinely races two goroutines
// against this map without one.
type fakeManifestTagStore struct {
	mu   sync.Mutex
	tags map[string]manifesttag.Tag // key: registryID/repository/tag
}

func newFakeManifestTagStore() *fakeManifestTagStore {
	return &fakeManifestTagStore{tags: make(map[string]manifesttag.Tag)}
}

func tagKey(registryID, repository, tag string) string {
	return registryID + "/" + repository + "/" + tag
}

func (f *fakeManifestTagStore) UpsertTag(ctx context.Context, registryID, repository, tag, digest, mediaType string, sizeBytes int64) (manifesttag.Tag, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	t := manifesttag.Tag{RegistryID: registryID, Repository: repository, TagName: tag, Digest: digest, MediaType: mediaType, SizeBytes: sizeBytes}
	f.tags[tagKey(registryID, repository, tag)] = t
	return t, nil
}

func (f *fakeManifestTagStore) ResolveTag(ctx context.Context, registryID, repository, tag string) (manifesttag.Tag, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	t, ok := f.tags[tagKey(registryID, repository, tag)]
	if !ok {
		return manifesttag.Tag{}, manifesttag.ErrNotFound
	}
	return t, nil
}

func (f *fakeManifestTagStore) ListTags(ctx context.Context, registryID string) ([]manifesttag.Tag, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []manifesttag.Tag
	for _, t := range f.tags {
		if t.RegistryID == registryID {
			out = append(out, t)
		}
	}
	return out, nil
}

func (f *fakeManifestTagStore) DeleteTag(ctx context.Context, registryID, repository, tag string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	key := tagKey(registryID, repository, tag)
	if _, ok := f.tags[key]; !ok {
		return manifesttag.ErrNotFound
	}
	delete(f.tags, key)
	return nil
}

// fakeHelmChartStore is an in-memory helmchart.Store, keyed by
// registryID/name/version. Guarded by a mutex for the same reason
// fakeManifestTagStore is — see its doc comment.
type fakeHelmChartStore struct {
	mu     sync.Mutex
	charts map[string]helmchart.Chart
}

func newFakeHelmChartStore() *fakeHelmChartStore {
	return &fakeHelmChartStore{charts: make(map[string]helmchart.Chart)}
}

func chartKey(registryID, name, version string) string {
	return registryID + "/" + name + "/" + version
}

func (f *fakeHelmChartStore) UpsertChart(ctx context.Context, registryID string, md helmchart.Metadata, contentDigest string, sizeBytes int64) (helmchart.Chart, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	c := helmchart.Chart{
		RegistryID: registryID, Name: md.Name, Version: md.Version,
		ContentDigest: contentDigest, SizeBytes: sizeBytes,
		AppVersion: md.AppVersion, Description: md.Description, Metadata: md.Rest,
	}
	f.charts[chartKey(registryID, md.Name, md.Version)] = c
	return c, nil
}

func (f *fakeHelmChartStore) GetChart(ctx context.Context, registryID, name, version string) (helmchart.Chart, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	c, ok := f.charts[chartKey(registryID, name, version)]
	if !ok {
		return helmchart.Chart{}, helmchart.ErrNotFound
	}
	return c, nil
}

func (f *fakeHelmChartStore) ListCharts(ctx context.Context, registryID string) ([]helmchart.Chart, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []helmchart.Chart
	for _, c := range f.charts {
		if c.RegistryID == registryID {
			out = append(out, c)
		}
	}
	return out, nil
}

func (f *fakeHelmChartStore) DeleteChart(ctx context.Context, registryID, name, version string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	key := chartKey(registryID, name, version)
	if _, ok := f.charts[key]; !ok {
		return helmchart.ErrNotFound
	}
	delete(f.charts, key)
	return nil
}

// fakeTokenStore/fakeUsageStore are the same minimal shape kurra's own
// internal/api test suite uses (see internal/api/oci_test.go) — local
// copies since api.Deps/NewRouter/NewHostRouter are the real seam between
// this package and kurra's, not its private test fixtures.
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

// fakeUpstreamStore mirrors kurra's own internal/api/oci_test.go fixture
// of the same name — needed here only for TestHostnameQuota_* exercising
// api.HostnameQuotaOK's shared upstreams+helm-registries count.
type fakeUpstreamStore struct {
	byHostname map[string]upstream.Upstream
}

func newFakeUpstreamStore() *fakeUpstreamStore {
	return &fakeUpstreamStore{byHostname: make(map[string]upstream.Upstream)}
}

func (f *fakeUpstreamStore) CreateUpstream(ctx context.Context, tenantID, name, hostname, upstreamHost, ecosystem string) (upstream.Upstream, error) {
	u := upstream.Upstream{ID: "u1", TenantID: tenantID, Name: name, Hostname: hostname, UpstreamHost: upstreamHost, Ecosystem: ecosystem}
	f.byHostname[hostname] = u
	return u, nil
}

func (f *fakeUpstreamStore) GetUpstreamByHostname(ctx context.Context, hostname string) (upstream.Upstream, error) {
	u, ok := f.byHostname[hostname]
	if !ok {
		return upstream.Upstream{}, upstream.ErrNotFound
	}
	return u, nil
}

func (f *fakeUpstreamStore) GetUpstream(ctx context.Context, tenantID, id string) (upstream.Upstream, error) {
	for _, u := range f.byHostname {
		if u.ID == id && u.TenantID == tenantID {
			return u, nil
		}
	}
	return upstream.Upstream{}, upstream.ErrNotFound
}

// ListUpstreams ignores filter.Cursor/Limit and returns everything in
// one page — this fixture exists only for TestHostnameQuota_*'s count
// check (see the type doc above), never for exercising real pagination.
func (f *fakeUpstreamStore) ListUpstreams(ctx context.Context, tenantID string, filter upstream.ListFilter) (upstream.UpstreamPage, error) {
	var out []upstream.Upstream
	for _, u := range f.byHostname {
		if u.TenantID == tenantID {
			out = append(out, u)
		}
	}
	return upstream.UpstreamPage{Records: out}, nil
}

func (f *fakeUpstreamStore) CountUpstreams(ctx context.Context, tenantID string) (int, error) {
	n := 0
	for _, u := range f.byHostname {
		if u.TenantID == tenantID {
			n++
		}
	}
	return n, nil
}

func (f *fakeUpstreamStore) DeleteUpstream(ctx context.Context, tenantID, id string) error {
	return nil
}

// fakeTenancyStore is an in-memory tenancy.Store, just enough to exercise
// api.HostnameQuotaOK — every method beyond GetTenant is unused by these
// tests and returns a zero value.
type fakeTenancyStore struct {
	tenants map[string]tenancy.Tenant
}

func newFakeTenancyStore(tenants ...tenancy.Tenant) *fakeTenancyStore {
	s := &fakeTenancyStore{tenants: make(map[string]tenancy.Tenant)}
	for _, t := range tenants {
		s.tenants[t.ID] = t
	}
	return s
}

func (f *fakeTenancyStore) CreateTenant(ctx context.Context, organizationID, name, slug string) (tenancy.Tenant, error) {
	return tenancy.Tenant{}, nil
}
func (f *fakeTenancyStore) GetTenant(ctx context.Context, id string) (tenancy.Tenant, error) {
	t, ok := f.tenants[id]
	if !ok {
		return tenancy.Tenant{}, tenancy.ErrNotFound
	}
	return t, nil
}
func (f *fakeTenancyStore) GetTenantBySlug(ctx context.Context, slug string) (tenancy.Tenant, error) {
	for _, t := range f.tenants {
		if t.Slug == slug {
			return t, nil
		}
	}
	return tenancy.Tenant{}, tenancy.ErrNotFound
}
func (f *fakeTenancyStore) CountTenants(ctx context.Context) (int, error) { return len(f.tenants), nil }
func (f *fakeTenancyStore) CountTenantsForOrg(ctx context.Context, organizationID string) (int, error) {
	n := 0
	for _, t := range f.tenants {
		if t.OrganizationID == organizationID {
			n++
		}
	}
	return n, nil
}
func (f *fakeTenancyStore) SetTenantSettings(ctx context.Context, id string, settings map[string]any) error {
	return nil
}
func (f *fakeTenancyStore) CreateUser(ctx context.Context, tenantID, email string) (tenancy.User, error) {
	return tenancy.User{}, nil
}
func (f *fakeTenancyStore) GetUser(ctx context.Context, id string) (tenancy.User, error) {
	return tenancy.User{}, tenancy.ErrNotFound
}
func (f *fakeTenancyStore) ListUsers(ctx context.Context, tenantID string, filter tenancy.UserListFilter) (tenancy.UserPage, error) {
	return tenancy.UserPage{}, nil
}
func (f *fakeTenancyStore) AddMembership(ctx context.Context, userID, tenantID string, role tenancy.Role) (tenancy.Membership, error) {
	return tenancy.Membership{}, nil
}
func (f *fakeTenancyStore) GetMembership(ctx context.Context, userID, tenantID string) (tenancy.Membership, error) {
	return tenancy.Membership{}, nil
}
func (f *fakeTenancyStore) RemoveMembership(ctx context.Context, userID, tenantID string) error {
	return nil
}
func (f *fakeTenancyStore) DeleteUser(ctx context.Context, id string) error {
	return nil
}

// The six methods below were added to tenancy.Store by later,
// unrelated org/tenant CRUD and self-signup work — stubbed here purely
// to satisfy the interface (same "unused by these tests, zero value"
// posture as every method above besides GetTenant), not exercised by
// anything in this package's test suite.
func (f *fakeTenancyStore) ListTenantsForOrg(ctx context.Context, organizationID string, filter tenancy.TenantListFilter) (tenancy.TenantPage, error) {
	return tenancy.TenantPage{}, nil
}
func (f *fakeTenancyStore) UpdateTenant(ctx context.Context, id, name string) (tenancy.Tenant, error) {
	return tenancy.Tenant{}, nil
}
func (f *fakeTenancyStore) DeleteTenant(ctx context.Context, id string) error { return nil }
func (f *fakeTenancyStore) ListOrganizationsForUser(ctx context.Context, userID string, filter tenancy.OrganizationListFilter) (tenancy.OrganizationPage, error) {
	return tenancy.OrganizationPage{}, nil
}
func (f *fakeTenancyStore) ListSwitchableTenants(ctx context.Context, organizationID, email string, filter tenancy.TenantListFilter) (tenancy.TenantPage, error) {
	return tenancy.TenantPage{}, nil
}
func (f *fakeTenancyStore) ListTenantsForUserInOrg(ctx context.Context, userID, organizationID string, filter tenancy.TenantListFilter) (tenancy.TenantPage, error) {
	return tenancy.TenantPage{}, nil
}
func (f *fakeTenancyStore) GetUserByEmail(ctx context.Context, tenantID, email string) (tenancy.User, error) {
	return tenancy.User{}, tenancy.ErrNotFound
}

// ListOrgMembers/CreateInvite/ListInvites/RevokeInvite/
// FindPendingInviteByLogin/ConsumeInvite are unexercised by these
// tests — minimal stubs to satisfy tenancy.Store, not a real invite
// fixture.
func (f *fakeTenancyStore) ListOrgMembers(ctx context.Context, organizationID string) ([]tenancy.OrgMember, error) {
	return nil, nil
}
func (f *fakeTenancyStore) CreateInvite(ctx context.Context, tenantID, githubLogin string, role tenancy.Role, invitedBy string) (tenancy.Invite, error) {
	return tenancy.Invite{}, nil
}
func (f *fakeTenancyStore) ListInvites(ctx context.Context, tenantID string) ([]tenancy.Invite, error) {
	return nil, nil
}
func (f *fakeTenancyStore) RevokeInvite(ctx context.Context, tenantID, inviteID string) error {
	return tenancy.ErrNotFound
}
func (f *fakeTenancyStore) FindPendingInviteByLogin(ctx context.Context, githubLogin string) (tenancy.Invite, error) {
	return tenancy.Invite{}, tenancy.ErrNotFound
}
func (f *fakeTenancyStore) ConsumeInvite(ctx context.Context, inviteID string) error {
	return tenancy.ErrNotFound
}

var _ tenancy.Store = (*fakeTenancyStore)(nil)

// fakeOrgStore satisfies org.Store minimally — unused by these tests
// beyond being a non-nil Deps.Org.
type fakeOrgStore struct{}

func (fakeOrgStore) CreateOrganization(ctx context.Context, name string) (org.Organization, error) {
	return org.Organization{}, nil
}
func (fakeOrgStore) GetOrganization(ctx context.Context, id string) (org.Organization, error) {
	return org.Organization{}, nil
}
func (fakeOrgStore) SetSettings(ctx context.Context, id string, settings map[string]any) error {
	return nil
}

// UpdateOrganization/DeleteOrganization were added by later, unrelated
// org/tenant CRUD work — stubbed here purely to satisfy the interface,
// same posture as fakeTenancyStore's own trailing stubs above.
func (fakeOrgStore) UpdateOrganization(ctx context.Context, id, name string) (org.Organization, error) {
	return org.Organization{}, nil
}
func (fakeOrgStore) DeleteOrganization(ctx context.Context, id string) error { return nil }

// fakeEntitlement grants only the hosted-registry feature when licensed, so
// a handler checking any other feature reads as unlicensed.
type fakeEntitlement struct{ licensed bool }

func (f *fakeEntitlement) LimitsFor(ctx context.Context, organizationID string) (entitlement.Limits, error) {
	return entitlement.Limits{}, nil
}

func (f *fakeEntitlement) HasFeature(ctx context.Context, organizationID string, feature entitlement.Feature) (bool, error) {
	return f.licensed && feature == entitlement.FeatureHostedRegistry, nil
}

var _ org.Store = fakeOrgStore{}

// newHelmRegistryTestDeps builds Deps for a push-capable principal
// against a virtual Helm registry. Wires a real PermissionResolver
// (rbactest's fixture, mirroring the seeded system-role catalog) —
// HasPermission fails closed with no resolver, so every RequireAdminPermission-gated
// route registered by RegisterAdminRoutes would otherwise deny regardless
// of the token's role.
func newHelmRegistryTestDeps(t *testing.T) (Deps, *fakeHelmRegistryStore, *fakeManifestTagStore) {
	t.Helper()
	store := memstore.New()
	reg := registry.NewManager()
	registries := newFakeHelmRegistryStore()
	tags := newFakeManifestTagStore()

	deps := Deps{
		Deps: api.Deps{
			Registry: reg,
			Gateway:  cache.New(reg, store),
			Tokens: &fakeTokenStore{
				validToken: "cg_test",
				// RoleID set too — resolvePrincipalPermissions resolves
				// by RoleID, and rbactest's system-role
				// "id" is just the role's name (see its doc).
				principal: auth.Principal{TenantID: "t1", Role: tenancy.RoleMember, RoleID: string(tenancy.RoleMember)},
			},
			PermissionResolver:   api.NewPermissionResolver(rbactest.NewStore(), nil),
			Usage:                &fakeUsageStore{},
			RateLimitTokens:      ratelimit.NewTokenBucket(),
			RateLimitConcurrency: ratelimit.NewConcurrencyLimiter(),
			PresignTTL:           time.Minute,
			Entitlement:          &fakeEntitlement{licensed: true},
		},
		HelmRegistries: registries,
		ManifestTags:   tags,
	}
	return deps, registries, tags
}

// apiDeps builds the api.Deps that api.NewRouter/api.NewHostRouter need
// from the current state of deps — including a fresh Hosted wrapping
// deps and an ExtendRoutes hook registering the admin CRUD routes, so
// mutations made to deps (e.g. deps.HelmCharts = ...) after
// newHelmRegistryTestDeps returns are reflected. Mirrors how cmd/kurra's
// production wiring constructs the Hosted once every real store is
// known.
func apiDeps(deps Deps) api.Deps {
	ext := NewHosted(deps)
	// So api.HostnameQuotaOK — called from inside the admin handlers via
	// deps.Deps — sees a working HelmHosted too.
	deps.Deps.HelmHosted = ext

	out := deps.Deps
	out.ExtendRoutes = func(engine *gin.Engine, admin *gin.RouterGroup, _ api.Deps) {
		RegisterAdminRoutes(admin, deps)
	}
	return out
}

// adminTokenFor overrides deps.Tokens with a RoleAdmin principal —
// creating an /upstreams or /helm-registries row is gated at RoleAdmin,
// unlike newHelmRegistryTestDeps' default RoleMember (push-capable)
// principal.
func adminTokenFor(deps *Deps) {
	deps.Tokens = &fakeTokenStore{
		validToken: "cg_test",
		principal:  auth.Principal{TenantID: "t1", Role: tenancy.RoleAdmin, RoleID: string(tenancy.RoleAdmin)},
	}
}

// registerFakeHelmRegistry seeds registries with a registry reachable at
// "charts.test", id "r1", tenant t1 — the fixed shape every test in this
// package uses.
func registerFakeHelmRegistry(t *testing.T, registries *fakeHelmRegistryStore) helmregistry.Registry {
	t.Helper()
	r, err := registries.CreateRegistry(context.Background(), "t1", "internal-charts", "charts.test")
	if err != nil {
		t.Fatalf("CreateRegistry: %v", err)
	}
	return r
}

// buildTestChartArchive builds a minimal gzipped tar containing
// "mychart/Chart.yaml" — the shape `helm package` produces.
func buildTestChartArchive(t *testing.T, chartYAML string) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	hdr := &tar.Header{Name: "mychart/Chart.yaml", Mode: 0o644, Size: int64(len(chartYAML)), Typeflag: tar.TypeReg}
	if err := tw.WriteHeader(hdr); err != nil {
		t.Fatalf("WriteHeader: %v", err)
	}
	if _, err := tw.Write([]byte(chartYAML)); err != nil {
		t.Fatalf("Write: %v", err)
	}
	if err := tw.Close(); err != nil {
		t.Fatalf("tar Close: %v", err)
	}
	if err := gz.Close(); err != nil {
		t.Fatalf("gzip Close: %v", err)
	}
	return buf.Bytes()
}

// multipartChartBody builds a multipart/form-data body with a "chart"
// file field, mirroring what a real chart-upload client sends.
func multipartChartBody(t *testing.T, filename string, content []byte) (*bytes.Buffer, string) {
	t.Helper()
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	fw, err := w.CreateFormFile("chart", filename)
	if err != nil {
		t.Fatalf("CreateFormFile: %v", err)
	}
	if _, err := fw.Write(content); err != nil {
		t.Fatalf("Write: %v", err)
	}
	if err := w.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	return &buf, w.FormDataContentType()
}

func mustPutDirect(t *testing.T, deps Deps, principal auth.Principal, repoOrName, path, content string) {
	t.Helper()
	art := registry.Artifact{Ecosystem: "helm", Name: repoOrName, Path: path, UpstreamID: "r1"}
	if _, err := deps.Gateway.PutDirect(context.Background(), principal, art, bytes.NewBufferString(content)); err != nil {
		t.Fatalf("PutDirect(%s): %v", path, err)
	}
}

func assertGone(t *testing.T, deps Deps, principal auth.Principal, registryID, repoOrName, path string) {
	t.Helper()
	art := registry.Artifact{Ecosystem: "helm", Name: repoOrName, Path: path, UpstreamID: registryID}
	if _, err := deps.Gateway.GetDirect(context.Background(), principal, art); !errors.Is(err, storage.ErrNotFound) {
		t.Fatalf("expected %s to be gone (storage.ErrNotFound), got %v", path, err)
	}
}

func assertPresent(t *testing.T, deps Deps, principal auth.Principal, repoOrName, path string) {
	t.Helper()
	art := registry.Artifact{Ecosystem: "helm", Name: repoOrName, Path: path, UpstreamID: "r1"}
	rc, err := deps.Gateway.GetDirect(context.Background(), principal, art)
	if err != nil {
		t.Fatalf("expected %s to still be present, got %v", path, err)
	}
	_ = rc.Close()
}

// waitForGone polls up to ~1s for a fire-and-forget GC goroutine to
// finish deleting art — the async paths' GC runs detached from the
// request, so there's no synchronous signal to wait on instead.
func waitForGone(t *testing.T, deps Deps, principal auth.Principal, art registry.Artifact) {
	t.Helper()
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		if _, err := deps.Gateway.GetDirect(context.Background(), principal, art); errors.Is(err, storage.ErrNotFound) {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("expected %s to eventually be GC'd, still present after 1s", art.Path)
}

func gcTestDigest(b byte) string {
	return "sha256:" + strings.Repeat(fmt.Sprintf("%02x", b), 32)
}

func gcTestManifest(blobDigests ...string) string {
	var layers []string
	for _, d := range blobDigests {
		layers = append(layers, fmt.Sprintf(`{"digest":%q,"size":1}`, d))
	}
	return fmt.Sprintf(`{"schemaVersion":2,"config":{"digest":%q,"size":1},"layers":[%s]}`,
		blobDigests[0], strings.Join(layers[1:], ","))
}

func gcTestManifestWithChartContentLayer(digest string) string {
	return `{"schemaVersion":2,"config":{"digest":"sha256:` + digest[7:] + `cfg"},"layers":[{"mediaType":"` + helmChartContentMediaType + `","digest":"` + digest + `"}]}`
}

func mustResolveTagDigest(t *testing.T, tags *fakeManifestTagStore, registryID, repo, tag string) string {
	t.Helper()
	got, err := tags.ResolveTag(context.Background(), registryID, repo, tag)
	if err != nil {
		t.Fatalf("ResolveTag: %v", err)
	}
	return got.Digest
}

func (f *fakeTokenStore) LastUsedForUsers(ctx context.Context, tenantID string, userIDs []string) (map[string]time.Time, error) {
	return nil, nil
}
