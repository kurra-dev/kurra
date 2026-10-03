package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/aptupstream"
	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/entitlement"
	"github.com/kurra-dev/kurra/internal/health"
	"github.com/kurra-dev/kurra/internal/org"
	"github.com/kurra-dev/kurra/internal/rbac/rbactest"
	"github.com/kurra-dev/kurra/internal/session"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

func adminJSONBody(v any) *bytes.Reader {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return bytes.NewReader(b)
}

// fakeEntitlementChecker is a minimal entitlement.Checker for exercising
// the MaxTenants/MaxUpstreams override call sites without a real license.
// features is nil-safe (a nil map reports every feature false), matching
// entitlement.Static{}'s own always-false posture when a test doesn't
// care about feature gating specifically.
type fakeEntitlementChecker struct {
	limits   entitlement.Limits
	features map[entitlement.Feature]bool
	err      error
}

func (f *fakeEntitlementChecker) LimitsFor(ctx context.Context, organizationID string) (entitlement.Limits, error) {
	return f.limits, f.err
}

func (f *fakeEntitlementChecker) HasFeature(ctx context.Context, organizationID string, feature entitlement.Feature) (bool, error) {
	if f.err != nil {
		return false, f.err
	}
	return f.features[feature], nil
}

// fakeAdminOrgStore is a minimal org.Store backing createOrgTenantHandler's
// GetOrganization lookup.
type fakeAdminOrgStore struct {
	organizations map[string]org.Organization
}

func (f *fakeAdminOrgStore) CreateOrganization(ctx context.Context, name string) (org.Organization, error) {
	return org.Organization{}, nil
}

func (f *fakeAdminOrgStore) GetOrganization(ctx context.Context, id string) (org.Organization, error) {
	o, ok := f.organizations[id]
	if !ok {
		return org.Organization{}, org.ErrNotFound
	}
	return o, nil
}

func (f *fakeAdminOrgStore) SetSettings(ctx context.Context, id string, settings map[string]any) error {
	return nil
}

func (f *fakeAdminOrgStore) UpdateOrganization(ctx context.Context, id, name string) (org.Organization, error) {
	o, ok := f.organizations[id]
	if !ok {
		return org.Organization{}, org.ErrNotFound
	}
	o.Name = name
	f.organizations[id] = o
	return o, nil
}

func (f *fakeAdminOrgStore) DeleteOrganization(ctx context.Context, id string) error {
	if _, ok := f.organizations[id]; !ok {
		return org.ErrNotFound
	}
	delete(f.organizations, id)
	return nil
}

// fakeAdminTenancyStore is a minimal tenancy.Store backing
// createOrgTenantHandler/HostnameQuotaOK's tenant lookups/counts.
type fakeAdminTenancyStore struct {
	tenants       map[string]tenancy.Tenant
	tenantsPerOrg int // CountTenantsForOrg always returns this, regardless of organizationID
	users         map[string]tenancy.User
	// orgsByUser backs ListOrganizationsForUser — keyed by userID, so a
	// test can wire up whatever a given principal should see without
	// this fake needing to fake a real membership-join query.
	orgsByUser map[string][]org.Organization
	// memberships backs GetMembership/ListTenantsForUserInOrg — keyed
	// "userID|tenantID", real presence/absence (not a stub), so tests
	// can exercise the "reached via direct Membership, no per-tenant
	// tenancy.User row" path createTenantSessionHandler's doc describes.
	memberships map[string]bool
	// invites backs CreateInvite/ListInvites/RevokeInvite/
	// FindPendingInviteByLogin — a real in-memory set (not stubs) so
	// invites_test.go can exercise the duplicate-pending-invite 409 and
	// tenant-isolation cases for real, keyed by invite id.
	invites map[string]tenancy.Invite
}

func (f *fakeAdminTenancyStore) CreateTenant(ctx context.Context, organizationID, name, slug string) (tenancy.Tenant, error) {
	return tenancy.Tenant{ID: "new-tenant", OrganizationID: organizationID, Name: name, Slug: slug}, nil
}

func (f *fakeAdminTenancyStore) GetTenant(ctx context.Context, id string) (tenancy.Tenant, error) {
	t, ok := f.tenants[id]
	if !ok {
		return tenancy.Tenant{}, tenancy.ErrNotFound
	}
	return t, nil
}

func (f *fakeAdminTenancyStore) GetTenantBySlug(ctx context.Context, slug string) (tenancy.Tenant, error) {
	for _, t := range f.tenants {
		if t.Slug == slug {
			return t, nil
		}
	}
	return tenancy.Tenant{}, tenancy.ErrNotFound
}

func (f *fakeAdminTenancyStore) CountTenants(ctx context.Context) (int, error) {
	return len(f.tenants), nil
}

func (f *fakeAdminTenancyStore) CountTenantsForOrg(ctx context.Context, organizationID string) (int, error) {
	return f.tenantsPerOrg, nil
}

func (f *fakeAdminTenancyStore) SetTenantSettings(ctx context.Context, id string, settings map[string]any) error {
	return nil
}

func (f *fakeAdminTenancyStore) UpdateTenant(ctx context.Context, id, name string) (tenancy.Tenant, error) {
	t, ok := f.tenants[id]
	if !ok {
		return tenancy.Tenant{}, tenancy.ErrNotFound
	}
	t.Name = name
	f.tenants[id] = t
	return t, nil
}

func (f *fakeAdminTenancyStore) DeleteTenant(ctx context.Context, id string) error {
	if _, ok := f.tenants[id]; !ok {
		return tenancy.ErrNotFound
	}
	delete(f.tenants, id)
	return nil
}

func (f *fakeAdminTenancyStore) ListOrganizationsForUser(ctx context.Context, userID string, filter tenancy.OrganizationListFilter) (tenancy.OrganizationPage, error) {
	return tenancy.OrganizationPage{Records: f.orgsByUser[userID]}, nil
}

func (f *fakeAdminTenancyStore) ListTenantsForUserInOrg(ctx context.Context, userID, organizationID string, filter tenancy.TenantListFilter) (tenancy.TenantPage, error) {
	var out []tenancy.Tenant
	for _, t := range f.tenants {
		if t.OrganizationID != organizationID {
			continue
		}
		if f.memberships[userID+"|"+t.ID] {
			out = append(out, t)
		}
	}
	return tenancy.TenantPage{Records: out}, nil
}

// ListOrgMembers mirrors the real postgres join well enough for this
// fake's own tests: group f.users (organization-scoped, see
// tenancy.User's doc) by email, then for every tenant in organizationID
// attach a (tenant, role) pair when f.memberships shows a live
// membership — presence in f.memberships means RoleAdmin (this fake
// never models more than one role).
func (f *fakeAdminTenancyStore) ListOrgMembers(ctx context.Context, organizationID string) ([]tenancy.OrgMember, error) {
	byEmail := make(map[string]*tenancy.OrgMember)
	var order []string
	for _, u := range f.users {
		if u.OrganizationID != organizationID {
			continue
		}
		m, ok := byEmail[u.Email]
		if !ok {
			m = &tenancy.OrgMember{Email: u.Email}
			byEmail[u.Email] = m
			order = append(order, u.Email)
		}
		for _, t := range f.tenants {
			if t.OrganizationID != organizationID {
				continue
			}
			if f.memberships[u.ID+"|"+t.ID] {
				m.Tenants = append(m.Tenants, tenancy.OrgMemberTenant{
					TenantID: t.ID, TenantName: t.Name, UserID: u.ID, Role: tenancy.RoleAdmin,
				})
			}
		}
	}
	out := make([]tenancy.OrgMember, 0, len(order))
	for _, email := range order {
		out = append(out, *byEmail[email])
	}
	return out, nil
}

func (f *fakeAdminTenancyStore) ListTenantsForOrg(ctx context.Context, organizationID string, filter tenancy.TenantListFilter) (tenancy.TenantPage, error) {
	var out []tenancy.Tenant
	for _, t := range f.tenants {
		if t.OrganizationID == organizationID {
			out = append(out, t)
		}
	}
	return tenancy.TenantPage{Records: out}, nil
}

func (f *fakeAdminTenancyStore) GetUserByEmail(ctx context.Context, organizationID, email string) (tenancy.User, error) {
	for _, u := range f.users {
		if u.OrganizationID == organizationID && u.Email == email {
			return u, nil
		}
	}
	return tenancy.User{}, tenancy.ErrNotFound
}

func (f *fakeAdminTenancyStore) CreateUser(ctx context.Context, organizationID, email string) (tenancy.User, error) {
	if f.users == nil {
		f.users = make(map[string]tenancy.User)
	}
	id := "user-" + strconv.Itoa(len(f.users))
	u := tenancy.User{ID: id, OrganizationID: organizationID, Email: email}
	f.users[id] = u
	return u, nil
}
func (f *fakeAdminTenancyStore) GetUser(ctx context.Context, id string) (tenancy.User, error) {
	u, ok := f.users[id]
	if !ok {
		return tenancy.User{}, tenancy.ErrNotFound
	}
	return u, nil
}

// ListUsers is tenant-scoped via f.memberships (a User row is
// organization-scoped now, not reachable through a tenant_id field —
// see tenancy.User's doc), same as the real postgres.Store's memberships
// join.
func (f *fakeAdminTenancyStore) ListUsers(ctx context.Context, tenantID string, filter tenancy.UserListFilter) (tenancy.UserPage, error) {
	var out []tenancy.User
	for _, u := range f.users {
		if f.memberships[u.ID+"|"+tenantID] {
			out = append(out, u)
		}
	}
	return tenancy.UserPage{Records: out}, nil
}
func (f *fakeAdminTenancyStore) AddMembership(ctx context.Context, userID, tenantID string, role tenancy.Role) (tenancy.Membership, error) {
	return tenancy.Membership{}, nil
}
func (f *fakeAdminTenancyStore) GetMembership(ctx context.Context, userID, tenantID string) (tenancy.Membership, error) {
	if !f.memberships[userID+"|"+tenantID] {
		return tenancy.Membership{}, tenancy.ErrNotFound
	}
	return tenancy.Membership{UserID: userID, TenantID: tenantID, Role: tenancy.RoleAdmin}, nil
}
func (f *fakeAdminTenancyStore) RemoveMembership(ctx context.Context, userID, tenantID string) error {
	key := userID + "|" + tenantID
	if !f.memberships[key] {
		return tenancy.ErrNotFound
	}
	delete(f.memberships, key)
	return nil
}
func (f *fakeAdminTenancyStore) DeleteUser(ctx context.Context, id string) error {
	if _, ok := f.users[id]; !ok {
		return tenancy.ErrNotFound
	}
	delete(f.users, id)
	return nil
}

