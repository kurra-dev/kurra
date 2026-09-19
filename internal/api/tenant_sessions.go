package api

import (
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/pagination"
	"github.com/kurra-dev/kurra/internal/session"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

// listMyTenantsInOrgHandler returns every tenant within org_id where the
// caller has an account (matched by their own email — see
// tenancy.Store.ListSwitchableTenants) — backs the web console's tenant
// switcher.
//
// @Summary		List tenants I can switch into
// @Description	Requires RoleReadOnly on org_id. Returns every tenant of org_id where the
// @Description	caller's own email has an account — the set they can re-scope their
// @Description	session into via POST /tenants/{tenant_id}/sessions.
// @Tags			admin
// @Security		BearerAuth
// @Param			org_id	path	string	true	"Organization ID"
// @Param			cursor	query	string	false	"Opaque pagination cursor from a prior response's meta.next_cursor"
// @Param			limit	query	int		false	"Page size (default 50, max 200)"
// @Success		200	{object}	object{data=[]tenancy.Tenant,meta=paginationMeta}
// @Failure		400	{object}	APIError	"bad_request: invalid cursor"
// @Failure		500	{object}	APIError	"internal_error"
// @Router			/api/v1/organizations/{org_id}/tenants/mine [get]
func listMyTenantsInOrgHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		orgID := c.Param("org_id")
		if !sameOrg(c, deps, orgID, tenancy.OrgRoleViewer) {
			return
		}

		ctx := c.Request.Context()
		principal := PrincipalFrom(c)
		if principal.UserID == "" {
			// An unattributed bearer token has no email of its own to
			// match against — it can only ever "switch" into its own
			// tenant.
			tenant, err := deps.Tenancy.GetTenant(ctx, principal.TenantID)
			if err != nil {
				WriteInternalError(c, err, "tenant lookup")
				return
			}
			c.JSON(http.StatusOK, gin.H{"data": []tenancy.Tenant{tenant}, "meta": paginationMeta{}})
			return
		}

		me, err := deps.Tenancy.GetUser(ctx, principal.UserID)
		if err != nil {
			WriteInternalError(c, err, "current user lookup")
			return
		}
		limit, _ := strconv.Atoi(c.Query("limit"))
		filter := tenancy.TenantListFilter{Cursor: c.Query("cursor"), Limit: limit}
		page, err := deps.Tenancy.ListSwitchableTenants(ctx, orgID, me.Email, filter)
		if errors.Is(err, pagination.ErrInvalidCursor) {
			WriteError(c, http.StatusBadRequest, CodeBadRequest, "invalid cursor")
			return
		}
		if err != nil {
			WriteInternalError(c, err, "list switchable tenants")
			return
		}
		c.JSON(http.StatusOK, gin.H{
			"data": page.Records,
			"meta": paginationMeta{NextCursor: page.NextCursor, HasMore: page.HasMore},
		})
	}
}

// sessionResponse is a session's non-secret metadata — the plaintext
// never round-trips in a JSON body (only the Set-Cookie header carries
// it), same posture as credential.Resolved's "wire-safe type without
// the sensitive field" (see contributing/api.md §6).
type sessionResponse struct {
	TenantID  string    `json:"tenant_id"`
	ExpiresAt time.Time `json:"expires_at"`
}

