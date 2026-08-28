package api

import (
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/therealgambo/cachegate/internal/tenancy"
)

var roleRank = map[tenancy.Role]int{
	tenancy.RoleReadOnly: 0,
	tenancy.RoleMember:   1,
	tenancy.RoleAdmin:    2,
}

// requireRole returns middleware rejecting requests whose principal's role
// ranks below min. See the architecture doc for why this only gates the
// admin API.
func requireRole(min tenancy.Role) gin.HandlerFunc {
	return func(c *gin.Context) {
		if roleRank[principalFrom(c).Role] < roleRank[min] {
			c.String(http.StatusForbidden, "insufficient role")
			c.Abort()
			return
		}
		c.Next()
	}
}

// sameTenant reports whether the principal belongs to tenantID, writing a
// 403 and returning false if not.
func sameTenant(c *gin.Context, tenantID string) bool {
	if principalFrom(c).TenantID != tenantID {
		c.String(http.StatusForbidden, "tenant mismatch")
		c.Abort()
		return false
	}
	return true
}

// sameOrg reports whether the principal's tenant belongs to
// organizationID, writing a 403 and returning false if not. There's no
// separate org-level role system yet — any admin token for a tenant within
// the organization can act on it, same posture as tenant-scoped RBAC today.
func sameOrg(c *gin.Context, organizationID string) bool {
	if principalFrom(c).OrganizationID != organizationID {
		c.String(http.StatusForbidden, "organization mismatch")
		c.Abort()
		return false
	}
	return true
}