func (f *fakeAdminTenancyStore) CreateInvite(ctx context.Context, tenantID, githubLogin string, role tenancy.Role, invitedBy string) (tenancy.Invite, error) {
	login := strings.ToLower(githubLogin)
	for _, inv := range f.invites {
		if inv.TenantID == tenantID && inv.GitHubLogin == login && inv.ConsumedAt == nil {
			return tenancy.Invite{}, tenancy.ErrInviteAlreadyPending
		}
	}
	if f.invites == nil {
		f.invites = make(map[string]tenancy.Invite)
	}
	id := "invite-" + strconv.Itoa(len(f.invites))
	inv := tenancy.Invite{
		ID:          id,
		TenantID:    tenantID,
		GitHubLogin: login,
		Role:        role,
		InvitedBy:   invitedBy,
		ExpiresAt:   time.Now().Add(tenancy.DefaultInviteExpiry),
		CreatedAt:   time.Now(),
	}
	f.invites[id] = inv
	return inv, nil
}

func (f *fakeAdminTenancyStore) ListInvites(ctx context.Context, tenantID string) ([]tenancy.Invite, error) {
	var out []tenancy.Invite
	for _, inv := range f.invites {
		if inv.TenantID == tenantID && inv.ConsumedAt == nil {
			out = append(out, inv)
		}
	}
	return out, nil
}

func (f *fakeAdminTenancyStore) ConsumeInvite(ctx context.Context, inviteID string) error {
	inv, ok := f.invites[inviteID]
	if !ok || inv.ConsumedAt != nil {
		return tenancy.ErrNotFound
	}
	now := time.Now()
	inv.ConsumedAt = &now
	f.invites[inviteID] = inv
	return nil
}

func (f *fakeAdminTenancyStore) RevokeInvite(ctx context.Context, tenantID, inviteID string) error {
	inv, ok := f.invites[inviteID]
	if !ok || inv.TenantID != tenantID {
		return tenancy.ErrNotFound
	}
	delete(f.invites, inviteID)
	return nil
}

// FindPendingInviteByLogin picks the oldest matching invite when more
// than one tenant has a live pending invite for the same login — same
// deterministic tie-break as the real postgres.Store.
func (f *fakeAdminTenancyStore) FindPendingInviteByLogin(ctx context.Context, githubLogin string) (tenancy.Invite, error) {
	login := strings.ToLower(githubLogin)
	var oldest tenancy.Invite
	found := false
	for _, inv := range f.invites {
		if inv.GitHubLogin != login || inv.ConsumedAt != nil || !inv.ExpiresAt.After(time.Now()) {
			continue
		}
		if !found || inv.CreatedAt.Before(oldest.CreatedAt) {
			oldest = inv
			found = true
		}
	}
	if !found {
		return tenancy.Invite{}, tenancy.ErrNotFound
	}
	return oldest, nil
}

func newListOrgTenantsRequest(orgID string) (*gin.Context, *httptest.ResponseRecorder) {
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/organizations/"+orgID+"/tenants", nil)
	c.Params = gin.Params{{Key: "org_id", Value: orgID}}
	return c, rec
}

func TestListOrgTenantsHandler(t *testing.T) {
	t.Run("lists only tenants belonging to the organization", func(t *testing.T) {
		tenancyStore := &fakeAdminTenancyStore{tenants: map[string]tenancy.Tenant{
			"t1": {ID: "t1", OrganizationID: "org1", Name: "Platform"},
			"t2": {ID: "t2", OrganizationID: "org1", Name: "Data"},
			"t3": {ID: "t3", OrganizationID: "other-org", Name: "Other"},
		}}
		deps := Deps{Tenancy: tenancyStore}

		c, rec := newListOrgTenantsRequest("org1")
		c.Set(principalContextKey, auth.Principal{OrganizationID: "org1"})

		listOrgTenantsHandler(deps)(c)

		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body: %s)", rec.Code, rec.Body.String())
		}
		var got struct {
			Data []tenancy.Tenant `json:"data"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
			t.Fatalf("unmarshal response: %v", err)
		}
		if len(got.Data) != 2 {
			t.Fatalf("got %d tenants, want 2 (%+v)", len(got.Data), got.Data)
		}
	})

	t.Run("rejects a mismatched organization", func(t *testing.T) {
		deps := Deps{Tenancy: &fakeAdminTenancyStore{tenants: map[string]tenancy.Tenant{}}}

		c, rec := newListOrgTenantsRequest("org1")
		c.Set(principalContextKey, auth.Principal{OrganizationID: "other-org"})

		listOrgTenantsHandler(deps)(c)

		if rec.Code != http.StatusForbidden {
			t.Fatalf("status = %d, want 403 (body: %s)", rec.Code, rec.Body.String())
		}
	})
}

func newCreateOrgTenantRequest(orgID string) (*gin.Context, *httptest.ResponseRecorder) {
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/api/v1/organizations/"+orgID+"/tenants", adminJSONBody(map[string]string{"name": "n", "slug": "s"}))
	c.Request.Header.Set("Content-Type", "application/json")
	c.Params = gin.Params{{Key: "org_id", Value: orgID}}
	return c, rec
}

func TestCreateOrgTenantHandler_EntitlementOverridesMaxTenants(t *testing.T) {
	orgStore := &fakeAdminOrgStore{organizations: map[string]org.Organization{"org1": {ID: "org1", MaxTenants: 1}}}

	cases := []struct {
		name          string
		entitlement   *fakeEntitlementChecker
		tenantsPerOrg int
		wantStatus    int
	}{
		{"under org's own MaxTenants, no entitlement", nil, 0, http.StatusCreated},
		{"at org's own MaxTenants, no entitlement", nil, 1, http.StatusForbidden},
		{"entitlement raises the limit above org's own", &fakeEntitlementChecker{limits: entitlement.Limits{MaxTenants: 5}}, 1, http.StatusCreated},
		{"entitlement offers nothing (zero), org's own applies", &fakeEntitlementChecker{limits: entitlement.Limits{}}, 1, http.StatusForbidden},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tenancyStore := &fakeAdminTenancyStore{tenants: map[string]tenancy.Tenant{}, tenantsPerOrg: tc.tenantsPerOrg}
			deps := Deps{Org: orgStore, Tenancy: tenancyStore}
			if tc.entitlement != nil {
				deps.Entitlement = tc.entitlement
			}

			c, rec := newCreateOrgTenantRequest("org1")
			c.Set(principalContextKey, auth.Principal{OrganizationID: "org1", Role: tenancy.RoleAdmin})
			createOrgTenantHandler(deps)(c)

			if rec.Code != tc.wantStatus {
				t.Fatalf("status = %d, want %d (body: %s)", rec.Code, tc.wantStatus, rec.Body.String())
			}
		})
	}
}

// TestCreateOrgTenantHandler_SeedsDefaultAptUpstream confirms the new
// tenant gets its own "debian"-slug apt upstream automatically — see
// seedDefaultUpstreams' doc for why apt (tenant-scoped slug) is safe to
// auto-seed here while the OCI well-known upstreams devseed also seeds
// (globally unique hostname) deliberately aren't.
func TestCreateOrgTenantHandler_SeedsDefaultAptUpstream(t *testing.T) {
	orgStore := &fakeAdminOrgStore{organizations: map[string]org.Organization{"org1": {ID: "org1"}}}
	tenancyStore := &fakeAdminTenancyStore{tenants: map[string]tenancy.Tenant{}}
	aptUpstreams := newFakeAptUpstreamStore()
	deps := Deps{Org: orgStore, Tenancy: tenancyStore, AptUpstreams: aptUpstreams}

	c, rec := newCreateOrgTenantRequest("org1")
	c.Set(principalContextKey, auth.Principal{OrganizationID: "org1", Role: tenancy.RoleAdmin})
	createOrgTenantHandler(deps)(c)

	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, want 201 (body: %s)", rec.Code, rec.Body.String())
	}
	page, err := aptUpstreams.ListUpstreams(context.Background(), "new-tenant", aptupstream.ListFilter{})
	if err != nil {
		t.Fatalf("ListUpstreams: %v", err)
	}
	if len(page.Records) != 1 || page.Records[0].Slug != "debian" {
		t.Fatalf("got apt upstreams %+v, want exactly one with slug \"debian\"", page.Records)
	}
}

// TestCreateOrgTenantHandler_SeedFailureDoesNotFailCreation confirms a
// seeding error is swallowed (logged, not surfaced) — the tenant itself
// was already committed, so a convenience upstream failing shouldn't
// turn a successful creation into a 500 for the caller.
func TestCreateOrgTenantHandler_SeedFailureDoesNotFailCreation(t *testing.T) {
	orgStore := &fakeAdminOrgStore{organizations: map[string]org.Organization{"org1": {ID: "org1"}}}
	tenancyStore := &fakeAdminTenancyStore{tenants: map[string]tenancy.Tenant{}}
	aptUpstreams := newFakeAptUpstreamStore()
	// Pre-seed the exact slug seedDefaultUpstreams will try to create,
	// so its CreateUpstream call errors (ErrSlugTaken).
	aptUpstreams.set("new-tenant", "debian", aptupstream.Upstream{ID: "existing"})
	deps := Deps{Org: orgStore, Tenancy: tenancyStore, AptUpstreams: aptUpstreams}

	c, rec := newCreateOrgTenantRequest("org1")
	c.Set(principalContextKey, auth.Principal{OrganizationID: "org1", Role: tenancy.RoleAdmin})
	createOrgTenantHandler(deps)(c)

	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, want 201 even though seeding failed (body: %s)", rec.Code, rec.Body.String())
	}
}

func TestHostnameQuotaOK_EntitlementOverridesMaxUpstreams(t *testing.T) {
	cases := []struct {
		name        string
		tenant      tenancy.Tenant
		upstreams   int
		entitlement entitlement.Checker
		want        bool
	}{
		{"under tenant's own MaxUpstreams", tenancy.Tenant{ID: "t1", MaxUpstreams: 2}, 1, nil, true},
		{"at tenant's own MaxUpstreams", tenancy.Tenant{ID: "t1", MaxUpstreams: 2}, 2, nil, false},
		{"entitlement raises the limit above tenant's own", tenancy.Tenant{ID: "t1", MaxUpstreams: 1}, 1, &fakeEntitlementChecker{limits: entitlement.Limits{MaxUpstreams: 5}}, true},
		{"entitlement offers nothing, tenant's own applies", tenancy.Tenant{ID: "t1", MaxUpstreams: 1}, 1, &fakeEntitlementChecker{limits: entitlement.Limits{}}, false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tenancyStore := &fakeAdminTenancyStore{tenants: map[string]tenancy.Tenant{"t1": tc.tenant}}
			upstreams := newFakeUpstreamStore()
			for i := 0; i < tc.upstreams; i++ {
				_, _ = upstreams.CreateUpstream(context.Background(), "t1", "n", "h"+string(rune('a'+i)), "u", "docker")
			}
			deps := Deps{Tenancy: tenancyStore, Upstreams: upstreams, Entitlement: tc.entitlement}

			rec := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(rec)
			c.Request = httptest.NewRequest(http.MethodPost, "/", nil)

			got := HostnameQuotaOK(c, deps, "t1")
			if got != tc.want {
				t.Fatalf("HostnameQuotaOK = %v, want %v (status %d, body %s)", got, tc.want, rec.Code, rec.Body.String())
			}
		})
	}
}

// TestCreateUpstreamHandler_RejectsUnsafeUpstreamHost is a regression
// test for the SSRF fix (Finding 3, the 2026-09-22 security audit):
// upstream_host is the real outbound fetch target, unlike hostname
// (just the inbound claim), so a loopback/link-local/private/cloud-
// metadata address must be rejected at creation, not just a malformed
// one.
func TestCreateUpstreamHandler_RejectsUnsafeUpstreamHost(t *testing.T) {
	cases := []struct {
		name         string
		upstreamHost string
	}{
		{"loopback", "127.0.0.1:8899"},
		{"cloud metadata endpoint", "169.254.169.254"},
		{"private RFC1918 address", "10.0.0.5"},
		{"literal localhost", "localhost:8080"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tenancyStore := &fakeAdminTenancyStore{tenants: map[string]tenancy.Tenant{"t1": {ID: "t1", MaxUpstreams: 10}}}
			upstreams := newFakeUpstreamStore()
			deps := Deps{Tenancy: tenancyStore, Upstreams: upstreams}

			req := createUpstreamRequest{Name: "evil", Hostname: "evil.oci.local", UpstreamHost: tc.upstreamHost, Ecosystem: "helm"}
			rec := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(rec)
			c.Request = httptest.NewRequest(http.MethodPost, "/api/v1/tenants/t1/upstreams", adminJSONBody(req))
			c.Request.Header.Set("Content-Type", "application/json")
			c.Params = gin.Params{{Key: "tenant_id", Value: "t1"}}
			c.Set(principalContextKey, auth.Principal{TenantID: "t1"})

			createUpstreamHandler(deps)(c)

			if rec.Code != http.StatusUnprocessableEntity {
				t.Fatalf("status = %d, want 422 (body: %s)", rec.Code, rec.Body.String())
			}
			if n, _ := upstreams.CountUpstreams(t.Context(), "t1"); n != 0 {
				t.Fatalf("expected no upstream to be created, got %d", n)
			}
		})
	}
}

// TestCreateUpstreamHandler_AcceptsPublicUpstreamHost is the sanity
// counterpart: a real public host must still work after the fix above.
func TestCreateUpstreamHandler_AcceptsPublicUpstreamHost(t *testing.T) {
	tenancyStore := &fakeAdminTenancyStore{tenants: map[string]tenancy.Tenant{"t1": {ID: "t1", MaxUpstreams: 10}}}
	upstreams := newFakeUpstreamStore()
	deps := Deps{Tenancy: tenancyStore, Upstreams: upstreams}

	req := createUpstreamRequest{Name: "ghcr-charts", Hostname: "mirror.oci.local", UpstreamHost: "ghcr.io", Ecosystem: "helm"}
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/api/v1/tenants/t1/upstreams", adminJSONBody(req))
	c.Request.Header.Set("Content-Type", "application/json")
	c.Params = gin.Params{{Key: "tenant_id", Value: "t1"}}
	c.Set(principalContextKey, auth.Principal{TenantID: "t1"})

	createUpstreamHandler(deps)(c)

	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, want 201 (body: %s)", rec.Code, rec.Body.String())
	}
}

// A Docker mirror is a registry, so the upstream endpoint refuses to create
// one and says where to go instead.
func TestCreateUpstreamHandler_RefusesDocker(t *testing.T) {
	tenancyStore := &fakeAdminTenancyStore{tenants: map[string]tenancy.Tenant{"t1": {ID: "t1", MaxUpstreams: 10}}}
	upstreams := newFakeUpstreamStore()
	deps := Deps{Tenancy: tenancyStore, Upstreams: upstreams}

	req := createUpstreamRequest{Name: "docker-hub", Hostname: "mirror.oci.local", UpstreamHost: "registry-1.docker.io", Ecosystem: "docker"}
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/api/v1/tenants/t1/upstreams", adminJSONBody(req))
	c.Request.Header.Set("Content-Type", "application/json")
	c.Params = gin.Params{{Key: "tenant_id", Value: "t1"}}
	c.Set(principalContextKey, auth.Principal{TenantID: "t1"})

	createUpstreamHandler(deps)(c)

	if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), "/registries") {
		t.Fatalf("status = %d, body %s; want 422 pointing at the registries endpoint", rec.Code, rec.Body.String())
	}
	if n, _ := upstreams.CountUpstreams(t.Context(), "t1"); n != 0 {
		t.Fatalf("%d upstream rows created, want none", n)
	}
}

// listUpstreamsHandlerTestSetup seeds one upstream for tenant t1 and
// returns deps (Gateway wired with tracker, which may be nil) plus the
// seeded row's ID — shared by the TestListUpstreamsHandler_* cases below.
func listUpstreamsHandlerTestSetup(t *testing.T, tracker cache.HealthTracker) (Deps, string) {
	t.Helper()
	tenancyStore := &fakeAdminTenancyStore{tenants: map[string]tenancy.Tenant{"t1": {ID: "t1"}}}
	upstreams := newFakeUpstreamStore()
	up, err := upstreams.CreateUpstream(t.Context(), "t1", "docker-hub", "mirror.oci.local", "registry-1.docker.io", "docker")
	if err != nil {
		t.Fatalf("seed CreateUpstream: %v", err)
	}
	deps := Deps{Tenancy: tenancyStore, Upstreams: upstreams, Gateway: &cache.Gateway{Health: tracker}}
	return deps, up.ID
}

func doListUpstreamsRequest(deps Deps) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/tenants/t1/upstreams", nil)
	c.Params = gin.Params{{Key: "tenant_id", Value: "t1"}}
	c.Set(principalContextKey, auth.Principal{TenantID: "t1"})
	listUpstreamsHandler(deps)(c)
	return rec
}

func TestListUpstreamsHandler_IncludesHealthStatus(t *testing.T) {
	tracker := health.NewMemTracker(health.DefaultWindow, health.DefaultBucketWidth)
	deps, upID := listUpstreamsHandlerTestSetup(t, tracker)
	for range health.MinSamples {
		tracker.RecordSuccess(t.Context(), healthKey("t1", upID))
	}

	rec := doListUpstreamsRequest(deps)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body: %s)", rec.Code, rec.Body.String())
	}

	var body struct {
		Data []upstreamResponse `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("unmarshal: %v (body: %s)", err, rec.Body.String())
	}
	if len(body.Data) != 1 {
		t.Fatalf("len(data) = %d, want 1", len(body.Data))
	}
	got := body.Data[0].Health
	if got == nil {
		t.Fatal("Health = nil, want a populated summary")
	}
	if got.Status != "ok" || got.Successes != health.MinSamples || got.Failures != 0 {
		t.Fatalf("Health = %+v, want {Status:ok Successes:%d Failures:0}", got, health.MinSamples)
	}
}

