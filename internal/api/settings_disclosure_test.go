package api

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/rbac"
	"github.com/kurra-dev/kurra/internal/rbac/rbactest"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

// The member-scoped listings (any authenticated member, no permission key)
// must not hand a reader / registry-limited token the org or tenant settings
// blobs, which are gated behind org_settings:read / tenant settings reads.
// Runs against Postgres, so the stores' real records carry the settings.
func TestMemberListingsOmitSettings(t *testing.T) {
	orgs, tens, _ := racePG(t)
	ctx := context.Background()
	o, err := orgs.CreateOrganization(ctx, "settings-disclosure")
	if err != nil {
		t.Fatal(err)
	}
	if err := orgs.SetSettings(ctx, o.ID, map[string]any{"unmodelled_org_marker": "ORG-SECRET", "governance_fail_closed": true}); err != nil {
		t.Fatal(err)
	}
	tn, err := tens.CreateTenant(ctx, o.ID, "Team", fmt.Sprintf("sd-%d", os.Getpid()))
	if err != nil {
		t.Fatal(err)
	}
	if err := tens.SetTenantSettings(ctx, tn.ID, map[string]any{"unmodelled_tenant_marker": "TENANT-SECRET", "governance_fail_closed": true}); err != nil {
		t.Fatal(err)
	}
	u, err := tens.AddMember(ctx, tenancy.AddMemberParams{OrganizationID: o.ID, TenantID: tn.ID, Email: "reader@example.com", Role: tenancy.RoleReader})
	if err != nil {
		t.Fatal(err)
	}
	store := rbactest.NewStore()
	deps := Deps{Org: orgs, Tenancy: tens, RBAC: store}

	reader := principalWithRole(t, store, "reader", u.ID)
	reader.TenantID, reader.OrganizationID = tn.ID, o.ID
	limited := reader
	limited.TokenID = "tok"
	limited.TokenPermissions = rbactest.Set(rbac.PermissionNPMPull)
	limited.RegistryScope = auth.RegistryScopeSelected
	limited.RegistryIDs = map[string]struct{}{"r1": {}}

	for name, p := range map[string]auth.Principal{"reader-member": reader, "registry-limited-token": limited} {
		for route, call := range map[string]func(*gin.Context){
			"GET /organizations":                   listMyOrganizationsHandler(deps),
			"GET /organizations/:org/tenants/mine": listMyTenantsInOrgHandler(deps),
		} {
			rec := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(rec)
			c.Request = httptest.NewRequest(http.MethodGet, "/x", nil)
			c.Params = gin.Params{{Key: "org_id", Value: o.ID}}
			c.Set(principalContextKey, p)
			call(c)
			body := rec.Body.String()
			if rec.Code != http.StatusOK {
				t.Errorf("%s %s -> %d %s, want 200", name, route, rec.Code, body)
				continue
			}
			if strings.Contains(body, `"settings"`) || strings.Contains(body, "SECRET") {
				t.Errorf("%s %s discloses settings: %s", name, route, body)
			}
		}
	}
}
