package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/org"
)

func newOrgAdminRequest(method, orgID string, body any) (*gin.Context, *httptest.ResponseRecorder) {
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	if body != nil {
		c.Request = httptest.NewRequest(method, "/api/v1/organizations/"+orgID, adminJSONBody(body))
	} else {
		c.Request = httptest.NewRequest(method, "/api/v1/organizations/"+orgID, nil)
	}
	c.Request.Header.Set("Content-Type", "application/json")
	c.Params = gin.Params{{Key: "org_id", Value: orgID}}
	return c, rec
}

func TestGetOrganizationHandler(t *testing.T) {
	orgStore := &fakeAdminOrgStore{organizations: map[string]org.Organization{
		"org1": {ID: "org1", Name: "Acme"},
	}}
	deps := Deps{Org: orgStore}

	t.Run("returns the organization for a matching principal", func(t *testing.T) {
		c, rec := newOrgAdminRequest(http.MethodGet, "org1", nil)
		c.Set(principalContextKey, auth.Principal{OrganizationID: "org1"})

		getOrganizationHandler(signInAsOrgOwner(c, deps))(c)

		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body: %s)", rec.Code, rec.Body.String())
		}
		var got org.Organization
		if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
			t.Fatalf("unmarshal response: %v", err)
		}
		if got.ID != "org1" || got.Name != "Acme" {
			t.Fatalf("got %+v, want org1/Acme", got)
		}
	})

	t.Run("rejects a mismatched organization", func(t *testing.T) {
		c, rec := newOrgAdminRequest(http.MethodGet, "org1", nil)
		c.Set(principalContextKey, auth.Principal{OrganizationID: "other-org"})

		getOrganizationHandler(signInAsOrgOwner(c, deps))(c)

		if rec.Code != http.StatusForbidden {
			t.Fatalf("status = %d, want 403 (body: %s)", rec.Code, rec.Body.String())
		}
	})

	t.Run("404s for a nonexistent (or soft-deleted) organization", func(t *testing.T) {
		c, rec := newOrgAdminRequest(http.MethodGet, "does-not-exist", nil)
		c.Set(principalContextKey, auth.Principal{OrganizationID: "does-not-exist"})

		getOrganizationHandler(signInAsOrgOwner(c, deps))(c)

		if rec.Code != http.StatusNotFound {
			t.Fatalf("status = %d, want 404 (body: %s)", rec.Code, rec.Body.String())
		}
	})
}

func TestUpdateOrganizationHandler(t *testing.T) {
	t.Run("renames on a valid request", func(t *testing.T) {
		orgStore := &fakeAdminOrgStore{organizations: map[string]org.Organization{
			"org1": {ID: "org1", Name: "Acme"},
		}}
		deps := Deps{Org: orgStore}

		c, rec := newOrgAdminRequest(http.MethodPut, "org1", map[string]string{"name": "Acme Corp"})
		c.Set(principalContextKey, auth.Principal{OrganizationID: "org1"})

		updateOrganizationHandler(signInAsOrgOwner(c, deps))(c)

		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body: %s)", rec.Code, rec.Body.String())
		}
		var got org.Organization
		if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
			t.Fatalf("unmarshal response: %v", err)
		}
		if got.Name != "Acme Corp" {
			t.Fatalf("got %+v, want name updated", got)
		}
	})

	t.Run("rejects an empty name", func(t *testing.T) {
		orgStore := &fakeAdminOrgStore{organizations: map[string]org.Organization{"org1": {ID: "org1"}}}
		deps := Deps{Org: orgStore}

		c, rec := newOrgAdminRequest(http.MethodPut, "org1", map[string]string{"name": ""})
		c.Set(principalContextKey, auth.Principal{OrganizationID: "org1"})

		updateOrganizationHandler(signInAsOrgOwner(c, deps))(c)

		if rec.Code != http.StatusUnprocessableEntity {
			t.Fatalf("status = %d, want 422 (body: %s)", rec.Code, rec.Body.String())
		}
	})

	t.Run("404s for a nonexistent organization", func(t *testing.T) {
		orgStore := &fakeAdminOrgStore{organizations: map[string]org.Organization{}}
		deps := Deps{Org: orgStore}

		c, rec := newOrgAdminRequest(http.MethodPut, "does-not-exist", map[string]string{"name": "New Name"})
		c.Set(principalContextKey, auth.Principal{OrganizationID: "does-not-exist"})

		updateOrganizationHandler(signInAsOrgOwner(c, deps))(c)

		if rec.Code != http.StatusNotFound {
			t.Fatalf("status = %d, want 404 (body: %s)", rec.Code, rec.Body.String())
		}
	})
}

