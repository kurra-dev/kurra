package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/pagination"
	"github.com/kurra-dev/kurra/internal/rbac"
	"github.com/kurra-dev/kurra/internal/rbac/rbactest"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

// fakeAuditStore is a minimal audit.Store for listAuditEventsHandler
// tests — only ListForTenant is exercised, with a fixed page (the real
// join/ordering behavior is covered by internal/audit/postgres's own
// tests), mirroring fakeTenantAdvisoryStore in security_advisories_test.go.
type fakeAuditStore struct {
	page      audit.Page
	err       error
	gotTenant string
	gotOrg    string
	gotFilter audit.Filter

	// Exercised by TestListOrgActivityHandler only.
	actions            []string
	gotTenantIDs       []string
	gotIncludeOrgLevel bool
}

func (f *fakeAuditStore) Record(context.Context, audit.Event) error {
	panic("not used by listAuditEventsHandler")
}

func (f *fakeAuditStore) ListForTenant(_ context.Context, tenantID string, filter audit.Filter) (audit.Page, error) {
	f.gotTenant = tenantID
	f.gotFilter = filter
	return f.page, f.err
}

func (f *fakeAuditStore) ListDistinctActions(context.Context, string, audit.Filter) ([]string, error) {
	panic("not used by listAuditEventsHandler")
}

func (f *fakeAuditStore) ListForOrganization(_ context.Context, orgID string, filter audit.Filter) (audit.Page, error) {
	f.gotOrg = orgID
	f.gotFilter = filter
	return f.page, f.err
}

func (f *fakeAuditStore) ListForOrgTenants(_ context.Context, orgID string, tenantIDs []string, includeOrgLevel bool, filter audit.Filter) (audit.Page, error) {
	f.gotOrg = orgID
	f.gotTenantIDs = tenantIDs
	f.gotIncludeOrgLevel = includeOrgLevel
	f.gotFilter = filter
	return f.page, f.err
}

func (f *fakeAuditStore) ListDistinctActionsForOrgTenants(_ context.Context, orgID string, tenantIDs []string, includeOrgLevel bool, filter audit.Filter) ([]string, error) {
	f.gotOrg = orgID
	f.gotTenantIDs = tenantIDs
	f.gotIncludeOrgLevel = includeOrgLevel
	return f.actions, f.err
}

var _ audit.Store = (*fakeAuditStore)(nil)

func newAuditEventsRequest(deps Deps, tenantID, query string, principal auth.Principal) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/tenants/"+tenantID+"/audit-events?"+query, nil)
	c.Params = gin.Params{{Key: "tenant_id", Value: tenantID}}
	c.Set(principalContextKey, principal)
	listAuditEventsHandler(deps)(c)
	return w
}

