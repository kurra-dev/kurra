package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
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
	gotFilter audit.Filter
}

func (f *fakeAuditStore) Record(context.Context, audit.Event) error {
	panic("not used by listAuditEventsHandler")
}

func (f *fakeAuditStore) ListForTenant(_ context.Context, tenantID string, filter audit.Filter) (audit.Page, error) {
	f.gotTenant = tenantID
	f.gotFilter = filter
	return f.page, f.err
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
		{"admin passes an audit:read gate", tenancy.RoleAdmin, http.StatusOK},
		{"security_manager passes an audit:read gate", tenancy.RoleSecurityManager, http.StatusOK},
		{"auditor passes an audit:read gate", tenancy.RoleAuditor, http.StatusOK},
		{"member fails an audit:read gate", tenancy.RoleMember, http.StatusForbidden},
		{"read_only fails an audit:read gate", tenancy.RoleReadOnly, http.StatusForbidden},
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
