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

func newTenantAdminRequest(method, tenantID string, body any) (*gin.Context, *httptest.ResponseRecorder) {
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	if body != nil {
		c.Request = httptest.NewRequest(method, "/api/v1/tenants/"+tenantID, adminJSONBody(body))
	} else {
		c.Request = httptest.NewRequest(method, "/api/v1/tenants/"+tenantID, nil)
	}
	c.Request.Header.Set("Content-Type", "application/json")
	c.Params = gin.Params{{Key: "tenant_id", Value: tenantID}}
	return c, rec
}

func TestGetTenantHandler(t *testing.T) {
	tenancyStore := &fakeAdminTenancyStore{tenants: map[string]tenancy.Tenant{
		"t1": {ID: "t1", OrganizationID: "org1", Name: "Platform Team", Slug: "platform"},
	}}
	deps := Deps{Tenancy: tenancyStore}

	t.Run("returns the tenant for a matching principal", func(t *testing.T) {
		c, rec := newTenantAdminRequest(http.MethodGet, "t1", nil)
		c.Set(principalContextKey, auth.Principal{TenantID: "t1"})

		getTenantHandler(deps)(c)

		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body: %s)", rec.Code, rec.Body.String())
		}
		var got tenancy.Tenant
		if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
			t.Fatalf("unmarshal response: %v", err)
		}
		if got.ID != "t1" || got.Name != "Platform Team" {
			t.Fatalf("got %+v, want t1/Platform Team", got)
		}
	})

	t.Run("rejects a mismatched tenant", func(t *testing.T) {
		c, rec := newTenantAdminRequest(http.MethodGet, "t1", nil)
		c.Set(principalContextKey, auth.Principal{TenantID: "other-tenant"})

		getTenantHandler(deps)(c)

		if rec.Code != http.StatusForbidden {
			t.Fatalf("status = %d, want 403 (body: %s)", rec.Code, rec.Body.String())
		}
	})

	t.Run("404s for a nonexistent (or soft-deleted) tenant", func(t *testing.T) {
		c, rec := newTenantAdminRequest(http.MethodGet, "does-not-exist", nil)
		c.Set(principalContextKey, auth.Principal{TenantID: "does-not-exist"})

		getTenantHandler(deps)(c)

		if rec.Code != http.StatusNotFound {
			t.Fatalf("status = %d, want 404 (body: %s)", rec.Code, rec.Body.String())
		}
	})
}

func TestUpdateTenantHandler(t *testing.T) {
	t.Run("renames on a valid request", func(t *testing.T) {
		tenancyStore := &fakeAdminTenancyStore{tenants: map[string]tenancy.Tenant{
			"t1": {ID: "t1", Name: "Platform Team", Slug: "platform"},
		}}
		deps := Deps{Tenancy: tenancyStore}

		c, rec := newTenantAdminRequest(http.MethodPut, "t1", map[string]string{"name": "Platform Team (renamed)"})
		c.Set(principalContextKey, auth.Principal{TenantID: "t1"})

		updateTenantHandler(deps)(c)

		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body: %s)", rec.Code, rec.Body.String())
		}
		var got tenancy.Tenant
		if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
			t.Fatalf("unmarshal response: %v", err)
		}
		if got.Name != "Platform Team (renamed)" || got.Slug != "platform" {
			t.Fatalf("got %+v, want name updated, slug unchanged", got)
		}
	})

	t.Run("rejects an empty name", func(t *testing.T) {
		tenancyStore := &fakeAdminTenancyStore{tenants: map[string]tenancy.Tenant{"t1": {ID: "t1"}}}
		deps := Deps{Tenancy: tenancyStore}

		c, rec := newTenantAdminRequest(http.MethodPut, "t1", map[string]string{"name": ""})
		c.Set(principalContextKey, auth.Principal{TenantID: "t1"})

		updateTenantHandler(deps)(c)

		if rec.Code != http.StatusUnprocessableEntity {
			t.Fatalf("status = %d, want 422 (body: %s)", rec.Code, rec.Body.String())
		}
	})

	t.Run("404s for a nonexistent tenant", func(t *testing.T) {
		deps := Deps{Tenancy: &fakeAdminTenancyStore{tenants: map[string]tenancy.Tenant{}}}

		c, rec := newTenantAdminRequest(http.MethodPut, "does-not-exist", map[string]string{"name": "New Name"})
		c.Set(principalContextKey, auth.Principal{TenantID: "does-not-exist"})

		updateTenantHandler(deps)(c)

		if rec.Code != http.StatusNotFound {
			t.Fatalf("status = %d, want 404 (body: %s)", rec.Code, rec.Body.String())
		}
	})
}