func TestListUpstreamsHandler_NoTrafficYet_ReportsUnknown(t *testing.T) {
	tracker := health.NewMemTracker(health.DefaultWindow, health.DefaultBucketWidth)
	deps, _ := listUpstreamsHandlerTestSetup(t, tracker)

	rec := doListUpstreamsRequest(deps)

	var body struct {
		Data []upstreamResponse `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("unmarshal: %v (body: %s)", err, rec.Body.String())
	}
	if got := body.Data[0].Health; got == nil || got.Status != "unknown" {
		t.Fatalf("Health = %+v, want Status \"unknown\"", got)
	}
}

func TestListUpstreamsHandler_NilHealthTracker_OmitsHealthField(t *testing.T) {
	deps, _ := listUpstreamsHandlerTestSetup(t, nil)

	rec := doListUpstreamsRequest(deps)

	var body struct {
		Data []upstreamResponse `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("unmarshal: %v (body: %s)", err, rec.Body.String())
	}
	if got := body.Data[0].Health; got != nil {
		t.Fatalf("Health = %+v, want nil when no tracker is configured at all", got)
	}
}

// TestPutTenantSettingsHandler_RejectsUnsafeNpmUpstreamURL and its org-
// level sibling below are regression tests for the SSRF fix (Finding 5,
// the 2026-09-22 security audit): npm_upstream_url is otherwise an
// unvalidated key in a generic settings map, so this is the one
// deliberate exception — everything else in the map still passes
// through untouched.
func TestPutTenantSettingsHandler_RejectsUnsafeNpmUpstreamURL(t *testing.T) {
	cases := []struct {
		name       string
		settings   map[string]any
		wantStatus int
	}{
		{"loopback npm_upstream_url", map[string]any{"npm_upstream_url": "http://127.0.0.1:8899"}, http.StatusUnprocessableEntity},
		{"cloud metadata npm_upstream_url", map[string]any{"npm_upstream_url": "http://169.254.169.254/latest/meta-data/"}, http.StatusUnprocessableEntity},
		{"real public npm_upstream_url still works", map[string]any{"npm_upstream_url": "https://registry.npmjs.org"}, http.StatusNoContent},
		{"clearing npm_upstream_url still works", map[string]any{"npm_upstream_url": ""}, http.StatusNoContent},
		{"unrelated settings key untouched", map[string]any{"fetch_mode": "direct"}, http.StatusNoContent},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tenancyStore := &fakeAdminTenancyStore{tenants: map[string]tenancy.Tenant{"t1": {ID: "t1"}}}
			deps := Deps{Tenancy: tenancyStore}

			rec := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(rec)
			c.Request = httptest.NewRequest(http.MethodPut, "/api/v1/tenants/t1/settings", adminJSONBody(settingsRequest{Settings: tc.settings}))
			c.Request.Header.Set("Content-Type", "application/json")
			c.Params = gin.Params{{Key: "tenant_id", Value: "t1"}}
			c.Set(principalContextKey, auth.Principal{TenantID: "t1"})

			putTenantSettingsHandler(deps)(c)

			if rec.Code != tc.wantStatus {
				t.Fatalf("status = %d, want %d (body: %s)", rec.Code, tc.wantStatus, rec.Body.String())
			}
		})
	}
}

