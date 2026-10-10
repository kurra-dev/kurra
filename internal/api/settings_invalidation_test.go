package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/org"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

type recordingSettingsInvalidator struct {
	tenants []string
	all     int
}

func (r *recordingSettingsInvalidator) InvalidateTenant(tenantID string) {
	r.tenants = append(r.tenants, tenantID)
}
func (r *recordingSettingsInvalidator) InvalidateAll() { r.all++ }

func settingsDeps(inv *recordingSettingsInvalidator) Deps {
	return Deps{
		Tenancy:             &fakeAdminTenancyStore{tenants: map[string]tenancy.Tenant{"t1": {ID: "t1", OrganizationID: "org1"}}},
		Org:                 settingsOrgStore{&fakeAdminOrgStore{organizations: map[string]org.Organization{"org1": {ID: "org1"}}}},
		SettingsInvalidator: inv,
	}
}

func putSettings(t *testing.T, handler gin.HandlerFunc, method, path, body string, params gin.Params) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(method, path, strings.NewReader(body))
	c.Request.Header.Set("Content-Type", "application/json")
	c.Params = params
	c.Set(principalContextKey, withOrgRolePermissions(auth.Principal{TenantID: "t1", OrganizationID: "org1", UserID: "u1"}, tenancy.OrgRoleOwner))
	handler(c)
	return rec
}

// A write to a tenant's settings drops what was computed from them; the
// organization's change drops it for every tenant that inherits it.
func TestSettingsWritesInvalidateWhatWasComputedFromThem(t *testing.T) {
	const body = `{"settings":{"advisory_block_enabled":true}}`

	t.Run("tenant PUT", func(t *testing.T) {
		inv := &recordingSettingsInvalidator{}
		rec := putSettings(t, putTenantSettingsHandler(settingsDeps(inv)), http.MethodPut, "/api/v1/tenants/t1/settings", body, gin.Params{{Key: "tenant_id", Value: "t1"}})
		if rec.Code != http.StatusNoContent {
			t.Fatalf("status = %d (body: %s)", rec.Code, rec.Body.String())
		}
		if len(inv.tenants) != 1 || inv.tenants[0] != "t1" || inv.all != 0 {
			t.Errorf("invalidated tenants %v, all %d; want just t1", inv.tenants, inv.all)
		}
	})
	t.Run("organization PUT", func(t *testing.T) {
		inv := &recordingSettingsInvalidator{}
		rec := putSettings(t, putOrgSettingsHandler(settingsDeps(inv)), http.MethodPut, "/api/v1/organizations/org1/settings", body, gin.Params{{Key: "org_id", Value: "org1"}})
		if rec.Code != http.StatusNoContent {
			t.Fatalf("status = %d (body: %s)", rec.Code, rec.Body.String())
		}
		if inv.all != 1 || len(inv.tenants) != 0 {
			t.Errorf("invalidated tenants %v, all %d; want one InvalidateAll", inv.tenants, inv.all)
		}
	})
	t.Run("organization PATCH", func(t *testing.T) {
		inv := &recordingSettingsInvalidator{}
		rec := putSettings(t, patchOrgSettingsHandler(settingsDeps(inv)), http.MethodPatch, "/api/v1/organizations/org1/settings", `{"settings":{"advisory_block_enabled":true}}`, gin.Params{{Key: "org_id", Value: "org1"}})
		if rec.Code != http.StatusOK && rec.Code != http.StatusNoContent {
			t.Fatalf("status = %d (body: %s)", rec.Code, rec.Body.String())
		}
		if inv.all != 1 {
			t.Errorf("InvalidateAll called %d times, want 1", inv.all)
		}
	})
}

// A write that is refused changed nothing, so nothing is dropped.
func TestRejectedSettingsWritesInvalidateNothing(t *testing.T) {
	inv := &recordingSettingsInvalidator{}
	rec := putSettings(t, putTenantSettingsHandler(settingsDeps(inv)), http.MethodPut, "/api/v1/tenants/t1/settings",
		`{"settings":{"advisory_block_severity":"catastrophic"}}`, gin.Params{{Key: "tenant_id", Value: "t1"}})
	if rec.Code == http.StatusNoContent {
		t.Fatalf("an invalid severity was accepted (body: %s)", rec.Body.String())
	}
	if len(inv.tenants) != 0 || inv.all != 0 {
		t.Errorf("a refused write invalidated tenants %v, all %d", inv.tenants, inv.all)
	}
}
