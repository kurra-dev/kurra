package api

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/rbac"
	"github.com/kurra-dev/kurra/internal/rbac/rbactest"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

// ctxStrictAuditStore fails a write whose context is already done, like the
// database does, so a handler that audits on a cancelled request context
// loses the event.
type ctxStrictAuditStore struct {
	recordingAuditStore
}

func (s *ctxStrictAuditStore) Record(ctx context.Context, e audit.Event) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return s.recordingAuditStore.Record(ctx, e)
}

func newStrictAudit() (*audit.Logger, *ctxStrictAuditStore) {
	store := &ctxStrictAuditStore{}
	return audit.NewLogger(slog.New(slog.NewTextHandler(io.Discard, nil)), store), store
}

// cancellingTokenStore cancels the request context once the mint has
// committed, modelling a client that disconnects before the audit write.
type cancellingTokenStore struct {
	*fakeMyTokenStore
	cancel context.CancelFunc
}

func (s *cancellingTokenStore) CreateScopedToken(ctx context.Context, tenantID, name string, role tenancy.Role, createdBy string, expiresAt *time.Time, scope auth.TokenScope) (auth.Token, error) {
	tok, err := s.fakeMyTokenStore.CreateScopedToken(ctx, tenantID, name, role, createdBy, expiresAt, scope)
	s.cancel()
	return tok, err
}

type cancellingTenancyStore struct {
	*fakeAdminTenancyStore
	cancel context.CancelFunc
}

func (s *cancellingTenancyStore) UpdateTenant(ctx context.Context, id, name string) (tenancy.Tenant, error) {
	t, err := s.fakeAdminTenancyStore.UpdateTenant(ctx, id, name)
	s.cancel()
	return t, err
}

func TestAuditSurvivesClientDisconnect(t *testing.T) {
	tests := []struct {
		name   string
		status int
		action string
		run    func(t *testing.T, logger *audit.Logger, cancel context.CancelFunc, ctx context.Context) *httptest.ResponseRecorder
	}{
		{
			name:   "create my token",
			status: http.StatusCreated,
			action: audit.ActionTokenCreate,
			run: func(t *testing.T, logger *audit.Logger, cancel context.CancelFunc, ctx context.Context) *httptest.ResponseRecorder {
				deps := Deps{Tokens: &cancellingTokenStore{fakeMyTokenStore: &fakeMyTokenStore{}, cancel: cancel}, Audit: logger}
				rec := httptest.NewRecorder()
				c, _ := gin.CreateTestContext(rec)
				c.Request = httptest.NewRequest(http.MethodPost, "/api/v1/me/tokens",
					adminJSONBody(map[string]any{"name": "laptop", "permissions": rbactest.Keys(rbac.PermissionOCIPull)})).WithContext(ctx)
				c.Request.Header.Set("Content-Type", "application/json")
				c.Set(principalContextKey, auth.Principal{TenantID: "t1", UserID: "u1", Role: tenancy.RolePublisher,
					Permissions: rbactest.Set(rbac.PermissionOCIPull, rbac.PermissionTokensSelf)})
				createMyTokenHandler(deps)(c)
				return rec
			},
		},
		{
			name:   "rename tenant",
			status: http.StatusOK,
			action: audit.ActionTenantUpdate,
			run: func(t *testing.T, logger *audit.Logger, cancel context.CancelFunc, ctx context.Context) *httptest.ResponseRecorder {
				store := &cancellingTenancyStore{
					fakeAdminTenancyStore: &fakeAdminTenancyStore{tenants: map[string]tenancy.Tenant{"t1": {ID: "t1", Name: "Old", Slug: "old"}}},
					cancel:                cancel,
				}
				deps := Deps{Tenancy: store, Audit: logger}
				c, rec := newTenantAdminRequest(http.MethodPut, "t1", map[string]string{"name": "New"})
				c.Request = c.Request.WithContext(ctx)
				c.Set(principalContextKey, auth.Principal{TenantID: "t1", UserID: "u1"})
				updateTenantHandler(deps)(c)
				return rec
			},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			logger, store := newStrictAudit()
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()

			rec := tc.run(t, logger, cancel, ctx)

			if rec.Code != tc.status {
				t.Fatalf("status = %d, want %d (%s)", rec.Code, tc.status, rec.Body)
			}
			if ctx.Err() == nil {
				t.Fatal("precondition: request context was not cancelled")
			}
			if len(store.events) != 1 {
				t.Fatalf("recorded %d audit events after the client disconnected, want 1", len(store.events))
			}
			if e := store.events[0]; e.Action != tc.action || e.Actor != "u1" {
				t.Errorf("event = %+v, want action %s actor u1", e, tc.action)
			}
		})
	}
}

// A denial is sampled once a minute per key; the slot must be spent on a
// write that lands, even when the client has already disconnected.
func TestRecordRegistryDeniedOnCancelledContextIsStoredOnce(t *testing.T) {
	logger, store := newStrictAudit()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	newCtx := func() *gin.Context {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest(http.MethodGet, "/v2/", nil).WithContext(ctx)
		c.Set(principalContextKey, auth.Principal{TenantID: "t1", TokenID: "tok-detach-sampler"})
		WithAuditLogger(logger)(c)
		return c
	}

	recordRegistryDenied(newCtx(), "reg-detach-sampler")
	recordRegistryDenied(newCtx(), "reg-detach-sampler")

	if len(store.events) != 1 {
		t.Fatalf("recorded %d events, want exactly 1 (stored once, repeat sampled out)", len(store.events))
	}
	if got := store.events[0].Actor; got != "token:tok-detach-sampler" {
		t.Errorf("actor = %q, want token:tok-detach-sampler", got)
	}
}

func TestNewAuditEventActor(t *testing.T) {
	tests := []struct {
		name string
		p    auth.Principal
		want string
	}{
		{"user", auth.Principal{TenantID: "t1", UserID: "u1"}, "u1"},
		{"service principal", auth.Principal{TenantID: "t1", ServicePrincipalID: "sp1"}, auth.ServicePrincipalActorPrefix + "sp1"},
		{"unattributed token", auth.Principal{TenantID: "t1", TokenID: "tok1"}, "token:tok1"},
		{"bootstrap token", auth.Principal{TenantID: "t1", TokenID: "tok1", BootstrapToken: true, Role: tenancy.RoleAdmin}, "token:tok1"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequest(http.MethodPost, "/x", nil)
			c.Set(principalContextKey, tc.p)
			if got := newAuditEvent(c, audit.ActionTokenCreate).Actor; got != tc.want {
				t.Errorf("Actor = %q, want %q", got, tc.want)
			}
		})
	}
}
