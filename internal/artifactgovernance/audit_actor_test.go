package artifactgovernance

import (
	"net/http"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/ratelimit"
	"github.com/kurra-dev/kurra/internal/rbac/rbactest"
	"github.com/kurra-dev/kurra/internal/storage/memstore"
	"github.com/kurra-dev/kurra/internal/storage/storagetest"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

func newTestServerAs(store Store, logger *audit.Logger, principal auth.Principal) http.Handler {
	deps := api.Deps{
		Gateway:              cache.New(storagetest.Shared{Store: memstore.New()}),
		Tokens:               &fakeTokenStore{validToken: "kurra_test", principal: principal},
		PermissionResolver:   api.NewPermissionResolver(rbactest.NewStore(), nil),
		RateLimitTokens:      ratelimit.NewTokenBucket(),
		RateLimitConcurrency: ratelimit.NewConcurrencyLimiter(),
		PresignTTL:           time.Minute,
		ExtendRoutes: func(engine *gin.Engine, admin *gin.RouterGroup, d api.Deps) {
			RegisterAdminRoutes(admin, store, logger, nil, nil)
		},
	}
	return api.NewRouter(deps)
}

// The unattributed bootstrap token has no user id; override events still name
// the token that made the change.
func TestAudit_BootstrapTokenActor(t *testing.T) {
	st := &recordingAuditStore{}
	p := auth.Principal{TenantID: "t1", OrganizationID: "org1", Role: tenancy.RoleAdmin, RoleID: string(tenancy.RoleAdmin), TokenID: "tok1", BootstrapToken: true}
	router := newTestServerAs(newFakeStore(), auditLogger(st), p)

	rec := doRequest(t, router, http.MethodDelete, govPath+"?ecosystem=npm&name=a", nil)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("status %d: %s", rec.Code, rec.Body)
	}
	if len(st.events) != 1 || st.events[0].Actor != "token:tok1" {
		t.Fatalf("events = %+v, want one with actor token:tok1", st.events)
	}
}