// TestPutTenantSettingsHandler_RejectsBelowFloorSeverity is the API-side
// counterpart to internal/tenancy's floorMergeSeverity tests: a value
// EffectiveSettings would just silently pull back up to the floor on
// every subsequent read/evaluation is rejected outright at write time
// instead, so an API caller gets an explicit 422 rather than discovering
// the no-op only by reading their own write back.
func TestPutTenantSettingsHandler_RejectsBelowFloorSeverity(t *testing.T) {
	cases := []struct {
		name       string
		settings   map[string]any
		wantStatus int
	}{
		{"below the org's floor", map[string]any{tenancy.OSVBlockSeverityKey: "low"}, http.StatusUnprocessableEntity},
		{"at the floor", map[string]any{tenancy.OSVBlockSeverityKey: "high"}, http.StatusNoContent},
		{"above the floor", map[string]any{tenancy.OSVBlockSeverityKey: "critical"}, http.StatusNoContent},
		{"a different floor key with no org floor set is untouched", map[string]any{tenancy.NpmAdvisoryBlockSeverityKey: "low"}, http.StatusNoContent},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tenancyStore := &fakeAdminTenancyStore{tenants: map[string]tenancy.Tenant{
				"t1": {ID: "t1", OrganizationID: "org1"},
			}}
			orgStore := &fakeAdminOrgStore{organizations: map[string]org.Organization{
				"org1": {ID: "org1", Settings: map[string]any{tenancy.OSVBlockSeverityKey: "high"}},
			}}
			deps := Deps{Tenancy: tenancyStore, Org: orgStore}

			rec := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(rec)
			c.Request = httptest.NewRequest(http.MethodPut, "/api/v1/tenants/t1/settings", adminJSONBody(settingsRequest{Settings: tc.settings}))
			c.Request.Header.Set("Content-Type", "application/json")
			c.Params = gin.Params{{Key: "tenant_id", Value: "t1"}}
			c.Set(principalContextKey, auth.Principal{TenantID: "t1"})

			putTenantSettingsHandler(deps)(c)

			if rec.Code != tc.wantStatus {
				t.Fatalf("status = %d, want %d (body: %s)", rec.Code, tc.wantStatus, rec.Body.String())
			}
		})
	}
}

// TestPutTenantSettingsHandler_SeverityFloorValidation_FailsOpenWithoutOrgDep
// covers the deliberate fail-open path: an unresolvable org dependency
// must never block an otherwise-valid settings write over an unrelated
// lookup hiccup — same posture as IsDefaultNpmUpstream's own
// settings-lookup error handling.
func TestPutTenantSettingsHandler_SeverityFloorValidation_FailsOpenWithoutOrgDep(t *testing.T) {
	tenancyStore := &fakeAdminTenancyStore{tenants: map[string]tenancy.Tenant{
		"t1": {ID: "t1", OrganizationID: "org1"},
	}}
	deps := Deps{Tenancy: tenancyStore} // deps.Org intentionally left nil

	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	settings := map[string]any{tenancy.OSVBlockSeverityKey: "low"}
	c.Request = httptest.NewRequest(http.MethodPut, "/api/v1/tenants/t1/settings", adminJSONBody(settingsRequest{Settings: settings}))
	c.Request.Header.Set("Content-Type", "application/json")
	c.Params = gin.Params{{Key: "tenant_id", Value: "t1"}}
	c.Set(principalContextKey, auth.Principal{TenantID: "t1"})

	putTenantSettingsHandler(deps)(c)

	if rec.Code != http.StatusNoContent {
		t.Fatalf("status = %d, want %d (body: %s) — validation should fail open when deps.Org is unset", rec.Code, http.StatusNoContent, rec.Body.String())
	}
}

func TestPutOrgSettingsHandler_RejectsUnsafeNpmUpstreamURL(t *testing.T) {
	cases := []struct {
		name       string
		settings   map[string]any
		wantStatus int
	}{
		{"loopback npm_upstream_url", map[string]any{"npm_upstream_url": "http://127.0.0.1:8899"}, http.StatusUnprocessableEntity},
		{"real public npm_upstream_url still works", map[string]any{"npm_upstream_url": "https://registry.npmjs.org"}, http.StatusNoContent},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			deps := Deps{Org: &fakeAdminOrgStore{organizations: map[string]org.Organization{"org1": {ID: "org1"}}}}

			rec := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(rec)
			c.Request = httptest.NewRequest(http.MethodPut, "/api/v1/organizations/org1/settings", adminJSONBody(settingsRequest{Settings: tc.settings}))
			c.Request.Header.Set("Content-Type", "application/json")
			c.Params = gin.Params{{Key: "org_id", Value: "org1"}}
			c.Set(principalContextKey, auth.Principal{OrganizationID: "org1"})

			putOrgSettingsHandler(deps)(c)

			if rec.Code != tc.wantStatus {
				t.Fatalf("status = %d, want %d (body: %s)", rec.Code, tc.wantStatus, rec.Body.String())
			}
		})
	}
}

func TestOrgAndTenantSettingsHandlers_RecordAudit(t *testing.T) {
	t.Run("org settings", func(t *testing.T) {
		auditLogger, auditStore := newRecordingAudit()
		deps := Deps{Org: &fakeAdminOrgStore{organizations: map[string]org.Organization{"org1": {ID: "org1"}}}, Audit: auditLogger}

		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodPut, "/api/v1/organizations/org1/settings", adminJSONBody(settingsRequest{Settings: map[string]any{"fetch_mode": "direct"}}))
		c.Request.Header.Set("Content-Type", "application/json")
		c.Params = gin.Params{{Key: "org_id", Value: "org1"}}
		c.Set(principalContextKey, auth.Principal{OrganizationID: "org1", UserID: "admin-1"})

		putOrgSettingsHandler(deps)(c)

		if rec.Code != http.StatusNoContent {
			t.Fatalf("status = %d, want 204 (body: %s)", rec.Code, rec.Body.String())
		}
		if len(auditStore.events) != 1 {
			t.Fatalf("got %d audit events, want 1: %+v", len(auditStore.events), auditStore.events)
		}
		if got := auditStore.events[0]; got.Actor != "admin-1" || got.Action != audit.ActionOrganizationSettingsUpdate || got.OrganizationID != "org1" {
			t.Fatalf("event = %+v, want actor=admin-1 action=%s organization_id=org1", got, audit.ActionOrganizationSettingsUpdate)
		}
	})

	t.Run("tenant settings", func(t *testing.T) {
		auditLogger, auditStore := newRecordingAudit()
		tenancyStore := &fakeAdminTenancyStore{tenants: map[string]tenancy.Tenant{"t1": {ID: "t1"}}}
		deps := Deps{Tenancy: tenancyStore, Audit: auditLogger}

		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodPut, "/api/v1/tenants/t1/settings", adminJSONBody(settingsRequest{Settings: map[string]any{"fetch_mode": "direct"}}))
		c.Request.Header.Set("Content-Type", "application/json")
		c.Params = gin.Params{{Key: "tenant_id", Value: "t1"}}
		c.Set(principalContextKey, auth.Principal{TenantID: "t1", UserID: "admin-1"})

		putTenantSettingsHandler(deps)(c)

		if rec.Code != http.StatusNoContent {
			t.Fatalf("status = %d, want 204 (body: %s)", rec.Code, rec.Body.String())
		}
		if len(auditStore.events) != 1 || auditStore.events[0].Action != audit.ActionTenantSettingsUpdate {
			t.Fatalf("events = %+v, want exactly one %s", auditStore.events, audit.ActionTenantSettingsUpdate)
		}
	})
}

func TestCreateOrgTenantHandler_RecordAudit(t *testing.T) {
	orgStore := &fakeAdminOrgStore{organizations: map[string]org.Organization{"org1": {ID: "org1"}}}
	tenancyStore := &fakeAdminTenancyStore{tenants: map[string]tenancy.Tenant{}}
	auditLogger, auditStore := newRecordingAudit()
	deps := Deps{Org: orgStore, Tenancy: tenancyStore, Audit: auditLogger}

	c, rec := newCreateOrgTenantRequest("org1")
	c.Set(principalContextKey, auth.Principal{OrganizationID: "org1", UserID: "admin-1", Role: tenancy.RoleAdmin})
	createOrgTenantHandler(deps)(c)

	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, want 201 (body: %s)", rec.Code, rec.Body.String())
	}
	if len(auditStore.events) != 1 {
		t.Fatalf("got %d audit events, want 1: %+v", len(auditStore.events), auditStore.events)
	}
	if got := auditStore.events[0]; got.Actor != "admin-1" || got.Action != audit.ActionTenantCreate || got.TenantID != "new-tenant" || got.OrganizationID != "org1" {
		t.Fatalf("event = %+v, want actor=admin-1 action=%s tenant_id=new-tenant organization_id=org1", got, audit.ActionTenantCreate)
	}
}

// fakeAdminTokenStore captures the createdBy argument CreateToken was
// called with, so tests can assert createTokenHandler resolved
// attribution correctly.
type fakeAdminTokenStore struct {
	lastCreatedBy string
}

func (f *fakeAdminTokenStore) CreateToken(ctx context.Context, tenantID, name string, role tenancy.Role, createdBy string) (auth.Token, error) {
	f.lastCreatedBy = createdBy
	return auth.Token{ID: "tok1", TenantID: tenantID, Name: name, Role: role, Plaintext: "cg_test"}, nil
}
func (f *fakeAdminTokenStore) VerifyToken(ctx context.Context, plaintext string) (auth.Principal, error) {
	return auth.Principal{}, auth.ErrInvalidToken
}
func (f *fakeAdminTokenStore) RevokeToken(ctx context.Context, tenantID, id string) error { return nil }
func (f *fakeAdminTokenStore) ListTokens(ctx context.Context, tenantID string, filter auth.TokenListFilter) (auth.TokenPage, error) {
	return auth.TokenPage{}, nil
}

func TestCreateTenantUserHandler(t *testing.T) {
	tenancyStore := &fakeAdminTenancyStore{}
	deps := Deps{Tenancy: tenancyStore, RBAC: rbactest.NewStore()}

	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/api/v1/tenants/t1/users", adminJSONBody(map[string]string{"email": "person@example.com"}))
	c.Request.Header.Set("Content-Type", "application/json")
	c.Params = gin.Params{{Key: "tenant_id", Value: "t1"}}
	c.Set(principalContextKey, auth.Principal{TenantID: "t1", OrganizationID: "org1", Role: tenancy.RoleAdmin})

	createTenantUserHandler(deps)(c)

	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, want 201 (body: %s)", rec.Code, rec.Body.String())
	}
	var got tenancy.User
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("unmarshal response: %v", err)
	}
	if got.Email != "person@example.com" || got.OrganizationID != "org1" {
		t.Fatalf("got user %+v, want email=person@example.com organizationID=org1", got)
	}
}

