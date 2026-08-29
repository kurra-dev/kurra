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

// requireHostTenant is sameTenant in middleware form, for the
// hostname-routed OCI mirror and virtual Helm registry engines
// (ociEngine/helmRegistryEngine, built per-request in NewHostRouter once
// Host lookup resolves which tenant's upstream/registry a request landed
// on). Those routes have no tenantID path param the way the admin API
// does — the resolved resource's own TenantID is the only thing to check
// against — so this can't just be a sameTenant(c, ...) call inside the
// handler like every other admin route: it has to run as a middleware
// step, right after the with*Auth call that populates the principal and
// before any handler touches the resource. Without it, any valid token
// from any tenant authenticates successfully against another tenant's
// hostname-routed upstream/registry purely because Host-header routing
// resolved to it — token validity was the only check, matching
// the architecture doc's "gated purely by token validity" posture for the
// ecosystem fetch path in general, which was never meant to extend to a
// resource that itself belongs to one specific tenant.
func requireHostTenant(resourceTenantID string) gin.HandlerFunc {
	return func(c *gin.Context) {
		if !sameTenant(c, resourceTenantID) {
			return
		}
		c.Next()
	}
}
