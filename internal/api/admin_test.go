package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/entitlement"
	"github.com/kurra-dev/kurra/internal/org"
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
type fakeEntitlementChecker struct {
	limits entitlement.Limits
	err    error
}

func (f *fakeEntitlementChecker) LimitsFor(ctx context.Context, organizationID string) (entitlement.Limits, error) {
	return f.limits, f.err
}

func (f *fakeEntitlementChecker) HasFeature(ctx context.Context, organizationID string, feature entitlement.Feature) (bool, error) {
	return false, nil
}

// fakeAdminOrgStore is a minimal org.Store backing createOrgTenantHandler's
// GetOrganization lookup.
type fakeAdminOrgStore struct {
	organizations map[string]org.Organization
}

func (f *fakeAdminOrgStore) CreateOrganization(ctx context.Context, name, slug string) (org.Organization, error) {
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

// fakeAdminTenancyStore is a minimal tenancy.Store backing
// createOrgTenantHandler/HostnameQuotaOK's tenant lookups/counts.
type fakeAdminTenancyStore struct {
	tenants       map[string]tenancy.Tenant
	tenantsPerOrg int // CountTenantsForOrg always returns this, regardless of organizationID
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

func (f *fakeAdminTenancyStore) CountTenants(ctx context.Context) (int, error) {
	return len(f.tenants), nil
}

func (f *fakeAdminTenancyStore) CountTenantsForOrg(ctx context.Context, organizationID string) (int, error) {
	return f.tenantsPerOrg, nil
}

func (f *fakeAdminTenancyStore) SetTenantSettings(ctx context.Context, id string, settings map[string]any) error {
	return nil
}

func (f *fakeAdminTenancyStore) CreateProject(ctx context.Context, tenantID, name, slug string) (tenancy.Project, error) {
	return tenancy.Project{}, nil
}
func (f *fakeAdminTenancyStore) GetProject(ctx context.Context, id string) (tenancy.Project, error) {
	return tenancy.Project{}, nil
}
func (f *fakeAdminTenancyStore) CreateUser(ctx context.Context, tenantID, email string) (tenancy.User, error) {
	return tenancy.User{}, nil
}
func (f *fakeAdminTenancyStore) AddMembership(ctx context.Context, userID, tenantID string, role tenancy.Role) (tenancy.Membership, error) {
	return tenancy.Membership{}, nil
}
func (f *fakeAdminTenancyStore) GetMembership(ctx context.Context, userID, tenantID string) (tenancy.Membership, error) {
	return tenancy.Membership{}, nil
}

func newCreateOrgTenantRequest(orgID string) (*gin.Context, *httptest.ResponseRecorder) {
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/api/v1/organizations/"+orgID+"/tenants", adminJSONBody(map[string]string{"name": "n", "slug": "s"}))
	c.Request.Header.Set("Content-Type", "application/json")
	c.Params = gin.Params{{Key: "orgID", Value: orgID}}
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