func newOrgTenantRequest(method, orgID, tenantID string, body any) (*gin.Context, *httptest.ResponseRecorder) {
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	path := "/api/v1/organizations/" + orgID + "/tenants/" + tenantID
	if body != nil {
		c.Request = httptest.NewRequest(method, path, adminJSONBody(body))
		c.Request.Header.Set("Content-Type", "application/json")
	} else {
		c.Request = httptest.NewRequest(method, path, nil)
	}
	c.Params = gin.Params{{Key: "org_id", Value: orgID}, {Key: "tenant_id", Value: tenantID}}
	return c, rec
}

func newDeleteOrgTenantRequest(orgID, tenantID string) (*gin.Context, *httptest.ResponseRecorder) {
	return newOrgTenantRequest(http.MethodDelete, orgID, tenantID, nil)
}

func TestUpdateOrgTenantHandler(t *testing.T) {
	t.Run("renames a tenant belonging to the organization", func(t *testing.T) {
		tenancyStore := &fakeAdminTenancyStore{tenants: map[string]tenancy.Tenant{
			"t1": {ID: "t1", OrganizationID: "org1", Name: "Platform Team", Slug: "platform"},
		}}
		deps := Deps{Tenancy: tenancyStore}

		c, rec := newOrgTenantRequest(http.MethodPut, "org1", "t1", map[string]string{"name": "Platform Team (renamed)"})
		c.Set(principalContextKey, auth.Principal{OrganizationID: "org1"})

		updateOrgTenantHandler(deps)(c)

		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body: %s)", rec.Code, rec.Body.String())
		}
		var got tenancy.Tenant
		if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
			t.Fatalf("unmarshal response: %v", err)
		}
		if got.Name != "Platform Team (renamed)" || got.Slug != "platform" {
			t.Fatalf("got %+v, want name updated, slug unchanged", got)
		}
	})

	t.Run("rejects an empty name", func(t *testing.T) {
		tenancyStore := &fakeAdminTenancyStore{tenants: map[string]tenancy.Tenant{
			"t1": {ID: "t1", OrganizationID: "org1"},
		}}
		deps := Deps{Tenancy: tenancyStore}

		c, rec := newOrgTenantRequest(http.MethodPut, "org1", "t1", map[string]string{"name": ""})
		c.Set(principalContextKey, auth.Principal{OrganizationID: "org1"})

		updateOrgTenantHandler(deps)(c)

		if rec.Code != http.StatusUnprocessableEntity {
			t.Fatalf("status = %d, want 422 (body: %s)", rec.Code, rec.Body.String())
		}
	})

	t.Run("404s a tenant that belongs to a different organization, not 403", func(t *testing.T) {
		tenancyStore := &fakeAdminTenancyStore{tenants: map[string]tenancy.Tenant{
			"t1": {ID: "t1", OrganizationID: "other-org"},
		}}
		deps := Deps{Tenancy: tenancyStore}

		c, rec := newOrgTenantRequest(http.MethodPut, "org1", "t1", map[string]string{"name": "New Name"})
		c.Set(principalContextKey, auth.Principal{OrganizationID: "org1"})

		updateOrgTenantHandler(deps)(c)

		if rec.Code != http.StatusNotFound {
			t.Fatalf("status = %d, want 404 (body: %s)", rec.Code, rec.Body.String())
		}
	})

	t.Run("404s a nonexistent tenant", func(t *testing.T) {
		deps := Deps{Tenancy: &fakeAdminTenancyStore{tenants: map[string]tenancy.Tenant{}}}

		c, rec := newOrgTenantRequest(http.MethodPut, "org1", "does-not-exist", map[string]string{"name": "New Name"})
		c.Set(principalContextKey, auth.Principal{OrganizationID: "org1"})

		updateOrgTenantHandler(deps)(c)

		if rec.Code != http.StatusNotFound {
			t.Fatalf("status = %d, want 404 (body: %s)", rec.Code, rec.Body.String())
		}
	})

	t.Run("rejects a mismatched organization before even looking at the tenant", func(t *testing.T) {
		deps := Deps{Tenancy: &fakeAdminTenancyStore{tenants: map[string]tenancy.Tenant{}}}

		c, rec := newOrgTenantRequest(http.MethodPut, "org1", "t1", map[string]string{"name": "New Name"})
		c.Set(principalContextKey, auth.Principal{OrganizationID: "other-org"})

		updateOrgTenantHandler(deps)(c)

		if rec.Code != http.StatusForbidden {
			t.Fatalf("status = %d, want 403 (body: %s)", rec.Code, rec.Body.String())
		}
	})
}

