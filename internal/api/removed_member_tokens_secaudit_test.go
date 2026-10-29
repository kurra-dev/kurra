package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/uptrace/bun"

	"github.com/kurra-dev/kurra/internal/auth"
	authpg "github.com/kurra-dev/kurra/internal/auth/postgres"
	"github.com/kurra-dev/kurra/internal/db"
	rbacpg "github.com/kurra-dev/kurra/internal/rbac/postgres"
	sessionpg "github.com/kurra-dev/kurra/internal/session/postgres"
	"github.com/kurra-dev/kurra/internal/tenancy"
	tenancypg "github.com/kurra-dev/kurra/internal/tenancy/postgres"
)

// removedMemberEnv is a Postgres-backed organization with an admin, alice,
// whose session removes members through removeTenantUserHandler.
type removedMemberEnv struct {
	ctx      context.Context
	database *bun.DB
	rbac     *rbacpg.Store
	tenancy  *tenancypg.Store
	tokens   *authpg.Store
	sessions *sessionpg.Store
	orgID    string
	tenantID string
	admin    auth.Principal
}

func newRemovedMemberEnv(t *testing.T) *removedMemberEnv {
	t.Helper()
	dsn := os.Getenv("KURRA_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("KURRA_TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	database, err := db.Connect(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { database.Close() })
	if err := db.Migrate(ctx, database); err != nil {
		t.Fatal(err)
	}
	rbacStore := rbacpg.New(database)
	e := &removedMemberEnv{
		ctx:      ctx,
		database: database,
		rbac:     rbacStore,
		tenancy:  tenancypg.New(database, rbacStore),
		tokens:   authpg.New(database, rbacStore),
		sessions: sessionpg.New(database),
	}
	suffix := fmt.Sprintf("%d-%d", os.Getpid(), time.Now().UnixNano())
	created, err := e.tenancy.ProvisionOrganization(ctx, tenancy.NewOrganization{
		Name: "Acme", TenantName: "Acme", TenantSlug: "rm-" + suffix, OwnerEmail: "alice-" + suffix + "@example.com",
	})
	if err != nil {
		t.Fatalf("ProvisionOrganization: %v", err)
	}
	e.orgID, e.tenantID = created.Organization.ID, created.Tenant.ID
	adminRole, err := rbacStore.ResolveRoleForTenant(ctx, e.tenantID, string(tenancy.RoleAdmin))
	if err != nil {
		t.Fatal(err)
	}
	perms, err := rbacStore.PermissionsForRole(ctx, adminRole.ID)
	if err != nil {
		t.Fatal(err)
	}
	e.admin = auth.Principal{
		TenantID: e.tenantID, OrganizationID: e.orgID, UserID: created.Owner.ID,
		Role: tenancy.RoleAdmin, RoleID: adminRole.ID, Permissions: perms,
	}
	return e
}

func (e *removedMemberEnv) otherTenant(t *testing.T) string {
	t.Helper()
	tn, err := e.tenancy.CreateTenant(e.ctx, e.orgID, "Other", fmt.Sprintf("rm-other-%d", time.Now().UnixNano()))
	if err != nil {
		t.Fatalf("CreateTenant: %v", err)
	}
	return tn.ID
}

func (e *removedMemberEnv) member(t *testing.T, email, tenantID string) string {
	t.Helper()
	u, err := e.tenancy.AddMember(e.ctx, tenancy.AddMemberParams{
		OrganizationID: e.orgID, TenantID: tenantID, Email: email, Role: tenancy.RolePublisher,
	})
	if err != nil {
		t.Fatalf("AddMember: %v", err)
	}
	return u.ID
}

func (e *removedMemberEnv) token(t *testing.T, tenantID, userID string) string {
	t.Helper()
	tok, err := e.tokens.CreateToken(e.ctx, tenantID, "ci", tenancy.RolePublisher, userID)
	if err != nil {
		t.Fatalf("CreateToken: %v", err)
	}
	if _, err := e.tokens.VerifyToken(e.ctx, tok.Plaintext); err != nil {
		t.Fatalf("a fresh member token must verify: %v", err)
	}
	return tok.Plaintext
}

func (e *removedMemberEnv) session(t *testing.T, tenantID, userID string) string {
	t.Helper()
	plaintext, _, err := e.sessions.Create(e.ctx, userID, tenantID, "ua", "192.0.2.1", time.Hour, time.Hour, time.Time{})
	if err != nil {
		t.Fatalf("session Create: %v", err)
	}
	if _, err := e.sessions.Verify(e.ctx, plaintext); err != nil {
		t.Fatalf("a fresh member session must verify: %v", err)
	}
	return plaintext
}

// remove calls DELETE /tenants/{tenant_id}/users/{user_id} as alice.
func (e *removedMemberEnv) remove(store tenancy.Store, userID string) int {
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodDelete, "/x", nil)
	c.Params = gin.Params{{Key: "tenant_id", Value: e.tenantID}, {Key: "user_id", Value: userID}}
	c.Set(principalContextKey, e.admin)
	removeTenantUserHandler(Deps{Tenancy: store, RBAC: e.rbac, Sessions: e.sessions})(c)
	return c.Writer.Status()
}

