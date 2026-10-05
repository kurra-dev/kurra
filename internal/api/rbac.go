package api

import (
	"errors"
	"log/slog"
	"net"
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/tenancy"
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

var errNoOrgAccessChecker = errors.New("api: no organization access checker configured")

// sameOrg is RequireOrgRole with deps.OrgAccess.
func sameOrg(c *gin.Context, deps Deps, organizationID string, min tenancy.OrgRole) bool {
	return RequireOrgRole(c, deps.OrgAccess, organizationID, min)
}

// RequireOrgRole reports whether the principal holds an organization
// membership in organizationID of at least min, writing an error and
// returning false if not. A tenant role never suffices, and a nil checker
// refuses everything. Every org-scoped admin route goes through this,
// including the enterprise ones outside this package.
func RequireOrgRole(c *gin.Context, checker OrgAccessChecker, organizationID string, min tenancy.OrgRole) bool {
	principal := PrincipalFrom(c)
	if principal.OrganizationID != organizationID {
		WriteError(c, http.StatusForbidden, CodeForbidden, "organization mismatch")
		return false
	}
	if checker == nil {
		WriteInternalError(c, errNoOrgAccessChecker, "organization access check")
		return false
	}
	ok, err := checker.CanActOnOrg(c.Request.Context(), principal, organizationID, min)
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

// RequireUpstreamAccess is a nil-checked middleware wrapping
// deps.UpstreamAccess — see UpstreamAccessChecker's doc. nil (the OSS
// default) is a no-op; a real implementation is an enterprise-only
// capability. Reads the connecting client's address from
// r.RemoteAddr, not any client-supplied header (X-Forwarded-For and
// similar are trivially spoofable) — a deployment behind a reverse
// proxy that needs the real origin IP must have that proxy overwrite
// RemoteAddr itself (e.g. via PROXY protocol or an equivalent trusted
// rewrite), which is outside kurra's own concern here. Run this after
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
	host, _, err := net.SplitHostPort(c.Request.RemoteAddr)
	if err != nil {
		host = c.Request.RemoteAddr // no port present — use as-is
	}
	ok, err := access.Allowed(c.Request.Context(), upstreamID, PrincipalFrom(c), net.ParseIP(host))
	if err != nil {
		slog.ErrorContext(c.Request.Context(), "upstream access check", "error", err)
		return http.StatusInternalServerError, "upstream access check failed"
	}
	if !ok {
		return http.StatusForbidden, "not permitted to reach this upstream"
	}
	return 0, ""
}
