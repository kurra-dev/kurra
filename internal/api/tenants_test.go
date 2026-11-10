package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/rbac/rbactest"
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
		auditLogger, auditStore := newRecordingAudit()
		deps := Deps{Tenancy: tenancyStore, Audit: auditLogger}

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
		if len(auditStore.events) != 1 {
			t.Fatalf("audit events = %+v, want one", auditStore.events)
		}
		ev := auditStore.events[0]
		if ev.Action != audit.ActionTenantUpdate || ev.Detail != "" || ev.Metadata["tenant_id"] != "t1" || ev.Metadata["slug"] != "platform" ||
			auditFieldJSON(ev, "changes") != `{"name":{"new":"Platform Team (renamed)","old":"Platform Team"}}` {
			t.Fatalf("audit event = %+v, want the old and new name", ev)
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
		auditLogger, auditStore := newRecordingAudit()
		deps := Deps{Tenancy: tenancyStore, Audit: auditLogger}

		c, rec := newOrgTenantRequest(http.MethodPut, "org1", "t1", map[string]string{"name": "Platform Team (renamed)"})
		c.Set(principalContextKey, auth.Principal{OrganizationID: "org1"})

		updateOrgTenantHandler(signInAsOrgOwner(c, deps))(c)

		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body: %s)", rec.Code, rec.Body.String())
		}
		if len(auditStore.events) != 1 ||
			auditFieldJSON(auditStore.events[0], "changes") != `{"name":{"new":"Platform Team (renamed)","old":"Platform Team"}}` {
			t.Fatalf("audit events = %+v, want one with the old and new name", auditStore.events)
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

		updateOrgTenantHandler(signInAsOrgOwner(c, deps))(c)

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

		updateOrgTenantHandler(signInAsOrgOwner(c, deps))(c)

		if rec.Code != http.StatusNotFound {
			t.Fatalf("status = %d, want 404 (body: %s)", rec.Code, rec.Body.String())
		}
	})

	t.Run("404s a nonexistent tenant", func(t *testing.T) {
		deps := Deps{Tenancy: &fakeAdminTenancyStore{tenants: map[string]tenancy.Tenant{}}}

		c, rec := newOrgTenantRequest(http.MethodPut, "org1", "does-not-exist", map[string]string{"name": "New Name"})
		c.Set(principalContextKey, auth.Principal{OrganizationID: "org1"})

		updateOrgTenantHandler(signInAsOrgOwner(c, deps))(c)

		if rec.Code != http.StatusNotFound {
			t.Fatalf("status = %d, want 404 (body: %s)", rec.Code, rec.Body.String())
		}
	})

	t.Run("rejects a mismatched organization before even looking at the tenant", func(t *testing.T) {
		deps := Deps{Tenancy: &fakeAdminTenancyStore{tenants: map[string]tenancy.Tenant{}}}

		c, rec := newOrgTenantRequest(http.MethodPut, "org1", "t1", map[string]string{"name": "New Name"})
		c.Set(principalContextKey, auth.Principal{OrganizationID: "other-org"})

		updateOrgTenantHandler(signInAsOrgOwner(c, deps))(c)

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

		deleteOrgTenantHandler(signInAsOrgOwner(c, deps))(c)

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

		deleteOrgTenantHandler(signInAsOrgOwner(c, deps))(c)

		if rec.Code != http.StatusNotFound {
			t.Fatalf("status = %d, want 404 (body: %s)", rec.Code, rec.Body.String())
		}
	})

	t.Run("404s a nonexistent tenant", func(t *testing.T) {
		deps := Deps{Tenancy: &fakeAdminTenancyStore{tenants: map[string]tenancy.Tenant{}}}

		c, rec := newDeleteOrgTenantRequest("org1", "does-not-exist")
		c.Set(principalContextKey, auth.Principal{OrganizationID: "org1"})

		deleteOrgTenantHandler(signInAsOrgOwner(c, deps))(c)

		if rec.Code != http.StatusNotFound {
			t.Fatalf("status = %d, want 404 (body: %s)", rec.Code, rec.Body.String())
		}
	})

	t.Run("rejects a mismatched organization before even looking at the tenant", func(t *testing.T) {
		deps := Deps{Tenancy: &fakeAdminTenancyStore{tenants: map[string]tenancy.Tenant{}}}

		c, rec := newDeleteOrgTenantRequest("org1", "t1")
		c.Set(principalContextKey, auth.Principal{OrganizationID: "other-org"})

		deleteOrgTenantHandler(signInAsOrgOwner(c, deps))(c)

		if rec.Code != http.StatusForbidden {
			t.Fatalf("status = %d, want 403 (body: %s)", rec.Code, rec.Body.String())
		}
	})
}

