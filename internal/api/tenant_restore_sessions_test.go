package api

import (
	"context"
	"net/http"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/rbac/rbactest"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

// outsideSessions is a session store that does not keep sessions in the
// database table, recording the per-tenant revokes it is asked for.
type outsideSessions struct {
	*fakeSwitchSessionStore
	revoked []string // userID + "|" + tenantID
}

func (s *outsideSessions) RevokeAllForUserInTenant(_ context.Context, userID, tenantID string) error {
	s.revoked = append(s.revoked, userID+"|"+tenantID)
	return nil
}

// Restoring a tenant revives no credential: sessions held outside the
// database are ended for every former member too, so one re-granted access
// later does not get an old session back.
func TestRestoreOrgTenant_EndsSessionsHeldOutsideTheDatabase(t *testing.T) {
	store := rbactest.NewStore()
	owner := orgOwner(t, store, "t1")
	ft := newFakeOrgTenantTenancy(alice)
	ft.removed["gone"] = tenancy.Tenant{ID: "gone", OrganizationID: "org1", Name: "Gone", Slug: "gone"}
	ft.removedMembers = map[string][]string{"gone": {"u-a", "u-b"}}
	deps := orgDeps(ft, store)
	sessions := &outsideSessions{fakeSwitchSessionStore: newFakeSwitchSessionStore()}
	deps.Sessions = sessions
	c, w := orgTenantRequest(t, http.MethodPost, "/x", nil, owner, gin.Params{{Key: "org_id", Value: "org1"}, {Key: "tenant_id", Value: "gone"}})

	restoreOrgTenantHandler(deps)(c)

	if w.Code != http.StatusOK {
		t.Fatalf("status = %d (%s)", w.Code, w.Body)
	}
	if len(sessions.revoked) != 2 || sessions.revoked[0] != "u-a|gone" || sessions.revoked[1] != "u-b|gone" {
		t.Fatalf("revoked = %v, want both former members' sessions in gone", sessions.revoked)
	}
}
