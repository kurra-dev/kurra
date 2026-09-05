package api

import (
	"net"
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/tenancy"
)

// roleRank ranks tenancy.Role for a >= comparison. RoleAuditor is tied
// with RoleReadOnly (0), not given a tier of its own: no route was ever
// gated at RoleAuditor before this redesign (it's new, added alongside
// permissions/roles — see the RBAC model review), so
// there's no existing roleRank-based gate for it to slot into cleanly —
// it's a narrower, differently-shaped grant than RoleReadOnly (compliance
// surfaces, not upstreams/credentials), not a strictly bigger or smaller
// one. Tying it with RoleReadOnly here means an auditor token keeps
// passing every RequireRole/RequireAdminRole(RoleReadOnly) check exactly
// as a read_only token does — the real restriction (no
// upstreams:read/credentials:read) comes entirely from the
// RequireAdminPermission check chained after it on each such route, once
// a PermissionResolver is wired (see HasPermission's doc).
var roleRank = map[tenancy.Role]int{
	tenancy.RoleReadOnly:        0,
	tenancy.RoleAuditor:         0,
	tenancy.RoleMember:          1,
	tenancy.RoleSecurityManager: 2,
	tenancy.RoleAdmin:           3,
}

// RequireRole returns middleware rejecting requests whose principal's role
// ranks below min. Shared with npm publish's own RoleMember+ gate (see
// router.go) as well as every admin route — that shared use is exactly
// why this keeps c.String rather than the admin API's structured APIError
// envelope, which must never leak into an ecosystem protocol response.
// Admin routes use RequireAdminRole (below) instead.
func RequireRole(min tenancy.Role) gin.HandlerFunc {
	return func(c *gin.Context) {
		if roleRank[PrincipalFrom(c).Role] < roleRank[min] {
			c.String(http.StatusForbidden, "insufficient role")
			c.Abort()
			return
		}
		c.Next()
	}
}

// RequireAdminRole is RequireRole for the admin API only — see
// contributing/api.md §4. Never registered on an ecosystem route.
func RequireAdminRole(min tenancy.Role) gin.HandlerFunc {
	return func(c *gin.Context) {
		if roleRank[PrincipalFrom(c).Role] < roleRank[min] {
			WriteError(c, http.StatusForbidden, CodeForbidden, "insufficient role")
			return
		}
		c.Next()
	}
}

// SameTenant reports whether the principal belongs to tenantID, writing a
// 403 and returning false if not. Shared with RequireHostTenant below,
// which gates the OCI mirror's ecosystem-protocol route — that shared use
// is why this keeps c.String rather than the admin API's APIError
// envelope. Admin handlers use SameAdminTenant (below) instead.
func SameTenant(c *gin.Context, tenantID string) bool {
	if PrincipalFrom(c).TenantID != tenantID {
		c.String(http.StatusForbidden, "tenant mismatch")
		c.Abort()
		return false
	}
	return true
}

// SameAdminTenant is SameTenant for the admin API only — see
// contributing/api.md §4. Never called from an ecosystem route.
func SameAdminTenant(c *gin.Context, tenantID string) bool {
	if PrincipalFrom(c).TenantID != tenantID {
		WriteError(c, http.StatusForbidden, CodeForbidden, "tenant mismatch")
		return false
	}
	return true
}

// sameOrg reports whether the principal may act on organizationID at
// role min, writing a 403 and returning false if not. When deps.OrgAccess
// is nil (the OSS default), this is exactly today's behavior: any admin
// token for a tenant within the organization can act on it — min is
// ignored, since there's no org-level role system to check it against.
// A real OrgAccessChecker (see Deps.OrgAccess's doc) is an
// enterprise-only capability. Admin-API-only (every caller is in
// admin.go), so this uses the APIError envelope directly.
func sameOrg(c *gin.Context, deps Deps, organizationID string, min tenancy.OrgRole) bool {
	principal := PrincipalFrom(c)
	if principal.OrganizationID != organizationID {
		WriteError(c, http.StatusForbidden, CodeForbidden, "organization mismatch")
		return false
	}
	if deps.OrgAccess == nil {
		return true
	}
	ok, err := deps.OrgAccess.CanActOnOrg(c.Request.Context(), principal, organizationID, min)
	if err != nil {
		WriteInternalError(c, err, "organization access check")
		return false
	}
	if !ok {
		WriteError(c, http.StatusForbidden, CodeForbidden, "insufficient organization role")
		return false
	}
	return true
}

// RequireHostTenant is SameTenant in middleware form, for the
// hostname-routed OCI mirror and virtual Helm registry engines
// (ociEngine/helmRegistryEngine, built per-request in NewHostRouter once
// Host lookup resolves which tenant's upstream/registry a request landed
// on). Those routes have no tenantID path param the way the admin API
// does — the resolved resource's own TenantID is the only thing to check
// against — so this can't just be a SameTenant(c, ...) call inside the
// handler like every other admin route: it has to run as a middleware
// step, right after the with*Auth call that populates the principal and
// before any handler touches the resource. Without it, any valid token
// from any tenant authenticates successfully against another tenant's
// hostname-routed upstream/registry purely because Host-header routing
// resolved to it — token validity was the only check, matching
// the architecture doc's "gated purely by token validity" posture for the
// ecosystem fetch path in general, which was never meant to extend to a
// resource that itself belongs to one specific tenant.
func RequireHostTenant(resourceTenantID string) gin.HandlerFunc {
	return func(c *gin.Context) {
		if !SameTenant(c, resourceTenantID) {
			return
		}
		c.Next()
	}
}

// RequireUpstreamAccess is a nil-checked middleware wrapping
// deps.UpstreamAccess — see UpstreamAccessChecker's doc. nil (the OSS
// default) is a no-op; a real implementation is an enterprise-only
// capability. Reads the connecting client's address from
// r.RemoteAddr, not any client-supplied header (X-Forwarded-For and
// similar are trivially spoofable) — a deployment behind a reverse
// proxy that needs the real origin IP must have that proxy overwrite
// RemoteAddr itself (e.g. via PROXY protocol or an equivalent trusted
// rewrite), which is outside kurra's own concern here. Run this after
// RequireHostTenant in the chain, so a principal has already been
// confirmed to belong to the resource's own tenant before this asks
// whether they specifically may reach it.
func RequireUpstreamAccess(deps Deps, upstreamID string) gin.HandlerFunc {
	return func(c *gin.Context) {
		if deps.UpstreamAccess == nil {
			c.Next()
			return
		}
		host, _, err := net.SplitHostPort(c.Request.RemoteAddr)
		if err != nil {
			host = c.Request.RemoteAddr // no port present — use as-is
		}
		remoteIP := net.ParseIP(host)
		ok, err := deps.UpstreamAccess.Allowed(c.Request.Context(), upstreamID, PrincipalFrom(c), remoteIP)
		if err != nil {
			c.String(http.StatusInternalServerError, "upstream access check failed")
			c.Abort()
			return
		}
		if !ok {
			c.String(http.StatusForbidden, "not permitted to reach this upstream")
			c.Abort()
			return
		}
		c.Next()
	}
}
