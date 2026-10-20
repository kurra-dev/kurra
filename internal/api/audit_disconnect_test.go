package api

import (
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/audit"
	auditpg "github.com/kurra-dev/kurra/internal/audit/postgres"
	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/db"
	"github.com/kurra-dev/kurra/internal/rbac"
	"github.com/kurra-dev/kurra/internal/rbac/rbactest"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

// A token minted by POST /me/tokens must leave its audit event even when the
// client disconnected (request context cancelled) after the mint committed.
func TestMyTokenCreateAuditSurvivesClientDisconnect(t *testing.T) {
	dsn := os.Getenv("KURRA_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("KURRA_TEST_DATABASE_URL not set")
	}
	bg := context.Background()
	database, err := db.Connect(bg, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	if err := db.Migrate(bg, database); err != nil {
		t.Fatal(err)
	}
	tenantID := "disconnect-t-" + time.Now().Format("150405.000000")

	tokens := &fakeMyTokenStore{}
	deps := Deps{Tokens: tokens, Audit: audit.NewLogger(slog.Default(), auditpg.New(database))}

	ctx, cancel := context.WithCancel(bg)
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/api/v1/me/tokens", adminJSONBody(map[string]any{"name": "laptop", "permissions": rbactest.Keys(rbac.PermissionOCIPull)})).WithContext(ctx)
	c.Request.Header.Set("Content-Type", "application/json")
	c.Set(principalContextKey, auth.Principal{TenantID: tenantID, UserID: "u1", Role: tenancy.RolePublisher,
		Permissions: rbactest.Set(rbac.PermissionOCIPull, rbac.PermissionTokensSelf)})
	// The client goes away between the mint and the audit write; the fake
	// token store ignores ctx so the mint itself still commits.
	cancel()

	createMyTokenHandler(deps)(c)

	if rec.Code != http.StatusCreated || len(tokens.tokens) != 1 {
		t.Fatalf("precondition: status %d tokens %d (%s)", rec.Code, len(tokens.tokens), rec.Body)
	}
	var n int
	if err := database.NewSelect().Table("audit_events").
		Where("tenant_id = ?", tenantID).Where("action = ?", audit.ActionTokenCreate).
		ColumnExpr("count(*)").Scan(bg, &n); err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Errorf("token minted (201) but %d token.create audit events stored, want 1", n)
	}
}
