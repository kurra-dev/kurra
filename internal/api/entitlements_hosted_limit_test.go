package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/entitlement"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

// The entitlements response carries the hosted registry limit a tenant
// actually runs under, so the console can show usage against it.
func TestGetEntitlementsHandler_HostedRegistryLimit(t *testing.T) {
	cases := []struct {
		name string
		deps Deps
		want int
	}{
		{"the deployment ceiling without a license", Deps{Entitlement: entitlement.Static{}, Ceilings: entitlement.DefaultCeilings}, 3},
		{"a license that sets it", Deps{Entitlement: &fakeEntitlementChecker{limits: entitlement.Limits{MaxHostedRegistries: 25}}, Ceilings: entitlement.DefaultCeilings}, 25},
		{"a license that sets other limits keeps the ceiling", Deps{Entitlement: &fakeEntitlementChecker{limits: entitlement.Limits{MaxTenants: 50}}, Ceilings: entitlement.DefaultCeilings}, 3},
		{"no ceiling is unlimited", Deps{Entitlement: entitlement.Static{}}, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(rec)
			c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/organizations/org1/entitlements", nil)
			c.Params = gin.Params{{Key: "org_id", Value: "org1"}}
			c.Set(principalContextKey, auth.Principal{OrganizationID: "org1", UserID: testOrgOwner, Role: tenancy.RoleReader})
			signInWithOrgRole(c, tenancy.OrgRoleViewer)

			getEntitlementsHandler(tc.deps)(c)

			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d (body: %s)", rec.Code, rec.Body.String())
			}
			var raw map[string]any
			if err := json.Unmarshal(rec.Body.Bytes(), &raw); err != nil {
				t.Fatalf("unmarshal: %v", err)
			}
			got, present := raw["max_hosted_registries"].(float64)
			if !present || int(got) != tc.want {
				t.Fatalf("max_hosted_registries = %v (present=%v), want %d", raw["max_hosted_registries"], present, tc.want)
			}
		})
	}
}

// The same response carries the custom hostname limit of a registry.
func TestGetEntitlementsHandler_RegistryHostnameLimit(t *testing.T) {
	cases := []struct {
		name string
		deps Deps
		want int
	}{
		{"the deployment ceiling without a license", Deps{Entitlement: entitlement.Static{}, Ceilings: entitlement.DefaultCeilings}, 3},
		{"a license that sets it", Deps{Entitlement: &fakeEntitlementChecker{limits: entitlement.Limits{MaxRegistryHostnames: 20}}, Ceilings: entitlement.DefaultCeilings}, 20},
		{"a license that sets other limits keeps the ceiling", Deps{Entitlement: &fakeEntitlementChecker{limits: entitlement.Limits{MaxHostedRegistries: 50}}, Ceilings: entitlement.DefaultCeilings}, 3},
		{"no ceiling is unlimited", Deps{Entitlement: entitlement.Static{}}, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(rec)
			c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/organizations/org1/entitlements", nil)
			c.Params = gin.Params{{Key: "org_id", Value: "org1"}}
			c.Set(principalContextKey, auth.Principal{OrganizationID: "org1", UserID: testOrgOwner, Role: tenancy.RoleReader})
			signInWithOrgRole(c, tenancy.OrgRoleViewer)

			getEntitlementsHandler(tc.deps)(c)

			var raw map[string]any
			if err := json.Unmarshal(rec.Body.Bytes(), &raw); err != nil || rec.Code != http.StatusOK {
				t.Fatalf("status = %d, err = %v (body: %s)", rec.Code, err, rec.Body.String())
			}
			got, present := raw["max_registry_hostnames"].(float64)
			if !present || int(got) != tc.want {
				t.Fatalf("max_registry_hostnames = %v (present=%v), want %d", raw["max_registry_hostnames"], present, tc.want)
			}
		})
	}
}