func TestCreateTokenHandler_UserIDAttribution(t *testing.T) {
	t.Run("defaults to the calling principal when user_id is empty", func(t *testing.T) {
		tokens := &fakeAdminTokenStore{}
		deps := Deps{Tokens: tokens, Tenancy: &fakeAdminTenancyStore{}, RBAC: rbactest.NewStore()}

		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodPost, "/api/v1/tenants/t1/tokens", adminJSONBody(map[string]string{"name": "n", "role": "member"}))
		c.Request.Header.Set("Content-Type", "application/json")
		c.Params = gin.Params{{Key: "tenant_id", Value: "t1"}}
		c.Set(principalContextKey, auth.Principal{TenantID: "t1", Role: tenancy.RoleAdmin, UserID: "calling-admin"})

		createTokenHandler(deps)(c)

		if rec.Code != http.StatusCreated {
			t.Fatalf("status = %d, want 201 (body: %s)", rec.Code, rec.Body.String())
		}
		if tokens.lastCreatedBy != "calling-admin" {
			t.Fatalf("createdBy = %q, want %q", tokens.lastCreatedBy, "calling-admin")
		}
	})

	t.Run("attributes to user_id when set and valid for the tenant", func(t *testing.T) {
		tokens := &fakeAdminTokenStore{}
		tenancyStore := &fakeAdminTenancyStore{
			users: map[string]tenancy.User{
				"u1": {ID: "u1", OrganizationID: "org1", Email: "person@example.com"},
			},
			memberships: map[string]bool{"u1|t1": true},
		}
		deps := Deps{Tokens: tokens, Tenancy: tenancyStore, RBAC: rbactest.NewStore()}

		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodPost, "/api/v1/tenants/t1/tokens", adminJSONBody(map[string]string{"name": "n", "role": "member", "user_id": "u1"}))
		c.Request.Header.Set("Content-Type", "application/json")
		c.Params = gin.Params{{Key: "tenant_id", Value: "t1"}}
		c.Set(principalContextKey, auth.Principal{TenantID: "t1", Role: tenancy.RoleAdmin, UserID: "calling-admin"})

		createTokenHandler(deps)(c)

		if rec.Code != http.StatusCreated {
			t.Fatalf("status = %d, want 201 (body: %s)", rec.Code, rec.Body.String())
		}
		if tokens.lastCreatedBy != "u1" {
			t.Fatalf("createdBy = %q, want %q", tokens.lastCreatedBy, "u1")
		}
	})

	t.Run("rejects a user_id belonging to a different tenant", func(t *testing.T) {
		tokens := &fakeAdminTokenStore{}
		// u1 exists (in some other organization) but has no membership in
		// t1 — GetMembership is what gates this now, not a TenantID field
		// on the User itself (see tenancy.User's doc: a User is
		// organization-scoped, membership is what ties it to a tenant).
		tenancyStore := &fakeAdminTenancyStore{users: map[string]tenancy.User{
			"u1": {ID: "u1", OrganizationID: "other-org", Email: "person@example.com"},
		}}
		deps := Deps{Tokens: tokens, Tenancy: tenancyStore, RBAC: rbactest.NewStore()}

		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodPost, "/api/v1/tenants/t1/tokens", adminJSONBody(map[string]string{"name": "n", "role": "member", "user_id": "u1"}))
		c.Request.Header.Set("Content-Type", "application/json")
		c.Params = gin.Params{{Key: "tenant_id", Value: "t1"}}
		c.Set(principalContextKey, auth.Principal{TenantID: "t1", Role: tenancy.RoleAdmin, UserID: "calling-admin"})

		createTokenHandler(deps)(c)

		if rec.Code != http.StatusUnprocessableEntity {
			t.Fatalf("status = %d, want 422 (body: %s)", rec.Code, rec.Body.String())
		}
	})

	t.Run("rejects an unknown user_id", func(t *testing.T) {
		tokens := &fakeAdminTokenStore{}
		deps := Deps{Tokens: tokens, Tenancy: &fakeAdminTenancyStore{}, RBAC: rbactest.NewStore()}

		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodPost, "/api/v1/tenants/t1/tokens", adminJSONBody(map[string]string{"name": "n", "role": "member", "user_id": "does-not-exist"}))
		c.Request.Header.Set("Content-Type", "application/json")
		c.Params = gin.Params{{Key: "tenant_id", Value: "t1"}}
		c.Set(principalContextKey, auth.Principal{TenantID: "t1", Role: tenancy.RoleAdmin, UserID: "calling-admin"})

		createTokenHandler(deps)(c)

		if rec.Code != http.StatusUnprocessableEntity {
			t.Fatalf("status = %d, want 422 (body: %s)", rec.Code, rec.Body.String())
		}
	})
}

// fakeAdminSessionStore is a minimal session.Store for exercising
// revokeUserSessionsHandler and the self-service Account handlers
// without a real Postgres-backed store. sessions is keyed by
// session.Session.ID; a revoked session is deleted outright rather than
// flagged, matching how ListSessionsForUser only ever returns live ones.
type fakeAdminSessionStore struct {
	sessions       map[string]session.Session
	revokedForUser []string // records every userID RevokeAllForUser was called with
	// revokedForUserInTenant records every (userID, tenantID) pair
	// RevokeAllForUserInTenant was called with.
	revokedForUserInTenant []string
	revokeErr              error
}

func (f *fakeAdminSessionStore) Create(ctx context.Context, userID, tenantID, userAgent, ip string, maxLifetime, idleTimeout time.Duration) (string, session.Session, error) {
	return "", session.Session{}, nil
}
func (f *fakeAdminSessionStore) Verify(ctx context.Context, plaintext string) (auth.Principal, error) {
	return auth.Principal{}, session.ErrInvalidSession
}
func (f *fakeAdminSessionStore) Revoke(ctx context.Context, plaintext string) error {
	return nil
}
func (f *fakeAdminSessionStore) ListSessionsForUser(ctx context.Context, userID string) ([]session.Session, error) {
	var out []session.Session
	for _, s := range f.sessions {
		if s.UserID == userID {
			out = append(out, s)
		}
	}
	return out, nil
}
func (f *fakeAdminSessionStore) RevokeByID(ctx context.Context, id string) error {
	delete(f.sessions, id)
	return nil
}
func (f *fakeAdminSessionStore) RevokeAllForUserExcept(ctx context.Context, userID, exceptID string) error {
	for id, s := range f.sessions {
		if s.UserID == userID && id != exceptID {
			delete(f.sessions, id)
		}
	}
	return nil
}
func (f *fakeAdminSessionStore) RevokeAllForUser(ctx context.Context, userID string) error {
	f.revokedForUser = append(f.revokedForUser, userID)
	return f.revokeErr
}
func (f *fakeAdminSessionStore) RevokeAllForUserInTenant(ctx context.Context, userID, tenantID string) error {
	f.revokedForUserInTenant = append(f.revokedForUserInTenant, userID+"|"+tenantID)
	if f.revokeErr != nil {
		return f.revokeErr
	}
	for id, s := range f.sessions {
		if s.UserID == userID && s.TenantID == tenantID {
			delete(f.sessions, id)
		}
	}
	return nil
}

var _ session.Store = (*fakeAdminSessionStore)(nil)

func TestRevokeUserSessionsHandler(t *testing.T) {
	t.Run("revokes every session for a user that belongs to the tenant", func(t *testing.T) {
		sessions := &fakeAdminSessionStore{}
		tenancyStore := &fakeAdminTenancyStore{
			users: map[string]tenancy.User{
				"u1": {ID: "u1", OrganizationID: "org1", Email: "person@example.com"},
			},
			memberships: map[string]bool{"u1|t1": true},
		}
		deps := Deps{Sessions: sessions, Tenancy: tenancyStore}

		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodDelete, "/api/v1/tenants/t1/users/u1/sessions", nil)
		c.Params = gin.Params{{Key: "tenant_id", Value: "t1"}, {Key: "user_id", Value: "u1"}}
		c.Set(principalContextKey, auth.Principal{TenantID: "t1", Role: tenancy.RoleAdmin, UserID: "calling-admin"})

		// The CSRF-header requirement is enforced by withAdminAuth
		// upstream of this handler (the session auth design D4), not
		// duplicated here — this test calls the handler directly, the
		// same way every other handler test in this file does.
		revokeUserSessionsHandler(deps)(c)

		if rec.Code != http.StatusNoContent {
			t.Fatalf("status = %d, want 204 (body: %s)", rec.Code, rec.Body.String())
		}
		if len(sessions.revokedForUserInTenant) != 1 || sessions.revokedForUserInTenant[0] != "u1|t1" {
			t.Fatalf("RevokeAllForUserInTenant calls = %v, want exactly one call with %q", sessions.revokedForUserInTenant, "u1|t1")
		}
		if len(sessions.revokedForUser) != 0 {
			t.Fatalf("RevokeAllForUser (org-wide) calls = %v, want none — this handler must stay tenant-scoped", sessions.revokedForUser)
		}
	})

	t.Run("does not revoke a sibling tenant's session for the same org-scoped user", func(t *testing.T) {
		sessions := &fakeAdminSessionStore{
			sessions: map[string]session.Session{
				"sess-t1": {ID: "sess-t1", UserID: "u1", TenantID: "t1"},
				"sess-t2": {ID: "sess-t2", UserID: "u1", TenantID: "t2"},
			},
		}
		tenancyStore := &fakeAdminTenancyStore{
			users: map[string]tenancy.User{
				"u1": {ID: "u1", OrganizationID: "org1", Email: "person@example.com"},
			},
			memberships: map[string]bool{"u1|t1": true},
		}
		deps := Deps{Sessions: sessions, Tenancy: tenancyStore}

		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodDelete, "/api/v1/tenants/t1/users/u1/sessions", nil)
		c.Params = gin.Params{{Key: "tenant_id", Value: "t1"}, {Key: "user_id", Value: "u1"}}
		c.Set(principalContextKey, auth.Principal{TenantID: "t1", Role: tenancy.RoleAdmin, UserID: "calling-admin"})

		revokeUserSessionsHandler(deps)(c)

		if rec.Code != http.StatusNoContent {
			t.Fatalf("status = %d, want 204 (body: %s)", rec.Code, rec.Body.String())
		}
		// Regression test for the cross-tenant force-logout finding: a
		// tenant-A admin's "sign out everywhere" must never reach the
		// same org-scoped user's live session under sibling tenant B.
		if _, stillLive := sessions.sessions["sess-t2"]; !stillLive {
			t.Fatal("tenant t2's session was revoked by a request scoped to tenant t1")
		}
		if _, stillLive := sessions.sessions["sess-t1"]; stillLive {
			t.Fatal("tenant t1's own session should have been revoked")
		}
	})

	t.Run("404s for an unknown user_id", func(t *testing.T) {
		sessions := &fakeAdminSessionStore{}
		deps := Deps{Sessions: sessions, Tenancy: &fakeAdminTenancyStore{}}

		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodDelete, "/api/v1/tenants/t1/users/does-not-exist/sessions", nil)
		c.Params = gin.Params{{Key: "tenant_id", Value: "t1"}, {Key: "user_id", Value: "does-not-exist"}}
		c.Set(principalContextKey, auth.Principal{TenantID: "t1", Role: tenancy.RoleAdmin})

		revokeUserSessionsHandler(deps)(c)

		if rec.Code != http.StatusNotFound {
			t.Fatalf("status = %d, want 404 (body: %s)", rec.Code, rec.Body.String())
		}
		if len(sessions.revokedForUser) != 0 {
			t.Fatalf("RevokeAllForUser should not have been called, got %v", sessions.revokedForUser)
		}
	})

	t.Run("404s for a user_id belonging to a different tenant", func(t *testing.T) {
		sessions := &fakeAdminSessionStore{}
		// u1 exists but has no membership in t1 — see the analogous case
		// in TestCreateTokenHandler_UserIDAttribution above.
		tenancyStore := &fakeAdminTenancyStore{users: map[string]tenancy.User{
			"u1": {ID: "u1", OrganizationID: "other-org", Email: "person@example.com"},
		}}
		deps := Deps{Sessions: sessions, Tenancy: tenancyStore}

		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodDelete, "/api/v1/tenants/t1/users/u1/sessions", nil)
		c.Params = gin.Params{{Key: "tenant_id", Value: "t1"}, {Key: "user_id", Value: "u1"}}
		c.Set(principalContextKey, auth.Principal{TenantID: "t1", Role: tenancy.RoleAdmin})

		revokeUserSessionsHandler(deps)(c)

		if rec.Code != http.StatusNotFound {
			t.Fatalf("status = %d, want 404 (body: %s)", rec.Code, rec.Body.String())
		}
		if len(sessions.revokedForUser) != 0 {
			t.Fatalf("RevokeAllForUser should not have been called, got %v", sessions.revokedForUser)
		}
	})
}