func TestDeleteOrgTenantHandler(t *testing.T) {
	t.Run("deletes a tenant belonging to the organization", func(t *testing.T) {
		tenancyStore := &fakeAdminTenancyStore{tenants: map[string]tenancy.Tenant{
			"t1": {ID: "t1", OrganizationID: "org1"},
		}}
		deps := Deps{Tenancy: tenancyStore}

		c, rec := newDeleteOrgTenantRequest("org1", "t1")
		c.Set(principalContextKey, auth.Principal{OrganizationID: "org1"})

		deleteOrgTenantHandler(deps)(c)

		if rec.Code != http.StatusNoContent {
			t.Fatalf("status = %d, want 204 (body: %s)", rec.Code, rec.Body.String())
		}
		if _, err := tenancyStore.GetTenant(c.Request.Context(), "t1"); err == nil {
			t.Fatal("expected tenant to be deleted from the fake store")
		}
	})

	t.Run("404s a tenant that belongs to a different organization, not 403", func(t *testing.T) {
		tenancyStore := &fakeAdminTenancyStore{tenants: map[string]tenancy.Tenant{
			"t1": {ID: "t1", OrganizationID: "other-org"},
		}}
		deps := Deps{Tenancy: tenancyStore}

		c, rec := newDeleteOrgTenantRequest("org1", "t1")
		c.Set(principalContextKey, auth.Principal{OrganizationID: "org1"})

		deleteOrgTenantHandler(deps)(c)

		if rec.Code != http.StatusNotFound {
			t.Fatalf("status = %d, want 404 (body: %s)", rec.Code, rec.Body.String())
		}
	})

	t.Run("404s a nonexistent tenant", func(t *testing.T) {
		deps := Deps{Tenancy: &fakeAdminTenancyStore{tenants: map[string]tenancy.Tenant{}}}

		c, rec := newDeleteOrgTenantRequest("org1", "does-not-exist")
		c.Set(principalContextKey, auth.Principal{OrganizationID: "org1"})

		deleteOrgTenantHandler(deps)(c)

		if rec.Code != http.StatusNotFound {
			t.Fatalf("status = %d, want 404 (body: %s)", rec.Code, rec.Body.String())
		}
	})

	t.Run("rejects a mismatched organization before even looking at the tenant", func(t *testing.T) {
		deps := Deps{Tenancy: &fakeAdminTenancyStore{tenants: map[string]tenancy.Tenant{}}}

		c, rec := newDeleteOrgTenantRequest("org1", "t1")
		c.Set(principalContextKey, auth.Principal{OrganizationID: "other-org"})

		deleteOrgTenantHandler(deps)(c)

		if rec.Code != http.StatusForbidden {
			t.Fatalf("status = %d, want 403 (body: %s)", rec.Code, rec.Body.String())
		}
	})
}
