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

func TestGetEntitlementsHandler_Edition(t *testing.T) {
	for _, tc := range []struct{ name, set, want string }{
		{"unset reports oss", "", EditionOSS},
		{"enterprise", EditionEnterprise, EditionEnterprise},
		{"saas", EditionSaaS, EditionSaaS},
	} {
		t.Run(tc.name, func(t *testing.T) {
			deps := Deps{Entitlement: &fakeEntitlementChecker{}, Edition: tc.set}
			rec := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(rec)
			c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/organizations/org1/entitlements", nil)
			c.Params = gin.Params{{Key: "org_id", Value: "org1"}}
			c.Set(principalContextKey, auth.Principal{OrganizationID: "org1", UserID: testOrgOwner, Role: tenancy.RoleReader})
			signInWithOrgRole(c, tenancy.OrgRoleViewer)

			getEntitlementsHandler(deps)(c)

			var got map[string]any
			if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
				t.Fatalf("unmarshal: %v", err)
			}
			if got["edition"] != tc.want {
				t.Fatalf("edition = %v, want %q (body: %s)", got["edition"], tc.want, rec.Body.String())
			}
		})
	}
}