func TestListTenantUsersHandler(t *testing.T) {
	t.Run("only lists users with a live membership in this tenant", func(t *testing.T) {
		// ListUsers is now gated by a live membership (a User row is
		// organization-scoped, not reachable through a tenant_id field —
		// see tenancy.User's doc and ListUsers' fake above): u3 has no
		// membership in t1 at all, so it's excluded the same way a
		// different-tenant user was excluded before this redesign.
		tenancyStore := &fakeAdminTenancyStore{
			users: map[string]tenancy.User{
				"u1": {ID: "u1", OrganizationID: "org1", Email: "has-role@example.com"},
				"u2": {ID: "u2", OrganizationID: "org1", Email: "also-has-role@example.com"},
				"u3": {ID: "u3", OrganizationID: "other-org", Email: "wrong-tenant@example.com"},
			},
			memberships: map[string]bool{"u1|t1": true, "u2|t1": true},
		}
		deps := Deps{Tenancy: tenancyStore, RBAC: rbactest.NewStore()}

		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/tenants/t1/users", nil)
		c.Params = gin.Params{{Key: "tenant_id", Value: "t1"}}
		c.Set(principalContextKey, auth.Principal{TenantID: "t1", Role: tenancy.RoleReadOnly})

		listTenantUsersHandler(deps)(c)

		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body: %s)", rec.Code, rec.Body.String())
		}
		var body struct {
			Data []tenantUserResponse `json:"data"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("unmarshal response: %v", err)
		}
		if len(body.Data) != 2 {
			t.Fatalf("got %d users, want 2 (only t1's): %+v", len(body.Data), body.Data)
		}
	})

	t.Run("LastActiveAt is the later of session and token activity, nil for neither", func(t *testing.T) {
		tenancyStore := &fakeAdminTenancyStore{
			users: map[string]tenancy.User{
				"u-session-only": {ID: "u-session-only", OrganizationID: "org1", Email: "session-only@example.com"},
				"u-token-only":   {ID: "u-token-only", OrganizationID: "org1", Email: "token-only@example.com"},
				"u-both":         {ID: "u-both", OrganizationID: "org1", Email: "both@example.com"},
				"u-neither":      {ID: "u-neither", OrganizationID: "org1", Email: "neither@example.com"},
			},
			memberships: map[string]bool{
				"u-session-only|t1": true,
				"u-token-only|t1":   true,
				"u-both|t1":         true,
				"u-neither|t1":      true,
			},
		}
		older := time.Now().Add(-time.Hour)
		newer := time.Now().Add(-time.Minute)
		deps := Deps{
			Tenancy: tenancyStore,
			RBAC:    rbactest.NewStore(),
			Sessions: &fakeLastActiveSessionStore{lastSeen: map[string]time.Time{
				"u-session-only": newer,
				"u-both":         older, // token's own newer time should win
			}},
			Tokens: &fakeLastActiveTokenStore{lastUsed: map[string]time.Time{
				"u-token-only": newer,
				"u-both":       newer,
			}},
		}

		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/tenants/t1/users", nil)
		c.Params = gin.Params{{Key: "tenant_id", Value: "t1"}}
		c.Set(principalContextKey, auth.Principal{TenantID: "t1", Role: tenancy.RoleReadOnly})

		listTenantUsersHandler(deps)(c)

		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body: %s)", rec.Code, rec.Body.String())
		}
		var body struct {
			Data []tenantUserResponse `json:"data"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("unmarshal response: %v", err)
		}
		byID := make(map[string]tenantUserResponse, len(body.Data))
		for _, u := range body.Data {
			byID[u.ID] = u
		}

		if got := byID["u-session-only"].LastActiveAt; got == nil || !got.Equal(newer) {
			t.Errorf("u-session-only: LastActiveAt = %v, want %v", got, newer)
		}
		if got := byID["u-token-only"].LastActiveAt; got == nil || !got.Equal(newer) {
			t.Errorf("u-token-only: LastActiveAt = %v, want %v", got, newer)
		}
		if got := byID["u-both"].LastActiveAt; got == nil || !got.Equal(newer) {
			t.Errorf("u-both: LastActiveAt = %v, want the later (token's) time %v", got, newer)
		}
		if got := byID["u-neither"].LastActiveAt; got != nil {
			t.Errorf("u-neither: LastActiveAt = %v, want nil", got)
		}
	})

	t.Run("degrades to token activity alone when Sessions is nil (no session.Store wired)", func(t *testing.T) {
		tenancyStore := &fakeAdminTenancyStore{
			users: map[string]tenancy.User{
				"u1": {ID: "u1", OrganizationID: "org1", Email: "person@example.com"},
			},
			memberships: map[string]bool{"u1|t1": true},
		}
		used := time.Now().Add(-time.Minute)
		deps := Deps{
			Tenancy: tenancyStore,
			RBAC:    rbactest.NewStore(),
			Tokens:  &fakeLastActiveTokenStore{lastUsed: map[string]time.Time{"u1": used}},
		}

		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/tenants/t1/users", nil)
		c.Params = gin.Params{{Key: "tenant_id", Value: "t1"}}
		c.Set(principalContextKey, auth.Principal{TenantID: "t1", Role: tenancy.RoleReadOnly})

		listTenantUsersHandler(deps)(c)

		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body: %s)", rec.Code, rec.Body.String())
		}
		var body struct {
			Data []tenantUserResponse `json:"data"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("unmarshal response: %v", err)
		}
		if len(body.Data) != 1 || body.Data[0].LastActiveAt == nil || !body.Data[0].LastActiveAt.Equal(used) {
			t.Fatalf("got %+v, want one user with LastActiveAt = %v", body.Data, used)
		}
	})
}

// fakeLastActiveSessionStore answers LastSeenForUsers from a fixed map,
// ignoring tenantID — TestListTenantUsersHandler's own concern is the
// handler's later-of merge logic, not tenant scoping (session/postgres
// and enterprise/session/valkey's own tests cover that).
type fakeLastActiveSessionStore struct {
	session.Store
	lastSeen map[string]time.Time
}

func (f *fakeLastActiveSessionStore) LastSeenForUsers(ctx context.Context, tenantID string, userIDs []string) (map[string]time.Time, error) {
	return f.lastSeen, nil
}

// fakeLastActiveTokenStore is fakeLastActiveSessionStore's TokenStore
// twin.
type fakeLastActiveTokenStore struct {
	auth.TokenStore
	lastUsed map[string]time.Time
}

func (f *fakeLastActiveTokenStore) LastUsedForUsers(ctx context.Context, tenantID string, userIDs []string) (map[string]time.Time, error) {
	return f.lastUsed, nil
}

func TestPutTenantUserRoleHandler(t *testing.T) {
	t.Run("upserts a membership for an existing tenant user", func(t *testing.T) {
		tenancyStore := &fakeAdminTenancyStore{
			users: map[string]tenancy.User{
				"u1": {ID: "u1", OrganizationID: "org1", Email: "person@example.com"},
			},
			memberships: map[string]bool{"u1|t1": true},
		}
		deps := Deps{Tenancy: tenancyStore, RBAC: rbactest.NewStore()}

		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodPut, "/api/v1/tenants/t1/users/u1/role", adminJSONBody(map[string]string{"role": "admin"}))
		c.Request.Header.Set("Content-Type", "application/json")
		c.Params = gin.Params{{Key: "tenant_id", Value: "t1"}, {Key: "user_id", Value: "u1"}}
		c.Set(principalContextKey, auth.Principal{TenantID: "t1", Role: tenancy.RoleAdmin})

		putTenantUserRoleHandler(deps)(c)

		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body: %s)", rec.Code, rec.Body.String())
		}
	})

	t.Run("rejects an invalid role", func(t *testing.T) {
		tenancyStore := &fakeAdminTenancyStore{users: map[string]tenancy.User{
			"u1": {ID: "u1", OrganizationID: "org1", Email: "person@example.com"},
		}}
		deps := Deps{Tenancy: tenancyStore, RBAC: rbactest.NewStore()}

		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodPut, "/api/v1/tenants/t1/users/u1/role", adminJSONBody(map[string]string{"role": "superuser"}))
		c.Request.Header.Set("Content-Type", "application/json")
		c.Params = gin.Params{{Key: "tenant_id", Value: "t1"}, {Key: "user_id", Value: "u1"}}
		c.Set(principalContextKey, auth.Principal{TenantID: "t1", Role: tenancy.RoleAdmin})

		putTenantUserRoleHandler(deps)(c)

		if rec.Code != http.StatusUnprocessableEntity {
			t.Fatalf("status = %d, want 422 (body: %s)", rec.Code, rec.Body.String())
		}
	})

	t.Run("404s for a user_id belonging to a different tenant", func(t *testing.T) {
		tenancyStore := &fakeAdminTenancyStore{users: map[string]tenancy.User{
			"u1": {ID: "u1", OrganizationID: "other-org", Email: "person@example.com"},
		}}
		deps := Deps{Tenancy: tenancyStore, RBAC: rbactest.NewStore()}

		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodPut, "/api/v1/tenants/t1/users/u1/role", adminJSONBody(map[string]string{"role": "admin"}))
		c.Request.Header.Set("Content-Type", "application/json")
		c.Params = gin.Params{{Key: "tenant_id", Value: "t1"}, {Key: "user_id", Value: "u1"}}
		c.Set(principalContextKey, auth.Principal{TenantID: "t1", Role: tenancy.RoleAdmin})

		putTenantUserRoleHandler(deps)(c)

		if rec.Code != http.StatusNotFound {
			t.Fatalf("status = %d, want 404 (body: %s)", rec.Code, rec.Body.String())
		}
	})
}

func TestRemoveTenantUserHandler(t *testing.T) {
	t.Run("removes an existing tenant user's membership", func(t *testing.T) {
		tenancyStore := &fakeAdminTenancyStore{
			users: map[string]tenancy.User{
				"u1": {ID: "u1", OrganizationID: "org1", Email: "person@example.com"},
			},
			memberships: map[string]bool{"u1|t1": true},
		}
		deps := Deps{Tenancy: tenancyStore}

		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodDelete, "/api/v1/tenants/t1/users/u1", nil)
		c.Params = gin.Params{{Key: "tenant_id", Value: "t1"}, {Key: "user_id", Value: "u1"}}
		c.Set(principalContextKey, auth.Principal{TenantID: "t1", UserID: "admin-1", Role: tenancy.RoleAdmin})

		removeTenantUserHandler(deps)(c)

		if rec.Code != http.StatusNoContent {
			t.Fatalf("status = %d, want 204 (body: %s)", rec.Code, rec.Body.String())
		}
		if _, err := tenancyStore.GetUser(context.Background(), "u1"); !errors.Is(err, tenancy.ErrNotFound) {
			t.Fatalf("expected u1 to be removed, GetUser err = %v", err)
		}
	})

	t.Run("403s a caller trying to remove their own membership", func(t *testing.T) {
		tenancyStore := &fakeAdminTenancyStore{users: map[string]tenancy.User{
			"admin-1": {ID: "admin-1", OrganizationID: "org1", Email: "me@example.com"},
		}}
		deps := Deps{Tenancy: tenancyStore}

		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodDelete, "/api/v1/tenants/t1/users/admin-1", nil)
		c.Params = gin.Params{{Key: "tenant_id", Value: "t1"}, {Key: "user_id", Value: "admin-1"}}
		c.Set(principalContextKey, auth.Principal{TenantID: "t1", UserID: "admin-1", Role: tenancy.RoleAdmin})

		removeTenantUserHandler(deps)(c)

		if rec.Code != http.StatusForbidden {
			t.Fatalf("status = %d, want 403 (body: %s)", rec.Code, rec.Body.String())
		}
	})

	t.Run("404s a user_id with no membership in this tenant", func(t *testing.T) {
		tenancyStore := &fakeAdminTenancyStore{users: map[string]tenancy.User{}}
		deps := Deps{Tenancy: tenancyStore}

		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodDelete, "/api/v1/tenants/t1/users/ghost", nil)
		c.Params = gin.Params{{Key: "tenant_id", Value: "t1"}, {Key: "user_id", Value: "ghost"}}
		c.Set(principalContextKey, auth.Principal{TenantID: "t1", UserID: "admin-1", Role: tenancy.RoleAdmin})

		removeTenantUserHandler(deps)(c)

		if rec.Code != http.StatusNotFound {
			t.Fatalf("status = %d, want 404 (body: %s)", rec.Code, rec.Body.String())
		}
	})
}

// TestTenantUserHandlers_RecordAudit confirms create/role-update/remove
// all write an audit.Event, previously missing entirely for all three.
func TestTenantUserHandlers_RecordAudit(t *testing.T) {
	t.Run("create", func(t *testing.T) {
		auditLogger, auditStore := newRecordingAudit()
		deps := Deps{Tenancy: &fakeAdminTenancyStore{}, RBAC: rbactest.NewStore(), Audit: auditLogger}

		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodPost, "/api/v1/tenants/t1/users", adminJSONBody(map[string]string{"email": "person@example.com"}))
		c.Request.Header.Set("Content-Type", "application/json")
		c.Params = gin.Params{{Key: "tenant_id", Value: "t1"}}
		c.Set(principalContextKey, auth.Principal{TenantID: "t1", OrganizationID: "org1", UserID: "admin-1", Role: tenancy.RoleAdmin})

		createTenantUserHandler(deps)(c)

		if rec.Code != http.StatusCreated {
			t.Fatalf("status = %d, want 201 (body: %s)", rec.Code, rec.Body.String())
		}
		if len(auditStore.events) != 1 {
			t.Fatalf("got %d audit events, want 1: %+v", len(auditStore.events), auditStore.events)
		}
		if got := auditStore.events[0]; got.Actor != "admin-1" || got.Action != audit.ActionTenantUserCreate || got.TenantID != "t1" {
			t.Fatalf("event = %+v, want actor=admin-1 action=%s tenant_id=t1", got, audit.ActionTenantUserCreate)
		}
	})

	t.Run("role update", func(t *testing.T) {
		tenancyStore := &fakeAdminTenancyStore{
			users:       map[string]tenancy.User{"u1": {ID: "u1", OrganizationID: "org1", Email: "person@example.com"}},
			memberships: map[string]bool{"u1|t1": true},
		}
		auditLogger, auditStore := newRecordingAudit()
		deps := Deps{Tenancy: tenancyStore, RBAC: rbactest.NewStore(), Audit: auditLogger}

		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodPut, "/api/v1/tenants/t1/users/u1/role", adminJSONBody(map[string]string{"role": "admin"}))
		c.Request.Header.Set("Content-Type", "application/json")
		c.Params = gin.Params{{Key: "tenant_id", Value: "t1"}, {Key: "user_id", Value: "u1"}}
		c.Set(principalContextKey, auth.Principal{TenantID: "t1", UserID: "admin-1", Role: tenancy.RoleAdmin})

		putTenantUserRoleHandler(deps)(c)

		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body: %s)", rec.Code, rec.Body.String())
		}
		if len(auditStore.events) != 1 || auditStore.events[0].Action != audit.ActionTenantUserRoleUpdate {
			t.Fatalf("events = %+v, want exactly one %s", auditStore.events, audit.ActionTenantUserRoleUpdate)
		}
	})

	t.Run("role update records nothing on an invalid role", func(t *testing.T) {
		tenancyStore := &fakeAdminTenancyStore{users: map[string]tenancy.User{
			"u1": {ID: "u1", OrganizationID: "org1", Email: "person@example.com"},
		}}
		auditLogger, auditStore := newRecordingAudit()
		deps := Deps{Tenancy: tenancyStore, RBAC: rbactest.NewStore(), Audit: auditLogger}

		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodPut, "/api/v1/tenants/t1/users/u1/role", adminJSONBody(map[string]string{"role": "superuser"}))
		c.Request.Header.Set("Content-Type", "application/json")
		c.Params = gin.Params{{Key: "tenant_id", Value: "t1"}, {Key: "user_id", Value: "u1"}}
		c.Set(principalContextKey, auth.Principal{TenantID: "t1", UserID: "admin-1", Role: tenancy.RoleAdmin})

		putTenantUserRoleHandler(deps)(c)

		if rec.Code != http.StatusUnprocessableEntity {
			t.Fatalf("status = %d, want 422 (body: %s)", rec.Code, rec.Body.String())
		}
		if len(auditStore.events) != 0 {
			t.Fatalf("got %d audit events on a failed role update, want 0", len(auditStore.events))
		}
	})

	t.Run("remove", func(t *testing.T) {
		tenancyStore := &fakeAdminTenancyStore{
			users:       map[string]tenancy.User{"u1": {ID: "u1", OrganizationID: "org1", Email: "person@example.com"}},
			memberships: map[string]bool{"u1|t1": true},
		}
		auditLogger, auditStore := newRecordingAudit()
		deps := Deps{Tenancy: tenancyStore, Audit: auditLogger}

		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodDelete, "/api/v1/tenants/t1/users/u1", nil)
		c.Params = gin.Params{{Key: "tenant_id", Value: "t1"}, {Key: "user_id", Value: "u1"}}
		c.Set(principalContextKey, auth.Principal{TenantID: "t1", UserID: "admin-1", Role: tenancy.RoleAdmin})

		removeTenantUserHandler(deps)(c)

		if rec.Code != http.StatusNoContent {
			t.Fatalf("status = %d, want 204 (body: %s)", rec.Code, rec.Body.String())
		}
		if len(auditStore.events) != 1 || auditStore.events[0].Action != audit.ActionTenantUserRemove {
			t.Fatalf("events = %+v, want exactly one %s", auditStore.events, audit.ActionTenantUserRemove)
		}
	})
}

func TestTokenHandlers_RecordAudit(t *testing.T) {
	t.Run("create", func(t *testing.T) {
		auditLogger, auditStore := newRecordingAudit()
		deps := Deps{Tokens: &fakeAdminTokenStore{}, Tenancy: &fakeAdminTenancyStore{}, RBAC: rbactest.NewStore(), Audit: auditLogger}

		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodPost, "/api/v1/tenants/t1/tokens", adminJSONBody(map[string]string{"name": "ci-pipeline", "role": "member"}))
		c.Request.Header.Set("Content-Type", "application/json")
		c.Params = gin.Params{{Key: "tenant_id", Value: "t1"}}
		c.Set(principalContextKey, auth.Principal{TenantID: "t1", UserID: "admin-1", Role: tenancy.RoleAdmin})

		createTokenHandler(deps)(c)

		if rec.Code != http.StatusCreated {
			t.Fatalf("status = %d, want 201 (body: %s)", rec.Code, rec.Body.String())
		}
		if len(auditStore.events) != 1 {
			t.Fatalf("got %d audit events, want 1: %+v", len(auditStore.events), auditStore.events)
		}
		if got := auditStore.events[0]; got.Actor != "admin-1" || got.Action != audit.ActionTokenCreate || got.TenantID != "t1" {
			t.Fatalf("event = %+v, want actor=admin-1 action=%s tenant_id=t1", got, audit.ActionTokenCreate)
		}
	})

	t.Run("revoke", func(t *testing.T) {
		auditLogger, auditStore := newRecordingAudit()
		deps := Deps{Tokens: &fakeAdminTokenStore{}, Audit: auditLogger}

		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodDelete, "/api/v1/tenants/t1/tokens/tok1", nil)
		c.Params = gin.Params{{Key: "tenant_id", Value: "t1"}, {Key: "token_id", Value: "tok1"}}
		c.Set(principalContextKey, auth.Principal{TenantID: "t1", UserID: "admin-1", Role: tenancy.RoleAdmin})

		revokeTokenHandler(deps)(c)

		if rec.Code != http.StatusNoContent {
			t.Fatalf("status = %d, want 204 (body: %s)", rec.Code, rec.Body.String())
		}
		if len(auditStore.events) != 1 || auditStore.events[0].Action != audit.ActionTokenRevoke {
			t.Fatalf("events = %+v, want exactly one %s", auditStore.events, audit.ActionTokenRevoke)
		}
	})
}

// fakeListTokensStore extends fakeAdminTokenStore's CreateToken/VerifyToken/
// RevokeToken no-ops with a canned ListTokens result.
type fakeListTokensStore struct {
	fakeAdminTokenStore
	tokens []auth.Token
}

func (f *fakeListTokensStore) ListTokens(ctx context.Context, tenantID string, filter auth.TokenListFilter) (auth.TokenPage, error) {
	return auth.TokenPage{Records: f.tokens}, nil
}

func TestListTokensHandler(t *testing.T) {
	tokens := &fakeListTokensStore{tokens: []auth.Token{
		{ID: "tok1", TenantID: "t1", Name: "ci-pipeline"},
		{ID: "tok2", TenantID: "t1", Name: "jordan-laptop"},
	}}
	deps := Deps{Tokens: tokens}

	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/tenants/t1/tokens", nil)
	c.Params = gin.Params{{Key: "tenant_id", Value: "t1"}}
	c.Set(principalContextKey, auth.Principal{TenantID: "t1", Role: tenancy.RoleReadOnly})

	listTokensHandler(deps)(c)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body: %s)", rec.Code, rec.Body.String())
	}
	var body struct {
		Data []auth.Token `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("unmarshal response: %v", err)
	}
	if len(body.Data) != 2 {
		t.Fatalf("got %d tokens, want 2: %+v", len(body.Data), body.Data)
	}
	for _, tok := range body.Data {
		if tok.Plaintext != "" {
			t.Fatalf("token %q leaked a plaintext value in a list response", tok.ID)
		}
	}
}