func TestListAuditEventsHandler(t *testing.T) {
	checkedAt := time.Now().Truncate(time.Second)
	row := audit.Event{
		Actor: "user-1", Action: "tenant.update", Detail: "renamed",
		TenantID: "t1", CreatedAt: checkedAt,
	}

	t.Run("degrades to an empty page when AuditStore is unconfigured", func(t *testing.T) {
		w := newAuditEventsRequest(Deps{}, "t1", "", auth.Principal{TenantID: "t1"})
		if w.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body: %s)", w.Code, w.Body.String())
		}
		var body struct {
			Data []auditEventRow `json:"data"`
			Meta paginationMeta  `json:"meta"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		if len(body.Data) != 0 {
			t.Fatalf("expected an empty data array, got %+v", body.Data)
		}
		if body.Meta.HasMore {
			t.Fatalf("expected HasMore=false on the degraded empty page")
		}
	})

	t.Run("happy path returns rows plus next_cursor/has_more", func(t *testing.T) {
		store := &fakeAuditStore{page: audit.Page{
			Rows:       []audit.Event{row},
			NextCursor: "opaque-cursor",
			HasMore:    true,
		}}
		deps := Deps{AuditStore: store}
		w := newAuditEventsRequest(deps, "t1", "limit=10", auth.Principal{TenantID: "t1"})

		if w.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body: %s)", w.Code, w.Body.String())
		}
		var body struct {
			Data []auditEventRow `json:"data"`
			Meta paginationMeta  `json:"meta"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		if len(body.Data) != 1 {
			t.Fatalf("expected exactly one row, got %+v", body.Data)
		}
		got := body.Data[0]
		if got.Actor != "user-1" || got.Action != "tenant.update" || got.Detail != "renamed" {
			t.Fatalf("unexpected row: %+v", got)
		}
		if !got.CreatedAt.Equal(checkedAt) {
			t.Fatalf("CreatedAt = %v, want %v", got.CreatedAt, checkedAt)
		}
		if body.Meta.NextCursor != "opaque-cursor" || !body.Meta.HasMore {
			t.Fatalf("meta = %+v, want next_cursor=opaque-cursor, has_more=true", body.Meta)
		}
		if store.gotTenant != "t1" {
			t.Fatalf("ListForTenant called with tenant %q, want t1", store.gotTenant)
		}
		if store.gotFilter.Limit != 10 {
			t.Fatalf("filter.Limit = %d, want 10", store.gotFilter.Limit)
		}
	})

	t.Run("cross-tenant request is rejected the same way SameAdminTenant rejects every other admin route", func(t *testing.T) {
		store := &fakeAuditStore{page: audit.Page{Rows: []audit.Event{row}}}
		deps := Deps{AuditStore: store}
		// Principal is scoped to t2 but the path names t1.
		w := newAuditEventsRequest(deps, "t1", "", auth.Principal{TenantID: "t2"})

		if w.Code != http.StatusForbidden {
			t.Fatalf("status = %d, want 403 (body: %s)", w.Code, w.Body.String())
		}
		if store.gotTenant != "" {
			t.Fatalf("ListForTenant must not be called on a tenant mismatch, got tenant=%q", store.gotTenant)
		}
	})

	t.Run("500s when the Store errors", func(t *testing.T) {
		store := &fakeAuditStore{err: context.DeadlineExceeded}
		deps := Deps{AuditStore: store}
		w := newAuditEventsRequest(deps, "t1", "", auth.Principal{TenantID: "t1"})
		if w.Code != http.StatusInternalServerError {
			t.Fatalf("status = %d, want 500 (body: %s)", w.Code, w.Body.String())
		}
	})

	t.Run("400s an invalid cursor", func(t *testing.T) {
		store := &fakeAuditStore{err: pagination.ErrInvalidCursor}
		deps := Deps{AuditStore: store}
		w := newAuditEventsRequest(deps, "t1", "cursor=not-valid", auth.Principal{TenantID: "t1"})
		if w.Code != http.StatusBadRequest {
			t.Fatalf("status = %d, want 400 (body: %s)", w.Code, w.Body.String())
		}
	})

	t.Run("passes action/from/to through to the store's Filter", func(t *testing.T) {
		store := &fakeAuditStore{page: audit.Page{Rows: []audit.Event{row}}}
		deps := Deps{AuditStore: store}
		w := newAuditEventsRequest(deps, "t1", "action=tenant.update&from=2026-01-01T00:00:00Z&to=2026-01-02T00:00:00Z", auth.Principal{TenantID: "t1"})
		if w.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body: %s)", w.Code, w.Body.String())
		}
		if store.gotFilter.Action != "tenant.update" {
			t.Fatalf("filter.Action = %q, want tenant.update", store.gotFilter.Action)
		}
		wantFrom, _ := time.Parse(time.RFC3339, "2026-01-01T00:00:00Z")
		wantTo, _ := time.Parse(time.RFC3339, "2026-01-02T00:00:00Z")
		if !store.gotFilter.From.Equal(wantFrom) || !store.gotFilter.To.Equal(wantTo) {
			t.Fatalf("filter From/To = %v/%v, want %v/%v", store.gotFilter.From, store.gotFilter.To, wantFrom, wantTo)
		}
	})

	t.Run("400s a malformed from", func(t *testing.T) {
		store := &fakeAuditStore{page: audit.Page{Rows: []audit.Event{row}}}
		deps := Deps{AuditStore: store}
		w := newAuditEventsRequest(deps, "t1", "from=not-a-date", auth.Principal{TenantID: "t1"})
		if w.Code != http.StatusBadRequest {
			t.Fatalf("status = %d, want 400 (body: %s)", w.Code, w.Body.String())
		}
	})
}