func newOrgMembersRequest(orgID string) (*gin.Context, *httptest.ResponseRecorder) {
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/organizations/"+orgID+"/members", nil)
	c.Params = gin.Params{{Key: "org_id", Value: orgID}}
	return c, rec
}

func TestListOrgMembersHandler(t *testing.T) {
	t.Run("groups a person's tenants/roles under one entry by email", func(t *testing.T) {
		// A User row is organization-scoped now (one per (organization_id,
		// email) — see tenancy.User's doc), so the same person's access to
		// t1 and t2 (both org1) is one User row with two memberships, not
		// two separate User rows; a different organization (t3/other-org)
		// gets its own, unrelated User row even with the same email.
		tenancyStore := &fakeAdminTenancyStore{
			tenants: map[string]tenancy.Tenant{
				"t1": {ID: "t1", OrganizationID: "org1", Name: "Platform"},
				"t2": {ID: "t2", OrganizationID: "org1", Name: "Staging"},
				"t3": {ID: "t3", OrganizationID: "other-org", Name: "Elsewhere"},
			},
			users: map[string]tenancy.User{
				"u1": {ID: "u1", OrganizationID: "org1", Email: "person@example.com"},
				"u3": {ID: "u3", OrganizationID: "other-org", Email: "person@example.com"},
			},
			memberships: map[string]bool{"u1|t1": true, "u1|t2": true, "u3|t3": true},
		}
		deps := Deps{Tenancy: tenancyStore}

		c, rec := newOrgMembersRequest("org1")
		c.Set(principalContextKey, auth.Principal{OrganizationID: "org1"})

		listOrgMembersHandler(signInAsOrgOwner(c, deps))(c)

		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body: %s)", rec.Code, rec.Body.String())
		}
		var got struct {
			Data []tenancy.OrgMember `json:"data"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
			t.Fatalf("unmarshal response: %v", err)
		}
		if len(got.Data) != 1 {
			t.Fatalf("got %d members, want 1 (deduped by email): %+v", len(got.Data), got.Data)
		}
		member := got.Data[0]
		if member.Email != "person@example.com" || len(member.Tenants) != 2 {
			// t3 belongs to a different org — must not leak in.
			t.Fatalf("got member %+v, want person@example.com with exactly org1's 2 tenants", member)
		}
	})

	t.Run("rejects a mismatched organization", func(t *testing.T) {
		deps := Deps{Tenancy: &fakeAdminTenancyStore{}}

		c, rec := newOrgMembersRequest("org1")
		c.Set(principalContextKey, auth.Principal{OrganizationID: "other-org"})

		listOrgMembersHandler(signInAsOrgOwner(c, deps))(c)

		if rec.Code != http.StatusForbidden {
			t.Fatalf("status = %d, want 403 (body: %s)", rec.Code, rec.Body.String())
		}
	})
}

func newGrantOrgTenantMemberRequest(orgID, tenantID string, body any) (*gin.Context, *httptest.ResponseRecorder) {
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	path := "/api/v1/organizations/" + orgID + "/tenants/" + tenantID + "/members"
	if body != nil {
		c.Request = httptest.NewRequest(http.MethodPost, path, adminJSONBody(body))
		c.Request.Header.Set("Content-Type", "application/json")
	} else {
		c.Request = httptest.NewRequest(http.MethodPost, path, nil)
	}
	c.Params = gin.Params{{Key: "org_id", Value: orgID}, {Key: "tenant_id", Value: tenantID}}
	return c, rec
}

func TestGrantOrgTenantMemberHandler(t *testing.T) {
	t.Run("creates a new tenant-scoped user for an org member with no access to this tenant yet", func(t *testing.T) {
		tenancyStore := newFakeMemberTenancy()
		tenancyStore.tenants = map[string]tenancy.Tenant{
			"t1": {ID: "t1", OrganizationID: "org1", Name: "Platform"},
		}
		deps := Deps{Tenancy: tenancyStore, RBAC: rbactest.NewStore()}

		c, rec := newGrantOrgTenantMemberRequest("org1", "t1", map[string]string{"email": "person@example.com", "role": "publisher"})
		// A system admin holds every permission, so the escalation rule passes.
		c.Set(principalContextKey, auth.Principal{OrganizationID: "org1", RoleID: "admin"})

		grantOrgTenantMemberHandler(signInAsOrgOwner(c, deps))(c)

		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body: %s)", rec.Code, rec.Body.String())
		}
		found := false
		for _, u := range tenancyStore.users {
			if u.OrganizationID == "org1" && u.Email == "person@example.com" {
				found = true
			}
		}
		if !found {
			t.Fatalf("expected a new org1-scoped user for person@example.com, got %+v", tenancyStore.users)
		}
	})

	t.Run("reuses the existing tenant-scoped user instead of creating a duplicate", func(t *testing.T) {
		tenancyStore := newFakeMemberTenancy(tenancy.User{ID: uidBob, OrganizationID: "org1", Email: "person@example.com"})
		tenancyStore.tenants = map[string]tenancy.Tenant{"t1": {ID: "t1", OrganizationID: "org1"}}
		deps := Deps{Tenancy: tenancyStore, RBAC: rbactest.NewStore()}

		c, rec := newGrantOrgTenantMemberRequest("org1", "t1", map[string]string{"email": "person@example.com", "role": "admin"})
		c.Set(principalContextKey, auth.Principal{OrganizationID: "org1", RoleID: "admin"})

		grantOrgTenantMemberHandler(signInAsOrgOwner(c, deps))(c)

		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body: %s)", rec.Code, rec.Body.String())
		}
		if len(tenancyStore.users) != 1 {
			t.Fatalf("expected the existing user to be reused, not duplicated: got %+v", tenancyStore.users)
		}
	})

	t.Run("rejects a missing email", func(t *testing.T) {
		ft := newFakeMemberTenancy()
		ft.tenants = map[string]tenancy.Tenant{"t1": {ID: "t1", OrganizationID: "org1"}}
		deps := Deps{Tenancy: ft, RBAC: rbactest.NewStore()}

		c, rec := newGrantOrgTenantMemberRequest("org1", "t1", map[string]string{"role": "publisher"})
		c.Set(principalContextKey, auth.Principal{OrganizationID: "org1", RoleID: "admin"})

		grantOrgTenantMemberHandler(signInAsOrgOwner(c, deps))(c)

		if rec.Code != http.StatusUnprocessableEntity {
			t.Fatalf("status = %d, want 422 (body: %s)", rec.Code, rec.Body.String())
		}
		if ft.addParams.Email != "" || len(ft.users) != 0 {
			t.Fatalf("nothing may be written: addParams %+v, users %+v", ft.addParams, ft.users)
		}
	})

	t.Run("rejects an invalid role", func(t *testing.T) {
		ft := newFakeMemberTenancy()
		ft.tenants = map[string]tenancy.Tenant{"t1": {ID: "t1", OrganizationID: "org1"}}
		deps := Deps{Tenancy: ft, RBAC: rbactest.NewStore()}

		c, rec := newGrantOrgTenantMemberRequest("org1", "t1", map[string]string{"email": "person@example.com", "role": "superuser"})
		c.Set(principalContextKey, auth.Principal{OrganizationID: "org1", RoleID: "admin"})

		grantOrgTenantMemberHandler(signInAsOrgOwner(c, deps))(c)

		if rec.Code != http.StatusUnprocessableEntity {
			t.Fatalf("status = %d, want 422 (body: %s)", rec.Code, rec.Body.String())
		}
		if ft.addParams.Email != "" || len(ft.users) != 0 {
			t.Fatalf("nothing may be written: addParams %+v, users %+v", ft.addParams, ft.users)
		}
	})

	t.Run("404s a tenant that belongs to a different organization, not 403", func(t *testing.T) {
		ft := newFakeMemberTenancy()
		ft.tenants = map[string]tenancy.Tenant{"t1": {ID: "t1", OrganizationID: "other-org"}}
		deps := Deps{Tenancy: ft, RBAC: rbactest.NewStore()}

		c, rec := newGrantOrgTenantMemberRequest("org1", "t1", map[string]string{"email": "person@example.com", "role": "publisher"})
		c.Set(principalContextKey, auth.Principal{OrganizationID: "org1", RoleID: "admin"})

		grantOrgTenantMemberHandler(signInAsOrgOwner(c, deps))(c)

		if rec.Code != http.StatusNotFound {
			t.Fatalf("status = %d, want 404 (body: %s)", rec.Code, rec.Body.String())
		}
		if ft.addParams.Email != "" || len(ft.users) != 0 {
			t.Fatalf("nothing may be written: addParams %+v, users %+v", ft.addParams, ft.users)
		}
	})

	t.Run("rejects a mismatched organization before even looking at the tenant", func(t *testing.T) {
		deps := Deps{Tenancy: newFakeMemberTenancy()}

		c, rec := newGrantOrgTenantMemberRequest("org1", "t1", map[string]string{"email": "person@example.com", "role": "publisher"})
		c.Set(principalContextKey, auth.Principal{OrganizationID: "other-org"})

		grantOrgTenantMemberHandler(signInAsOrgOwner(c, deps))(c)

		if rec.Code != http.StatusForbidden {
			t.Fatalf("status = %d, want 403 (body: %s)", rec.Code, rec.Body.String())
		}
	})
}