func TestGetEntitlementsHandler(t *testing.T) {
	t.Run("OSS default: zero limits, no features", func(t *testing.T) {
		deps := Deps{Entitlement: &fakeEntitlementChecker{}}

		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/organizations/org1/entitlements", nil)
		c.Params = gin.Params{{Key: "org_id", Value: "org1"}}
		c.Set(principalContextKey, auth.Principal{OrganizationID: "org1", Role: tenancy.RoleReadOnly})

		getEntitlementsHandler(deps)(c)

		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body: %s)", rec.Code, rec.Body.String())
		}
		var got entitlementsResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
			t.Fatalf("unmarshal response: %v", err)
		}
		if got.SSO || got.AdvancedRBAC || got.MaxTenants != 0 || got.MaxUpstreams != 0 {
			t.Fatalf("got %+v, want every field zero/false under a Static-shaped checker", got)
		}
	})

	// Regression test: entitlementsResponse never carried an
	// artifact_governance field at all, so the console's Governance
	// panels (screens/package-detail.tsx, screens/governance.tsx) showed
	// locked/upsell state no matter what a license actually granted —
	// entitlements.data?.artifact_governance was always undefined.
	t.Run("reports artifact_governance when the license grants it", func(t *testing.T) {
		deps := Deps{Entitlement: &fakeEntitlementChecker{
			features: map[entitlement.Feature]bool{entitlement.FeatureArtifactGovernance: true},
		}}

		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/organizations/org1/entitlements", nil)
		c.Params = gin.Params{{Key: "org_id", Value: "org1"}}
		c.Set(principalContextKey, auth.Principal{OrganizationID: "org1", Role: tenancy.RoleReadOnly})

		getEntitlementsHandler(deps)(c)

		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body: %s)", rec.Code, rec.Body.String())
		}
		var got entitlementsResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
			t.Fatalf("unmarshal response: %v", err)
		}
		if !got.ArtifactGovernance {
			t.Fatalf("got %+v, want ArtifactGovernance true", got)
		}
		if got.SSO || got.AdvancedRBAC || got.SBOM {
			t.Fatalf("got %+v, want every other feature still false", got)
		}
	})

	t.Run("403s for a principal outside the organization", func(t *testing.T) {
		deps := Deps{Entitlement: &fakeEntitlementChecker{}}

		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/organizations/org1/entitlements", nil)
		c.Params = gin.Params{{Key: "org_id", Value: "org1"}}
		c.Set(principalContextKey, auth.Principal{OrganizationID: "other-org", Role: tenancy.RoleReadOnly})

		getEntitlementsHandler(deps)(c)

		if rec.Code != http.StatusForbidden {
			t.Fatalf("status = %d, want 403 (body: %s)", rec.Code, rec.Body.String())
		}
	})

	// See the reputation verdict plan's
	// Decision 8: entitlementsResponse must carry typosquat_detection or
	// the web console's Reputation panel has nothing to gate its
	// locked/upsell state on, the same regression artifact_governance
	// hit above.
	t.Run("reports typosquat_detection when the license grants it", func(t *testing.T) {
		deps := Deps{Entitlement: &fakeEntitlementChecker{
			features: map[entitlement.Feature]bool{entitlement.FeatureTyposquatDetection: true},
		}}

		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/organizations/org1/entitlements", nil)
		c.Params = gin.Params{{Key: "org_id", Value: "org1"}}
		c.Set(principalContextKey, auth.Principal{OrganizationID: "org1", Role: tenancy.RoleReadOnly})

		getEntitlementsHandler(deps)(c)

		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body: %s)", rec.Code, rec.Body.String())
		}
		var got entitlementsResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
			t.Fatalf("unmarshal response: %v", err)
		}
		if !got.TyposquatDetection {
			t.Fatalf("got %+v, want TyposquatDetection true", got)
		}
		if got.SSO || got.AdvancedRBAC || got.SBOM || got.ArtifactGovernance || got.CustomRoles {
			t.Fatalf("got %+v, want every other feature still false", got)
		}
	})

	// Same regression class as artifact_governance/typosquat_detection
	// above — without this, package-detail's SLSA provenance TrustLedger
	// row has nothing to gate its locked/upsell state on.
	t.Run("reports slsa_provenance when the license grants it", func(t *testing.T) {
		deps := Deps{Entitlement: &fakeEntitlementChecker{
			features: map[entitlement.Feature]bool{entitlement.FeatureSLSAProvenance: true},
		}}

		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/organizations/org1/entitlements", nil)
		c.Params = gin.Params{{Key: "org_id", Value: "org1"}}
		c.Set(principalContextKey, auth.Principal{OrganizationID: "org1", Role: tenancy.RoleReadOnly})

		getEntitlementsHandler(deps)(c)

		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body: %s)", rec.Code, rec.Body.String())
		}
		var got entitlementsResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
			t.Fatalf("unmarshal response: %v", err)
		}
		if !got.SLSAProvenance {
			t.Fatalf("got %+v, want SLSAProvenance true", got)
		}
		if got.SSO || got.AdvancedRBAC || got.SBOM || got.ArtifactGovernance || got.CustomRoles || got.TyposquatDetection {
			t.Fatalf("got %+v, want every other feature still false", got)
		}
	})

	// Without hosted_registry in the response, a client cannot tell
	// whether creating a hosted registry will be refused for the license.
	t.Run("reports hosted_registry when the license grants it", func(t *testing.T) {
		for _, granted := range []bool{true, false} {
			deps := Deps{Entitlement: &fakeEntitlementChecker{
				features: map[entitlement.Feature]bool{entitlement.FeatureHostedRegistry: granted},
			}}

			rec := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(rec)
			c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/organizations/org1/entitlements", nil)
			c.Params = gin.Params{{Key: "org_id", Value: "org1"}}
			c.Set(principalContextKey, auth.Principal{OrganizationID: "org1", Role: tenancy.RoleReadOnly})

			getEntitlementsHandler(deps)(c)

			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d, want 200 (body: %s)", rec.Code, rec.Body.String())
			}
			var raw map[string]any
			if err := json.Unmarshal(rec.Body.Bytes(), &raw); err != nil {
				t.Fatalf("unmarshal response: %v", err)
			}
			if v, ok := raw["hosted_registry"].(bool); !ok || v != granted {
				t.Fatalf("hosted_registry = %v (present=%v), want %v", raw["hosted_registry"], ok, granted)
			}
			var got entitlementsResponse
			_ = json.Unmarshal(rec.Body.Bytes(), &got)
			if got.SSO || got.AdvancedRBAC || got.SBOM || got.ArtifactGovernance || got.PrivateRegistry || got.WorkloadIdentity {
				t.Fatalf("got %+v, want every other feature still false", got)
			}
		}
	})
}