// tenancyWithoutMembers is the Postgres store behind a wrapper that only
// forwards tenancy.Store, as any decorator would.
type tenancyWithoutMembers struct{ tenancy.Store }

// Removing a member through the users API ends their tokens and sessions in
// the tenant. The last membership also deletes the user row, which must not
// turn a token the user created into an owner-less one that verifies again.
func TestSecaudit_RemovedMembersTokensStopWorking(t *testing.T) {
	t.Run("last membership: user row deleted", func(t *testing.T) {
		e := newRemovedMemberEnv(t)
		bob := e.member(t, fmt.Sprintf("bob-%d@example.com", time.Now().UnixNano()), e.tenantID)
		tok := e.token(t, e.tenantID, bob)
		sess := e.session(t, e.tenantID, bob)

		if code := e.remove(e.tenancy, bob); code != http.StatusNoContent {
			t.Fatalf("remove: status = %d, want 204", code)
		}
		if _, err := e.tenancy.GetUser(e.ctx, bob); !errors.Is(err, tenancy.ErrNotFound) {
			t.Fatalf("GetUser after the last removal: %v, want ErrNotFound", err)
		}
		if _, err := e.tokens.VerifyToken(e.ctx, tok); !errors.Is(err, auth.ErrInvalidToken) {
			t.Fatalf("removed member's token: err = %v, want ErrInvalidToken", err)
		}
		if _, err := e.sessions.Verify(e.ctx, sess); err == nil {
			t.Fatal("removed member's session still verifies")
		}
	})

	t.Run("last membership through a store without the member rules", func(t *testing.T) {
		e := newRemovedMemberEnv(t)
		bob := e.member(t, fmt.Sprintf("bob-%d@example.com", time.Now().UnixNano()), e.tenantID)
		tok := e.token(t, e.tenantID, bob)

		code := e.remove(tenancyWithoutMembers{e.tenancy}, bob)
		_, err := e.tokens.VerifyToken(e.ctx, tok)
		if code == http.StatusNoContent && err == nil {
			t.Fatal("the removal succeeded and the removed member's token still verifies")
		}
		if code != http.StatusNoContent {
			if _, err := e.tenancy.GetMembership(e.ctx, bob, e.tenantID); err != nil {
				t.Fatalf("a refused removal must leave the member in place: %v", err)
			}
		}
	})

	t.Run("another membership remains", func(t *testing.T) {
		e := newRemovedMemberEnv(t)
		other := e.otherTenant(t)
		email := fmt.Sprintf("bob-%d@example.com", time.Now().UnixNano())
		bob := e.member(t, email, e.tenantID)
		e.member(t, email, other)
		here := e.token(t, e.tenantID, bob)
		there := e.token(t, other, bob)
		sessHere := e.session(t, e.tenantID, bob)
		sessThere := e.session(t, other, bob)

		if code := e.remove(e.tenancy, bob); code != http.StatusNoContent {
			t.Fatalf("remove: status = %d, want 204", code)
		}
		if _, err := e.tokens.VerifyToken(e.ctx, here); !errors.Is(err, auth.ErrInvalidToken) {
			t.Fatalf("token in the tenant left: err = %v, want ErrInvalidToken", err)
		}
		if _, err := e.sessions.Verify(e.ctx, sessHere); err == nil {
			t.Fatal("session in the tenant left still verifies")
		}
		if _, err := e.tokens.VerifyToken(e.ctx, there); err != nil {
			t.Fatalf("token in the tenant kept: %v, want it to verify", err)
		}
		if _, err := e.sessions.Verify(e.ctx, sessThere); err != nil {
			t.Fatalf("session in the tenant kept: %v, want it to verify", err)
		}
	})
}
