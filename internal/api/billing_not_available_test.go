package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

// TestBillingNotAvailableHandler covers the OSS/unlicensed-build
// fallback billing.tsx now relies on to distinguish "not built with
// hosted billing" from a real error — see RegisterBillingNotAvailable's
// own doc for why this exists instead of just letting the route 404.
func TestBillingNotAvailableHandler(t *testing.T) {
	t.Run("200s with a not_available body for a caller in the org", func(t *testing.T) {
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/organizations/org1/billing/plans", nil)
		c.Params = gin.Params{{Key: "org_id", Value: "org1"}}
		c.Set(principalContextKey, withOrgRolePermissions(auth.Principal{OrganizationID: "org1", UserID: testOrgOwner}, tenancy.OrgRoleViewer))

		billingNotAvailableHandler(Deps{})(c)

		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body: %s)", rec.Code, rec.Body.String())
		}
		var body notAvailable
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("unmarshal response: %v", err)
		}
		if body.Status != "not_available" {
			t.Fatalf("status = %q, want %q", body.Status, "not_available")
		}
		if body.Reason == "" {
			t.Fatal("reason is empty, want a real explanation")
		}
	})

	t.Run("403s for a caller in a different organization", func(t *testing.T) {
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/organizations/org1/billing/plans", nil)
		c.Params = gin.Params{{Key: "org_id", Value: "org1"}}
		c.Set(principalContextKey, withOrgRolePermissions(auth.Principal{OrganizationID: "org2"}, tenancy.OrgRoleOwner))

		billingNotAvailableHandler(Deps{})(c)

		if rec.Code != http.StatusForbidden {
			t.Fatalf("status = %d, want 403 (body: %s)", rec.Code, rec.Body.String())
		}
	})

	t.Run("403s for a tenant admin without an organization role", func(t *testing.T) {
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/organizations/org1/billing/plans", nil)
		c.Params = gin.Params{{Key: "org_id", Value: "org1"}}
		c.Set(principalContextKey, auth.Principal{OrganizationID: "org1", UserID: "tenant-admin", Role: tenancy.RoleAdmin, Permissions: map[string]struct{}{}})

		billingNotAvailableHandler(Deps{})(c)

		if rec.Code != http.StatusForbidden {
			t.Fatalf("status = %d, want 403 (body: %s)", rec.Code, rec.Body.String())
		}
	})
}
