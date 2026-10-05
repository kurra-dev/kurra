package api

import (
	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/rbac"
)

// RefuseGrantEscalation writes the 403 permission_escalation response and
// reports true when the caller lacks any permission of roleID. A scoped
// token is judged by its own subset, never by the role it was minted under.
// For handlers outside this package that create something minting a role.
func RefuseGrantEscalation(c *gin.Context, store rbac.Store, roleID string) bool {
	return refuseEscalation(c, Deps{RBAC: store}, roleID, escalationGrantMessage)
}