func (f *fakeAdminTokenStore) LastUsedForUsers(ctx context.Context, tenantID string, userIDs []string) (map[string]time.Time, error) {
	return nil, nil
}

func (f *fakeListTokensStore) LastUsedForUsers(ctx context.Context, tenantID string, userIDs []string) (map[string]time.Time, error) {
	return nil, nil
}

func (f *fakeAdminSessionStore) LastSeenForUsers(ctx context.Context, tenantID string, userIDs []string) (map[string]time.Time, error) {
	return nil, nil
}

func TestGetTenantSettingsHandler_IncludeOwn(t *testing.T) {
	deps := Deps{
		Tenancy: &fakeAdminTenancyStore{tenants: map[string]tenancy.Tenant{
			"t1": {ID: "t1", OrganizationID: "org1", Settings: map[string]any{"fetch_mode": "direct", "a": "tenant"}},
			"t2": {ID: "t2", OrganizationID: "org1"},
		}},
		Org: &fakeAdminOrgStore{organizations: map[string]org.Organization{
			"org1": {ID: "org1", Settings: map[string]any{"a": "org", "org_only": true}},
		}},
	}
	get := func(tenantID, query string) (int, map[string]any) {
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/tenants/"+tenantID+"/settings"+query, nil)
		c.Params = gin.Params{{Key: "tenant_id", Value: tenantID}}
		c.Set(principalContextKey, auth.Principal{TenantID: tenantID})
		getTenantSettingsHandler(deps)(c)
		var body map[string]any
		_ = json.Unmarshal(rec.Body.Bytes(), &body)
		return rec.Code, body
	}

	t.Run("default shape stays the flat merged map", func(t *testing.T) {
		code, body := get("t1", "")
		if code != http.StatusOK || body["a"] != "org" || body["fetch_mode"] != "direct" || body["org_only"] != true {
			t.Fatalf("unexpected merged body: %d %v", code, body)
		}
		if _, ok := body["own"]; ok {
			t.Fatalf("own must be opt-in, got %v", body)
		}
	})
	t.Run("include=own returns effective and the unmerged own map", func(t *testing.T) {
		code, body := get("t1", "?include=own")
		if code != http.StatusOK {
			t.Fatalf("status = %d", code)
		}
		own, _ := body["own"].(map[string]any)
		eff, _ := body["effective"].(map[string]any)
		if own["a"] != "tenant" || own["fetch_mode"] != "direct" || len(own) != 2 {
			t.Fatalf("own = %v, want only the tenant's own keys", own)
		}
		if eff["a"] != "org" || eff["org_only"] != true {
			t.Fatalf("effective = %v", eff)
		}
	})
	t.Run("own is an empty object, not null, for a tenant with no settings", func(t *testing.T) {
		_, body := get("t2", "?include=own")
		own, ok := body["own"].(map[string]any)
		if !ok || len(own) != 0 {
			t.Fatalf("own = %#v, want {}", body["own"])
		}
	})
	t.Run("unknown include is a 422 validation_error", func(t *testing.T) {
		code, body := get("t1", "?include=org")
		errBody, _ := body["error"].(map[string]any)
		if code != http.StatusUnprocessableEntity || errBody["code"] != CodeValidationError {
			t.Fatalf("got %d %v", code, body)
		}
	})
}
