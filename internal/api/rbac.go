package api

import (
	"log/slog"
	"net"
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/rbac"
)

// SameAdminTenant reports whether the principal belongs to tenantID, writing a
// 403 and returning false if not. For the admin API only — see
// contributing/api.md §4. Never called from an ecosystem route.
func SameAdminTenant(c *gin.Context, tenantID string) bool {
	if PrincipalFrom(c).TenantID != tenantID {
		WriteError(c, http.StatusForbidden, CodeForbidden, "tenant mismatch")
		return false
	}
	return true
}

// RequireOrgPermission reports whether the principal belongs to
// organizationID and holds perm, writing a 403 and returning false if not.
// Org-scoped permissions come only from the principal's role in its own
// organization, so a tenant role never suffices. Every org-scoped admin
// handler calls this, including the enterprise ones outside this package,
// on top of its route's RequireAdminPermission.
func RequireOrgPermission(c *gin.Context, organizationID string, perm rbac.Permission) bool {
	principal := PrincipalFrom(c)
	if organizationID == "" || principal.OrganizationID != organizationID {
		WriteError(c, http.StatusForbidden, CodeForbidden, "organization mismatch")
		return false
	}
	if !HasPermission(principal, perm) {
		WriteError(c, http.StatusForbidden, CodeForbidden, "insufficient permission")
		return false
	}
	return true
}

// RequireUpstreamAccess is a nil-checked middleware wrapping
// deps.UpstreamAccess — see UpstreamAccessChecker's doc. nil (the OSS
// default) is a no-op; a real implementation is an enterprise-only
// capability. The client address is c.ClientIP(): the connection's own
// address, unless it belongs to one of the proxies in KURRA_TRUSTED_PROXIES,
// in which case the forwarded header is believed for that hop only. A
// header from any other peer is ignored. Run this after
// the tenant check (ociSameTenant), so a principal has already been
// confirmed to belong to the resource's own tenant before this asks
// whether they specifically may reach it.
//
// This gates the OCI mirror's ecosystem-protocol route, never an admin
// route — that's why it keeps c.String rather than the admin API's
// APIError envelope.
func RequireUpstreamAccess(deps Deps, upstreamID string) gin.HandlerFunc {
	return func(c *gin.Context) {
		if status, msg := checkUpstreamAccess(c, deps.UpstreamAccess, upstreamID); status != 0 {
			c.String(status, msg)
			c.Abort()
			return
		}
		c.Next()
	}
}

// checkUpstreamAccess asks access whether the request may reach upstreamID.
// It returns a zero status to allow, else the status and message to refuse
// with; a checker error refuses (fails closed). A nil access allows.
func checkUpstreamAccess(c *gin.Context, access UpstreamAccessChecker, upstreamID string) (int, string) {
	if access == nil {
		return 0, ""
	}
	// The trusted-proxy-aware client address (see newEngine). An empty one
	// parses to nil, which a checker that has entries refuses.
	ok, err := access.Allowed(c.Request.Context(), upstreamID, PrincipalFrom(c), net.ParseIP(c.ClientIP()))
	if err != nil {
		slog.ErrorContext(c.Request.Context(), "upstream access check", "error", err)
		return http.StatusInternalServerError, "upstream access check failed"
	}
	if !ok {
		return http.StatusForbidden, "not permitted to reach this upstream"
	}
	return 0, ""
}