// newOrgAuditEventsRequest signs principal in as its organization's owner.
func newOrgAuditEventsRequest(deps Deps, orgID, query string, principal auth.Principal) *httptest.ResponseRecorder {
	deps, principal = asOrgOwner(deps, principal)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/organizations/"+orgID+"/audit-events?"+query, nil)
	c.Params = gin.Params{{Key: "org_id", Value: orgID}}
	c.Set(principalContextKey, principal)
	listOrgAuditEventsHandler(deps)(c)
	return w
}

// TestListOrgAuditEventsHandler mirrors TestListAuditEventsHandler's
// coverage for the organization-scoped counterpart — same behaviors,
// gated by the organization role's org_audit:read (RequireOrgPermission)
// instead of tenant identity (SameAdminTenant).
func TestListOrgAuditEventsHandler(t *testing.T) {
	checkedAt := time.Now().Truncate(time.Second)
	row := audit.Event{
		Actor: "owner-1", Action: "organization.update", Detail: `renamed to "Acme"`,
		OrganizationID: "org1", CreatedAt: checkedAt,
	}

	t.Run("degrades to an empty page when AuditStore is unconfigured", func(t *testing.T) {
		w := newOrgAuditEventsRequest(Deps{}, "org1", "", auth.Principal{OrganizationID: "org1"})
		if w.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body: %s)", w.Code, w.Body.String())
		}
	})

	t.Run("happy path returns rows plus next_cursor/has_more", func(t *testing.T) {
		store := &fakeAuditStore{page: audit.Page{
			Rows:       []audit.Event{row},
			NextCursor: "opaque-cursor",
			HasMore:    true,
		}}
		deps := Deps{AuditStore: store}
		w := newOrgAuditEventsRequest(deps, "org1", "limit=10", auth.Principal{OrganizationID: "org1"})

		if w.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body: %s)", w.Code, w.Body.String())
		}
		var body struct {
			Data []auditEventRow `json:"data"`
			Meta paginationMeta  `json:"meta"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		if len(body.Data) != 1 || body.Data[0].Actor != "owner-1" || body.Data[0].OrganizationID != "org1" {
			t.Fatalf("unexpected body: %+v", body.Data)
		}
		if body.Meta.NextCursor != "opaque-cursor" || !body.Meta.HasMore {
			t.Fatalf("meta = %+v, want next_cursor=opaque-cursor, has_more=true", body.Meta)
		}
		if store.gotOrg != "org1" {
			t.Fatalf("ListForOrganization called with org %q, want org1", store.gotOrg)
		}
		if store.gotFilter.Limit != 10 {
			t.Fatalf("filter.Limit = %d, want 10", store.gotFilter.Limit)
		}
	})

	t.Run("cross-organization request is rejected", func(t *testing.T) {
		store := &fakeAuditStore{page: audit.Page{Rows: []audit.Event{row}}}
		deps := Deps{AuditStore: store}
		// Principal belongs to a different organization than the path names.
		w := newOrgAuditEventsRequest(deps, "org1", "", auth.Principal{OrganizationID: "org2"})

		if w.Code != http.StatusForbidden {
			t.Fatalf("status = %d, want 403 (body: %s)", w.Code, w.Body.String())
		}
		if store.gotOrg != "" {
			t.Fatalf("ListForOrganization must not be called on an org mismatch, got org=%q", store.gotOrg)
		}
	})

	t.Run("a tenant admin with no organization membership is refused", func(t *testing.T) {
		store := &fakeAuditStore{page: audit.Page{Rows: []audit.Event{row}}}
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/organizations/org1/audit-events", nil)
		c.Params = gin.Params{{Key: "org_id", Value: "org1"}}
		c.Set(principalContextKey, auth.Principal{OrganizationID: "org1", UserID: "tenant-admin", Role: tenancy.RoleAdmin, Permissions: map[string]struct{}{string(rbac.PermissionAuditRead): {}}})
		listOrgAuditEventsHandler(Deps{AuditStore: store})(c)
		if w.Code != http.StatusForbidden || store.gotOrg != "" {
			t.Fatalf("status = %d, store called for %q; want 403 and no store call", w.Code, store.gotOrg)
		}
	})

	t.Run("500s when the Store errors", func(t *testing.T) {
		store := &fakeAuditStore{err: context.DeadlineExceeded}
		deps := Deps{AuditStore: store}
		w := newOrgAuditEventsRequest(deps, "org1", "", auth.Principal{OrganizationID: "org1"})
		if w.Code != http.StatusInternalServerError {
			t.Fatalf("status = %d, want 500 (body: %s)", w.Code, w.Body.String())
		}
	})

	t.Run("400s an invalid cursor", func(t *testing.T) {
		store := &fakeAuditStore{err: pagination.ErrInvalidCursor}
		deps := Deps{AuditStore: store}
		w := newOrgAuditEventsRequest(deps, "org1", "cursor=not-valid", auth.Principal{OrganizationID: "org1"})
		if w.Code != http.StatusBadRequest {
			t.Fatalf("status = %d, want 400 (body: %s)", w.Code, w.Body.String())
		}
	})

	t.Run("passes action/from/to through to the store's Filter", func(t *testing.T) {
		store := &fakeAuditStore{page: audit.Page{Rows: []audit.Event{row}}}
		deps := Deps{AuditStore: store}
		w := newOrgAuditEventsRequest(deps, "org1", "action=organization.update&from=2026-01-01T00:00:00Z&to=2026-01-02T00:00:00Z", auth.Principal{OrganizationID: "org1"})
		if w.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body: %s)", w.Code, w.Body.String())
		}
		if store.gotFilter.Action != "organization.update" {
			t.Fatalf("filter.Action = %q, want organization.update", store.gotFilter.Action)
		}
	})

	t.Run("400s a malformed from", func(t *testing.T) {
		store := &fakeAuditStore{page: audit.Page{Rows: []audit.Event{row}}}
		deps := Deps{AuditStore: store}
		w := newOrgAuditEventsRequest(deps, "org1", "from=not-a-date", auth.Principal{OrganizationID: "org1"})
		if w.Code != http.StatusBadRequest {
			t.Fatalf("status = %d, want 400 (body: %s)", w.Code, w.Body.String())
		}
	})
}

// TestRequireAdminPermission_AuditRead exercises the audit:read gate
// itself through the real middleware (RequireAdminPermission) backed by
// internal/rbac/rbactest's fixture — same pattern as
// TestRequirePermission_RoleDistinctions in rbac_test.go — rather than a
// hand-rolled fake permission checker, per the task's instruction to
// verify RBAC gating against a real fixture.
func TestRequireAdminPermission_AuditRead(t *testing.T) {
	cases := []struct {
		name string
		role tenancy.Role
		want int // http.StatusOK if the gate should pass (no abort)
	}{
		{"admin passes an audit read gate", tenancy.RoleAdmin, http.StatusOK},
		{"security_manager passes an audit read gate", tenancy.RoleSecurityManager, http.StatusOK},
		{"auditor passes an audit read gate", tenancy.RoleAuditor, http.StatusOK},
		{"publisher fails an audit read gate", tenancy.RolePublisher, http.StatusForbidden},
		{"reader fails an audit read gate", tenancy.RoleReader, http.StatusForbidden},
	}
	resolver := NewPermissionResolver(rbactest.NewStore(), nil)
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			principal := auth.Principal{Role: tc.role, RoleID: string(tc.role)}
			resolvePrincipalPermissions(context.Background(), resolver, &principal)
			c, rec := newRBACTestContext(principal)
			RequireAdminPermission(rbac.PermissionAuditRead)(c)
			if tc.want == http.StatusOK {
				if c.IsAborted() {
					t.Fatalf("expected the gate to pass (no abort), got status %d", rec.Code)
				}
				return
			}
			if !c.IsAborted() || rec.Code != tc.want {
				t.Fatalf("status = %d, aborted = %v, want %d aborted", rec.Code, c.IsAborted(), tc.want)
			}
		})
	}
}

// newOrgActivityRequest signs principal in as its organization's owner.
func newOrgActivityRequest(deps Deps, orgID, query string, principal auth.Principal) *httptest.ResponseRecorder {
	deps, principal = asOrgOwner(deps, principal)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/organizations/"+orgID+"/activity?"+query, nil)
	c.Params = gin.Params{{Key: "org_id", Value: orgID}}
	c.Set(principalContextKey, principal)
	listOrgActivityHandler(deps)(c)
	return w
}

// TestListOrgActivityHandler covers listOrgActivityHandler's own
// concerns beyond what TestListOrgAuditEventsHandler already proves for
// the shared RequireOrgPermission/parseAuditListQuery machinery: tenant-scope
// resolution (all-org-tenants vs. one tenant_id, validated against the
// path organization) and the available_actions meta field. fakeAuditStore
// here is the enterprise/auditexport-style fixture, extended in
// audit_events_test.go's own copy to also implement ListForOrgTenants/
// ListDistinctActionsForOrgTenants.
func TestListOrgActivityHandler(t *testing.T) {
	checkedAt := time.Now().Truncate(time.Second)
	row := audit.Event{
		Actor: "user-1", Action: "tenant.update", Detail: "renamed",
		TenantID: "t1", OrganizationID: "", CreatedAt: checkedAt,
	}
	tenancyStore := &fakeAdminTenancyStore{tenants: map[string]tenancy.Tenant{
		"t1": {ID: "t1", OrganizationID: "org1"},
		"t2": {ID: "t2", OrganizationID: "org1"},
		"t3": {ID: "t3", OrganizationID: "org2"},
	}}

	t.Run("degrades to an empty page when AuditStore is unconfigured", func(t *testing.T) {
		w := newOrgActivityRequest(Deps{Tenancy: tenancyStore}, "org1", "", auth.Principal{OrganizationID: "org1"})
		if w.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body: %s)", w.Code, w.Body.String())
		}
	})

	t.Run("no tenant_id resolves to every tenant of the org, org-level included", func(t *testing.T) {
		store := &fakeAuditStore{page: audit.Page{Rows: []audit.Event{row}}}
		deps := Deps{AuditStore: store, Tenancy: tenancyStore}
		w := newOrgActivityRequest(deps, "org1", "", auth.Principal{OrganizationID: "org1"})

		if w.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body: %s)", w.Code, w.Body.String())
		}
		if !store.gotIncludeOrgLevel {
			t.Fatalf("expected includeOrgLevel=true when no tenant_id filter is set")
		}
		gotSet := map[string]bool{}
		for _, id := range store.gotTenantIDs {
			gotSet[id] = true
		}
		if len(store.gotTenantIDs) != 2 || !gotSet["t1"] || !gotSet["t2"] {
			t.Fatalf("gotTenantIDs = %v, want exactly {t1, t2} (org1's own tenants)", store.gotTenantIDs)
		}
	})

	t.Run("tenant_id narrows to that one tenant, org-level excluded", func(t *testing.T) {
		store := &fakeAuditStore{page: audit.Page{Rows: []audit.Event{row}}}
		deps := Deps{AuditStore: store, Tenancy: tenancyStore}
		w := newOrgActivityRequest(deps, "org1", "tenant_id=t1", auth.Principal{OrganizationID: "org1"})

		if w.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body: %s)", w.Code, w.Body.String())
		}
		if store.gotIncludeOrgLevel {
			t.Fatalf("expected includeOrgLevel=false when tenant_id is set")
		}
		if len(store.gotTenantIDs) != 1 || store.gotTenantIDs[0] != "t1" {
			t.Fatalf("gotTenantIDs = %v, want exactly [t1]", store.gotTenantIDs)
		}
	})

	t.Run("tenant_id belonging to another organization is rejected", func(t *testing.T) {
		store := &fakeAuditStore{page: audit.Page{Rows: []audit.Event{row}}}
		deps := Deps{AuditStore: store, Tenancy: tenancyStore}
		w := newOrgActivityRequest(deps, "org1", "tenant_id=t3", auth.Principal{OrganizationID: "org1"})

		if w.Code != http.StatusForbidden {
			t.Fatalf("status = %d, want 403 (body: %s)", w.Code, w.Body.String())
		}
		if store.gotTenantIDs != nil {
			t.Fatalf("ListForOrgTenants must not be called on a foreign tenant_id, got %v", store.gotTenantIDs)
		}
	})

	t.Run("unknown tenant_id is a 400, not a 500", func(t *testing.T) {
		store := &fakeAuditStore{page: audit.Page{Rows: []audit.Event{row}}}
		deps := Deps{AuditStore: store, Tenancy: tenancyStore}
		w := newOrgActivityRequest(deps, "org1", "tenant_id=does-not-exist", auth.Principal{OrganizationID: "org1"})

		if w.Code != http.StatusBadRequest {
			t.Fatalf("status = %d, want 400 (body: %s)", w.Code, w.Body.String())
		}
	})

	t.Run("cross-organization request is rejected before any store call", func(t *testing.T) {
		store := &fakeAuditStore{page: audit.Page{Rows: []audit.Event{row}}}
		deps := Deps{AuditStore: store, Tenancy: tenancyStore}
		w := newOrgActivityRequest(deps, "org1", "", auth.Principal{OrganizationID: "org2"})

		if w.Code != http.StatusForbidden {
			t.Fatalf("status = %d, want 403 (body: %s)", w.Code, w.Body.String())
		}
		if store.gotTenantIDs != nil {
			t.Fatalf("ListForOrgTenants must not be called on an org mismatch, got %v", store.gotTenantIDs)
		}
	})

	t.Run("actor filter passes through to the store's Filter", func(t *testing.T) {
		store := &fakeAuditStore{page: audit.Page{Rows: []audit.Event{row}}}
		deps := Deps{AuditStore: store, Tenancy: tenancyStore}
		w := newOrgActivityRequest(deps, "org1", "actor=user-1", auth.Principal{OrganizationID: "org1"})

		if w.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body: %s)", w.Code, w.Body.String())
		}
		if store.gotFilter.Actor != "user-1" {
			t.Fatalf("filter.Actor = %q, want user-1", store.gotFilter.Actor)
		}
	})

	t.Run("meta.available_actions reflects the store's distinct-actions result", func(t *testing.T) {
		store := &fakeAuditStore{
			page:    audit.Page{Rows: []audit.Event{row}},
			actions: []string{"tenant.update", "organization.update"},
		}
		deps := Deps{AuditStore: store, Tenancy: tenancyStore}
		w := newOrgActivityRequest(deps, "org1", "", auth.Principal{OrganizationID: "org1"})

		var body struct {
			Meta orgActivityMeta `json:"meta"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		want := []string{"organization.update", "tenant.update"}
		if len(body.Meta.AvailableActions) != 2 || body.Meta.AvailableActions[0] != want[0] || body.Meta.AvailableActions[1] != want[1] {
			t.Fatalf("available_actions = %v, want %v (sorted)", body.Meta.AvailableActions, want)
		}
	})

	t.Run("500s when the store errors", func(t *testing.T) {
		store := &fakeAuditStore{err: context.DeadlineExceeded}
		deps := Deps{AuditStore: store, Tenancy: tenancyStore}
		w := newOrgActivityRequest(deps, "org1", "", auth.Principal{OrganizationID: "org1"})
		if w.Code != http.StatusInternalServerError {
			t.Fatalf("status = %d, want 500 (body: %s)", w.Code, w.Body.String())
		}
	})

	t.Run("repeated tenant_id, actor and action pass through with IN semantics", func(t *testing.T) {
		store := &fakeAuditStore{page: audit.Page{Rows: []audit.Event{row}}}
		deps := Deps{AuditStore: store, Tenancy: tenancyStore}
		w := newOrgActivityRequest(deps, "org1",
			"tenant_id=t1&tenant_id=t2&tenant_id=t1&actor=u1&actor=u2&action=a&action=b&action=",
			auth.Principal{OrganizationID: "org1"})
		if w.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body: %s)", w.Code, w.Body.String())
		}
		if store.gotIncludeOrgLevel || len(store.gotTenantIDs) != 2 || store.gotTenantIDs[0] != "t1" || store.gotTenantIDs[1] != "t2" {
			t.Fatalf("tenants = %v org=%v, want [t1 t2] without org-level", store.gotTenantIDs, store.gotIncludeOrgLevel)
		}
		if got := store.gotFilter.ActorSet(); len(got) != 2 || got[0] != "u1" || got[1] != "u2" {
			t.Fatalf("ActorSet = %v", got)
		}
		if got := store.gotFilter.ActionSet(); len(got) != 2 || got[0] != "a" || got[1] != "b" {
			t.Fatalf("ActionSet = %v", got)
		}
		var body struct {
			Meta orgActivityMeta `json:"meta"`
		}
		_ = json.Unmarshal(w.Body.Bytes(), &body)
		if !body.Meta.MultiFilter {
			t.Fatalf("meta.multi_filter must be true")
		}
	})

	t.Run("one foreign tenant among several is rejected before any store call", func(t *testing.T) {
		store := &fakeAuditStore{page: audit.Page{Rows: []audit.Event{row}}}
		deps := Deps{AuditStore: store, Tenancy: tenancyStore}
		w := newOrgActivityRequest(deps, "org1", "tenant_id=t1&tenant_id=t3", auth.Principal{OrganizationID: "org1"})
		if w.Code != http.StatusForbidden {
			t.Fatalf("status = %d, want 403 (body: %s)", w.Code, w.Body.String())
		}
		if store.gotTenantIDs != nil {
			t.Fatalf("store must not be called, got %v", store.gotTenantIDs)
		}
	})

	t.Run("too many values is a 400", func(t *testing.T) {
		store := &fakeAuditStore{}
		deps := Deps{AuditStore: store, Tenancy: tenancyStore}
		q := ""
		for i := 0; i <= maxMultiValues; i++ {
			q += "actor=u" + strconv.Itoa(i) + "&"
		}
		w := newOrgActivityRequest(deps, "org1", q, auth.Principal{OrganizationID: "org1"})
		if w.Code != http.StatusBadRequest {
			t.Fatalf("status = %d, want 400", w.Code)
		}
	})

	t.Run("an old-format cursor is passed to the store untouched", func(t *testing.T) {
		store := &fakeAuditStore{}
		deps := Deps{AuditStore: store, Tenancy: tenancyStore}
		old := pagination.Encode(checkedAt.Format(time.RFC3339Nano), "00000000-0000-0000-0000-000000000001")
		newOrgActivityRequest(deps, "org1", "cursor="+old, auth.Principal{OrganizationID: "org1"})
		if store.gotFilter.Cursor != old {
			t.Fatalf("cursor = %q, want %q", store.gotFilter.Cursor, old)
		}
	})

	t.Run("400s an invalid cursor", func(t *testing.T) {
		store := &fakeAuditStore{err: pagination.ErrInvalidCursor}
		deps := Deps{AuditStore: store, Tenancy: tenancyStore}
		w := newOrgActivityRequest(deps, "org1", "cursor=not-valid", auth.Principal{OrganizationID: "org1"})
		if w.Code != http.StatusBadRequest {
			t.Fatalf("status = %d, want 400 (body: %s)", w.Code, w.Body.String())
		}
	})
}

