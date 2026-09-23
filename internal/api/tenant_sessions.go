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

// listMyTenantsInOrgHandler returns every tenant within org_id the
// caller can switch into — the union of ListSwitchableTenants (a
// separate tenancy.User row of their own, matched by email) and
// ListTenantsForUserInOrg (a direct Membership under their current
// user_id, no such row) — see createTenantSessionHandler's doc for why
// both are real, legitimate paths to the same tenant. Backs the web
// console's org/tenant switcher, including its cross-org section:
// org_id need not be the caller's own current organization — this
// grants no new privilege, since both underlying queries already scope
// strictly to accounts/memberships the caller already, independently,
// holds. A nonexistent or completely unrelated org_id just yields an
// empty list, not an error — that's a safer non-leak than distinguishing
// the two.
//
// @Summary		List tenants I can switch into
// @Description	Returns every tenant of org_id (any organization, not only the caller's
// @Description	current one) where the caller's own email has an account, the set they
// @Description	can re-scope their session into via POST /tenants/{tenant_id}/sessions.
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
		ctx := c.Request.Context()
		principal := PrincipalFrom(c)
		if principal.UserID == "" {
			// An unattributed bearer token has no email of its own to
			// match against — it can only ever "switch" into its own
			// tenant, and only when asking about its own organization;
			// a different org_id has nothing real to show it.
			if orgID != principal.OrganizationID {
				c.JSON(http.StatusOK, gin.H{"data": []tenancy.Tenant{}, "meta": paginationMeta{}})
				return
			}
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
		byEmail, err := deps.Tenancy.ListSwitchableTenants(ctx, orgID, me.Email, filter)
		if errors.Is(err, pagination.ErrInvalidCursor) {
			WriteError(c, http.StatusBadRequest, CodeBadRequest, "invalid cursor")
			return
		}
		if err != nil {
			WriteInternalError(c, err, "list switchable tenants")
			return
		}
		// Union with tenants reached only via a direct Membership (no
		// per-tenant tenancy.User row of its own — see
		// createTenantSessionHandler's doc for the two real, both
		// legitimate, ways an identity ends up with tenant access).
		// Cursor pagination applies only to the email-matched half above
		// — in practice this list stays small (every org/tenant a person
		// can reach), so an unpaginated second query is the honest
		// tradeoff over building real cross-source pagination for a case
		// this unlikely to matter.
		byMembership, err := deps.Tenancy.ListTenantsForUserInOrg(ctx, principal.UserID, orgID, tenancy.TenantListFilter{Limit: pagination.MaxLimit})
		if err != nil {
			WriteInternalError(c, err, "list membership tenants")
			return
		}
		merged := byEmail.Records
		seen := make(map[string]bool, len(merged))
		for _, t := range merged {
			seen[t.ID] = true
		}
		for _, t := range byMembership.Records {
			if !seen[t.ID] {
				merged = append(merged, t)
			}
		}
		c.JSON(http.StatusOK, gin.H{
			"data": merged,
			"meta": paginationMeta{NextCursor: byEmail.NextCursor, HasMore: byEmail.HasMore || byMembership.HasMore},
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
// Security boundary: switching is allowed into ANY tenant — including
// one in a different organization than the caller's current session —
// where a tenancy.User sharing the caller's own email (read from their
// own account, never client-supplied) already exists. See
// tenancy.Store.GetUserByEmail's doc. This grants no new privilege: it
// only reaches an account some org admin already, independently,
// created elsewhere — the exact same real membership
// listMyOrganizationsHandler already surfaces cross-org for the web
// console's own org switcher. Cross-org switching was withheld here
// until that was a settled product decision (see this function's git
// history); it now is.
//
// @Summary		Switch my session to a tenant
// @Description	Session-authenticated only (no bearer token). Mints a new session scoped
// @Description	to tenant_id, provided a tenancy.User with the caller's own email exists
// @Description	there, regardless of which organization tenant_id belongs to, then
// @Description	revokes the session this request was authenticated with.
// @Tags			admin
// @Security		BearerAuth
// @Param			tenant_id	path	string	true	"Tenant ID to switch into"
// @Success		201	{object}	sessionResponse
// @Failure		400	{object}	APIError	"bad_request: bearer-token caller, switching requires a browser session"
// @Failure		401	{object}	APIError	"unauthorized: missing, invalid, or expired session cookie"
// @Failure		403	{object}	APIError	"forbidden: no account with the caller's email in tenant_id"
// @Failure		404	{object}	APIError	"not_found: tenant_id doesn't exist"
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
		if _, err := deps.Tenancy.GetTenant(ctx, targetTenantID); errors.Is(err, tenancy.ErrNotFound) {
			WriteError(c, http.StatusNotFound, CodeNotFound, "tenant not found")
			return
		} else if err != nil {
			WriteInternalError(c, err, "tenant lookup")
			return
		}
		me, err := deps.Tenancy.GetUser(ctx, current.UserID)
		if err != nil {
			WriteInternalError(c, err, "current user lookup")
			return
		}
		// Two different, both real, ways this identity can legitimately
		// reach targetTenantID: a separate tenancy.User row scoped to
		// that tenant sharing the caller's email (the ordinary
		// "admin adds a user by email into their own tenant" path — see
		// tenancy.Store.GetUserByEmail's doc), or a direct Membership
		// naming the caller's own current user_id without any such row
		// (an additional organization created via
		// githubauth.Handler.CompleteOnboarding's ExistingUserID
		// branch, which reuses the identity's existing user_id rather
		// than minting a per-tenant one). Either is sufficient; neither
		// grants a new privilege beyond what already exists.
		var targetUserID string
		targetUser, err := deps.Tenancy.GetUserByEmail(ctx, targetTenantID, me.Email)
		switch {
		case errors.Is(err, tenancy.ErrNotFound):
			if _, err := deps.Tenancy.GetMembership(ctx, current.UserID, targetTenantID); err != nil {
				if errors.Is(err, tenancy.ErrNotFound) {
					WriteError(c, http.StatusForbidden, CodeForbidden, "you don't have an account in this tenant")
					return
				}
				WriteInternalError(c, err, "target membership lookup")
				return
			}
			targetUserID = current.UserID
		case err != nil:
			WriteInternalError(c, err, "target user lookup")
			return
		default:
			targetUserID = targetUser.ID
		}

		maxLifetime, idleTimeout := deps.SessionMaxLifetime, deps.SessionIdleTimeout
		if settings, err := tenancy.EffectiveSettings(ctx, deps.Tenancy, deps.Org, targetTenantID); err == nil {
			maxLifetime, idleTimeout = session.ResolveLifetimes(settings, deps.SessionMaxLifetime, deps.SessionIdleTimeout)
		} else {
			slog.WarnContext(ctx, "resolving effective settings for switched session lifetimes failed — using configured defaults",
				"tenant_id", targetTenantID, "error", err)
		}

		plaintext, sess, err := deps.Sessions.Create(ctx, targetUserID, targetTenantID,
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
			if err := deps.Audit.Record(ctx, audit.Event{
				Actor:    targetUserID,
				Action:   "session.switch_tenant",
				Detail:   fmt.Sprintf("from tenant %s to %s", current.TenantID, targetTenantID),
				TenantID: targetTenantID,
			}); err != nil {
				slog.WarnContext(ctx, "audit record failed", "err", err)
			}
		}
		c.JSON(http.StatusCreated, sessionResponse{TenantID: targetTenantID, ExpiresAt: sess.ExpiresAt})
	}
}