func TestUpdateOrganizationHandler_NameRules(t *testing.T) {
	rename := func(t *testing.T, name string) (*httptest.ResponseRecorder, *fakeAdminOrgStore, *recordingAuditStore) {
		t.Helper()
		orgStore := &fakeAdminOrgStore{organizations: map[string]org.Organization{"org1": {ID: "org1", Name: "Acme"}}}
		auditLogger, auditStore := newRecordingAudit()
		deps := Deps{Org: orgStore, Audit: auditLogger}
		c, rec := newOrgAdminRequest(http.MethodPut, "org1", map[string]string{"name": name})
		c.Set(principalContextKey, auth.Principal{OrganizationID: "org1"})
		updateOrganizationHandler(signInAsOrgOwner(c, deps))(c)
		return rec, orgStore, auditStore
	}

	t.Run("trims the name and audits old and new", func(t *testing.T) {
		rec, store, auditStore := rename(t, "  Acme Corp  ")
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body: %s)", rec.Code, rec.Body.String())
		}
		if got := store.organizations["org1"].Name; got != "Acme Corp" {
			t.Fatalf("stored name = %q, want trimmed", got)
		}
		if len(auditStore.events) != 1 || auditStore.events[0].Detail != "" ||
			auditFieldJSON(auditStore.events[0], "changes") != `{"name":{"new":"Acme Corp","old":"Acme"}}` {
			t.Fatalf("audit events = %+v, want one with old and new name", auditStore.events)
		}
	})

	t.Run("rejects a whitespace-only name on the name field", func(t *testing.T) {
		rec, store, _ := rename(t, "   ")
		if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), `"name"`) {
			t.Fatalf("status = %d body = %s, want 422 naming name", rec.Code, rec.Body.String())
		}
		if store.organizations["org1"].Name != "Acme" {
			t.Fatalf("name changed despite the rejection")
		}
	})

	t.Run("accepts 80 characters and rejects 81", func(t *testing.T) {
		if rec, _, _ := rename(t, strings.Repeat("é", 80)); rec.Code != http.StatusOK {
			t.Fatalf("80 characters: status = %d, want 200", rec.Code)
		}
		rec, _, _ := rename(t, strings.Repeat("é", 81))
		if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), `"name"`) {
			t.Fatalf("81 characters: status = %d body = %s, want 422 naming name", rec.Code, rec.Body.String())
		}
	})
}

func TestListMyOrganizationsHandler(t *testing.T) {
	t.Run("an unattributed bearer token gets back its own organization", func(t *testing.T) {
		orgStore := &fakeAdminOrgStore{organizations: map[string]org.Organization{
			"org1": {ID: "org1", Name: "Acme"},
		}}
		deps := Deps{Org: orgStore, Tenancy: &fakeAdminTenancyStore{}}

		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/organizations", nil)
		c.Set(principalContextKey, auth.Principal{OrganizationID: "org1"}) // no UserID

		listMyOrganizationsHandler(deps)(c)

		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body: %s)", rec.Code, rec.Body.String())
		}
		var got struct {
			Data []org.Organization `json:"data"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
			t.Fatalf("unmarshal response: %v", err)
		}
		if len(got.Data) != 1 || got.Data[0].ID != "org1" {
			t.Fatalf("got %+v, want exactly [org1]", got.Data)
		}
	})

	t.Run("an attributed user gets back their membership-derived organizations", func(t *testing.T) {
		tenancyStore := &fakeAdminTenancyStore{orgsByUser: map[string][]org.Organization{
			"user1": {{ID: "org1", Name: "Acme"}, {ID: "org2", Name: "Globex"}},
		}}
		deps := Deps{Tenancy: tenancyStore}

		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/organizations", nil)
		c.Set(principalContextKey, auth.Principal{OrganizationID: "org1", UserID: "user1"})

		listMyOrganizationsHandler(deps)(c)

		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body: %s)", rec.Code, rec.Body.String())
		}
		var got struct {
			Data []org.Organization `json:"data"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
			t.Fatalf("unmarshal response: %v", err)
		}
		if len(got.Data) != 2 {
			t.Fatalf("got %+v, want 2 organizations", got.Data)
		}
	})
}