// TestAuditFeeds_Metadata: every audit feed returns an event's metadata
// with the client ip but without the user agent, and omits it when nothing
// else is left.
func TestAuditFeeds_Metadata(t *testing.T) {
	exchange := audit.Event{
		Actor: "sp:11111111-1111-1111-1111-111111111111", Action: "workload_identity.exchange.success",
		TenantID: "t1", OrganizationID: "org1", CreatedAt: time.Now(),
		Metadata: map[string]any{
			"ci_actor":             "octocat",
			"service_principal_id": "11111111-1111-1111-1111-111111111111",
			"ip":                   "203.0.113.7",
			"user_agent":           "curl/8.0",
		},
	}
	originOnly := audit.Event{
		Actor: "u1", Action: "tenant.update", TenantID: "t1", CreatedAt: time.Now(),
		Metadata: map[string]any{"user_agent": "curl/8.0"},
	}
	tenancyStore := &fakeAdminTenancyStore{tenants: map[string]tenancy.Tenant{"t1": {ID: "t1", OrganizationID: "org1"}}}
	feeds := map[string]func(Deps) *httptest.ResponseRecorder{
		"tenant audit-events": func(d Deps) *httptest.ResponseRecorder {
			return newAuditEventsRequest(d, "t1", "", auth.Principal{TenantID: "t1"})
		},
		"org audit-events": func(d Deps) *httptest.ResponseRecorder {
			return newOrgAuditEventsRequest(d, "org1", "", auth.Principal{OrganizationID: "org1"})
		},
		"org activity": func(d Deps) *httptest.ResponseRecorder {
			return newOrgActivityRequest(d, "org1", "", auth.Principal{OrganizationID: "org1"})
		},
	}
	for name, call := range feeds {
		t.Run(name, func(t *testing.T) {
			store := &fakeAuditStore{page: audit.Page{Rows: []audit.Event{exchange, originOnly}}}
			w := call(Deps{AuditStore: store, Tenancy: tenancyStore})
			if w.Code != http.StatusOK {
				t.Fatalf("status = %d, want 200 (body: %s)", w.Code, w.Body.String())
			}
			var body struct {
				Data []map[string]any `json:"data"`
			}
			if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
				t.Fatalf("unmarshal: %v", err)
			}
			if len(body.Data) != 2 {
				t.Fatalf("rows = %d, want 2", len(body.Data))
			}
			meta, _ := body.Data[0]["metadata"].(map[string]any)
			if meta["ci_actor"] != "octocat" || meta["service_principal_id"] != "11111111-1111-1111-1111-111111111111" {
				t.Fatalf("metadata = %v, want ci_actor and service_principal_id", meta)
			}
			if meta["ip"] != "203.0.113.7" {
				t.Fatalf("metadata = %v, want ip 203.0.113.7", meta)
			}
			if _, ok := meta["user_agent"]; ok {
				t.Fatalf("metadata = %v, must not carry user_agent", meta)
			}
			if _, ok := body.Data[1]["metadata"]; ok {
				t.Fatalf("row = %v, want no metadata when only the user agent was recorded", body.Data[1])
			}
			if _, ok := exchange.Metadata["user_agent"]; !ok {
				t.Fatal("redaction must not modify the stored event's metadata")
			}
		})
	}

	t.Run("my activity carries metadata without the user agent", func(t *testing.T) {
		own := newFakeActivityEvent("t1", "u1", "org.membership.grant", time.Now())
		own.Metadata = map[string]any{"target_user_id": "u2", "role": "owner", "ip": "203.0.113.7", "user_agent": "curl/8.0"}
		deps := Deps{
			AuditStore: &fakeMyActivityStore{events: []audit.Event{own}},
			Tenancy: &fakeAdminTenancyStore{
				tenants:     map[string]tenancy.Tenant{"t1": {ID: "t1", OrganizationID: "org1", Name: "Default"}},
				memberships: map[string]bool{"u1|t1": true},
			},
		}
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/me/activity", nil)
		c.Set(principalContextKey, auth.Principal{TenantID: "t1", OrganizationID: "org1", UserID: "u1"})
		listMyActivityHandler(deps)(c)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body: %s)", rec.Code, rec.Body.String())
		}
		body := rec.Body.String()
		if !strings.Contains(body, `"action":"org.membership.grant"`) {
			t.Fatalf("body = %s, want my own event", body)
		}
		if !strings.Contains(body, `"target_user_id":"u2"`) || !strings.Contains(body, `"ip":"203.0.113.7"`) {
			t.Fatalf("body = %s, want the event's metadata", body)
		}
		if strings.Contains(body, "curl/8.0") {
			t.Fatalf("body = %s, must not carry the user agent", body)
		}
	})
}