// createTenantSessionHandler re-scopes the caller's active browser
// session to tenant_id, revoking the old one — the tenant-switch action.
// Deliberately session-only: a bearer-token caller is rejected outright,
// and the session to switch is re-verified directly from its cookie
// rather than trusted via PrincipalFrom, which (through withAdminAuth)
// could in principle reflect a bearer token presented alongside a stale
// cookie. This is the one route in this codebase where knowing exactly
// which session is being acted on matters.
//
// Security boundary: switching is only ever allowed into a tenant
// within the caller's own current organization (never cross-org, and
// unconditionally enforced server-side), where a tenancy.User sharing
// the caller's own email (read from their own account, never
// client-supplied) already exists — see tenancy.Store.GetUserByEmail's
// doc. This grants no new privilege: it only reaches an account an org
// admin already, independently, created elsewhere in the same org.
//
// @Summary		Switch my session to a tenant
// @Description	Session-authenticated only (no bearer token). Mints a new session scoped
// @Description	to tenant_id, provided it's in the caller's own organization and a
// @Description	tenancy.User with the caller's own email exists there, then revokes the
// @Description	session this request was authenticated with.
// @Tags			admin
// @Security		BearerAuth
// @Param			tenant_id	path	string	true	"Tenant ID to switch into"
// @Success		201	{object}	sessionResponse
// @Failure		400	{object}	APIError	"bad_request: bearer-token caller, switching requires a browser session"
// @Failure		401	{object}	APIError	"unauthorized: missing, invalid, or expired session cookie"
// @Failure		403	{object}	APIError	"forbidden: no account with the caller's email in tenant_id"
// @Failure		404	{object}	APIError	"not_found: tenant_id doesn't exist, or belongs to a different organization"
// @Failure		500	{object}	APIError	"internal_error"
// @Router			/api/v1/tenants/{tenant_id}/sessions [post]
func createTenantSessionHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		if deps.Sessions == nil {
			WriteError(c, http.StatusNotFound, CodeNotFound, "not found")
			return
		}
		if _, ok := bearerToken(c.Request); ok {
			WriteError(c, http.StatusBadRequest, CodeBadRequest, "switching tenants requires a browser session, not a bearer token")
			return
		}
		raw, err := c.Cookie(session.CookieName)
		if err != nil || raw == "" {
			WriteError(c, http.StatusUnauthorized, CodeUnauthorized, "missing session cookie")
			return
		}

		ctx := c.Request.Context()
		current, err := deps.Sessions.Verify(ctx, raw)
		if errors.Is(err, session.ErrInvalidSession) {
			WriteError(c, http.StatusUnauthorized, CodeUnauthorized, "invalid or expired session")
			return
		}
		if err != nil {
			WriteInternalError(c, err, "verify current session")
			return
		}

		targetTenantID := c.Param("tenant_id")
		target, err := deps.Tenancy.GetTenant(ctx, targetTenantID)
		if errors.Is(err, tenancy.ErrNotFound) {
			WriteError(c, http.StatusNotFound, CodeNotFound, "tenant not found")
			return
		}
		if err != nil {
			WriteInternalError(c, err, "tenant lookup")
			return
		}
		// Cross-org switching is out of scope — this also doubles as
		// the existing "cross-tenant existence must not leak" rule.
		if target.OrganizationID != current.OrganizationID {
			WriteError(c, http.StatusNotFound, CodeNotFound, "tenant not found")
			return
		}

		me, err := deps.Tenancy.GetUser(ctx, current.UserID)
		if err != nil {
			WriteInternalError(c, err, "current user lookup")
			return
		}
		targetUser, err := deps.Tenancy.GetUserByEmail(ctx, targetTenantID, me.Email)
		if errors.Is(err, tenancy.ErrNotFound) {
			WriteError(c, http.StatusForbidden, CodeForbidden, "you don't have an account in this tenant")
			return
		}
		if err != nil {
			WriteInternalError(c, err, "target user lookup")
			return
		}

		maxLifetime, idleTimeout := deps.SessionMaxLifetime, deps.SessionIdleTimeout
		if settings, err := tenancy.EffectiveSettings(ctx, deps.Tenancy, deps.Org, targetTenantID); err == nil {
			maxLifetime, idleTimeout = session.ResolveLifetimes(settings, deps.SessionMaxLifetime, deps.SessionIdleTimeout)
		} else {
			slog.WarnContext(ctx, "resolving effective settings for switched session lifetimes failed — using configured defaults",
				"tenant_id", targetTenantID, "error", err)
		}

		plaintext, sess, err := deps.Sessions.Create(ctx, targetUser.ID, targetTenantID,
			c.Request.UserAgent(), c.ClientIP(), maxLifetime, idleTimeout)
		if err != nil {
			WriteInternalError(c, err, "create session")
			return
		}
		// Best-effort: a switch that already minted the new session
		// shouldn't fail just because revoking the old one didn't work
		// — it'll still expire on its own.
		if err := deps.Sessions.Revoke(ctx, raw); err != nil {
			slog.WarnContext(ctx, "revoking previous session during tenant switch failed", "error", err)
		}

		c.SetSameSite(http.SameSiteLaxMode)
		c.SetCookie(session.CookieName, plaintext, int(time.Until(sess.ExpiresAt).Seconds()), "/", "", true, true)

		if deps.Audit != nil {
			deps.Audit.Record(ctx, audit.Event{
				Actor:  targetUser.ID,
				Action: "session.switch_tenant",
				Detail: fmt.Sprintf("from tenant %s to %s", current.TenantID, targetTenantID),
			})
		}
		c.JSON(http.StatusCreated, sessionResponse{TenantID: targetTenantID, ExpiresAt: sess.ExpiresAt})
	}
}
