package api

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/pagination"
	"github.com/kurra-dev/kurra/internal/session"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

// sessionRoot is the user whose sign-in p's session descends from: its own
// user unless the session was derived from another's.
func sessionRoot(p auth.Principal) string {
	if p.SessionRootUserID != "" {
		return p.SessionRootUserID
	}
	return p.UserID
}

// canMatchAcrossOrgs reports whether me's email may identify the same
// person in another organization. Rule: the email must be non-empty and
// a GitHub-verified one (me signed in through GitHub). Emails asserted
// by an SSO IdP, which its organization's owner controls, or typed in by
// an admin are free text and never match across organizations.
func canMatchAcrossOrgs(ctx context.Context, deps Deps, me tenancy.User, sessionAuthTime time.Time) (bool, error) {
	if me.Email == "" || deps.GitHubAuth == nil {
		return false, nil
	}
	if deps.SSOProfile != nil {
		// A user an IdP also signs in as can be signed in by whoever runs
		// that IdP, so its GitHub-verified email no longer proves who is
		// behind this session.
		if _, linked, err := deps.SSOProfile.ResolveProfile(ctx, me.ID); err != nil || linked {
			return false, err
		}
	}
	since, ok, err := deps.GitHubAuth.VerifiedEmailSince(ctx, me.ID)
	if err != nil || !ok {
		return false, err
	}
	// The acting session must be no older than the identity it would match
	// on: a session whose lineage predates that identity (a pivot through a
	// freshly minted one, or a bearer token with no lineage at all) cannot
	// reach the other organization's account.
	return !sessionAuthTime.Before(since), nil
}

// listMyTenantsInOrgHandler returns every tenant within org_id the
// caller can switch into. When org_id is the caller's own organization,
// their user_id is already the right identity (a User row is
// organization-scoped — see tenancy.User's doc), so this is a direct
// ListTenantsForUserInOrg call. When org_id is a *different*
// organization, the caller's own user_id means nothing there — this
// looks up whether a sibling User row with the caller's own email exists
// in org_id (see createTenantSessionHandler's doc for the same
// cross-org case) and, if so, lists that *other* identity's tenants
// instead. Backs the web console's org/tenant switcher, including its
// cross-org section: this grants no new privilege, since it only
// surfaces an account some org admin already, independently, created
// elsewhere. A nonexistent or completely unrelated org_id, or no
// sibling account there, just yields an empty list, not an error —
// that's a safer non-leak than distinguishing the two.
//
// @Summary		List tenants I can switch into
// @Description	Returns every tenant of `org_id` (any organization, not only the caller's
// @Description	current one) where the caller's own email has an account: the set they
// @Description	can switch their session into via POST /api/v1/tenants/{tenant_id}/sessions.
// @Description	For the signed-in person only: a bearer token is refused.
// @Description	Tenant `settings` are never included: read them with `settings:read`.
// @Tags			tenants
// @Produce		json
// @Security		BearerAuth
// @Param			org_id	path	string	true	"Organization ID"
// @Param			cursor	query	string	false	"Opaque pagination cursor from a prior response's meta.next_cursor"
// @Param			limit	query	int		false	"Page size (default 50, max 200)"
// @Success		200	{object}	object{data=[]tenancy.Tenant,meta=paginationMeta}
// @Failure		400	{object}	ErrorEnvelope	"bad_request: invalid cursor"
// @Failure		403	{object}	ErrorEnvelope	"forbidden: a bearer token"
// @Failure		500	{object}	ErrorEnvelope	"internal_error"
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
			c.JSON(http.StatusOK, gin.H{"data": []tenancy.Tenant{tenantWithoutSettings(tenant)}, "meta": paginationMeta{}})
			return
		}

		limit, _ := strconv.Atoi(c.Query("limit"))
		filter := tenancy.TenantListFilter{Cursor: c.Query("cursor"), Limit: limit}

		userID := principal.UserID
		if orgID != principal.OrganizationID {
			me, err := deps.Tenancy.GetUser(ctx, principal.UserID)
			if err != nil {
				WriteInternalError(c, err, "current user lookup")
				return
			}
			if ok, err := canMatchAcrossOrgs(ctx, deps, me, principal.SessionAuthTime); err != nil {
				WriteInternalError(c, err, "verified email lookup")
				return
			} else if !ok {
				c.JSON(http.StatusOK, gin.H{"data": []tenancy.Tenant{}, "meta": paginationMeta{}})
				return
			}
			sibling, err := deps.Tenancy.GetUserByEmail(ctx, orgID, me.Email)
			if errors.Is(err, tenancy.ErrNotFound) {
				c.JSON(http.StatusOK, gin.H{"data": []tenancy.Tenant{}, "meta": paginationMeta{}})
				return
			}
			if err != nil {
				WriteInternalError(c, err, "sibling user lookup")
				return
			}
			userID = sibling.ID
		}

		page, err := deps.Tenancy.ListTenantsForUserInOrg(ctx, userID, orgID, filter)
		if errors.Is(err, pagination.ErrInvalidCursor) {
			WriteError(c, http.StatusBadRequest, CodeBadRequest, "invalid cursor")
			return
		}
		if err != nil {
			WriteInternalError(c, err, "list tenants for user in org")
			return
		}
		c.JSON(http.StatusOK, gin.H{
			"data": tenantsWithoutSettings(page.Records),
			"meta": paginationMeta{NextCursor: page.NextCursor, HasMore: page.HasMore},
		})
	}
}

// sessionResponse is the result of switching tenants. The new session
// token itself is never included in the response body — only delivered
// via the Set-Cookie header.
type sessionResponse struct {
	TenantID  string    `json:"tenant_id"`
	ExpiresAt time.Time `json:"expires_at"`
} //@name SwitchTenantResponse

// createTenantSessionHandler re-scopes the caller's active browser
// session to tenant_id, revoking the old one — the tenant-switch action.
// Deliberately session-only: a bearer-token caller is rejected outright,
// and the session to switch is re-verified directly from its cookie
// rather than trusted via PrincipalFrom, which (through withAdminAuth)
// could in principle reflect a bearer token presented alongside a stale
// cookie. This is the one route in this codebase where knowing exactly
// which session is being acted on matters.
//
// Security boundary: switching within the caller's own organization just
// needs a live Membership — their user_id is already the right identity
// there (a User row is organization-scoped, see tenancy.User's doc).
// Switching into a DIFFERENT organization's tenant instead requires a
// tenancy.User sharing the caller's own email (read from their own
// account, never client-supplied) to already exist there — see
// tenancy.Store.GetUserByEmail's doc. Neither path grants a new
// privilege: cross-org switching only reaches an account some org admin
// already, independently, created elsewhere — the exact same real
// membership listMyOrganizationsHandler already surfaces cross-org for
// the web console's own org switcher.
//
// @Summary		Switch my session to a tenant
// @Description	Session-authenticated only (no bearer token). Mints a new session scoped
// @Description	to `tenant_id`, provided an account with the caller's own email already
// @Description	exists there, regardless of which organization `tenant_id` belongs to, then
// @Description	revokes the session this request was authenticated with.
// @Tags			tenants
// @Produce		json
// @Security		BearerAuth
// @Param			tenant_id	path	string	true	"Tenant ID to switch into"
// @Success		201	{object}	sessionResponse
// @Failure		400	{object}	ErrorEnvelope	"bad_request: bearer-token caller, switching requires a browser session"
// @Failure		401	{object}	ErrorEnvelope	"unauthorized: missing, invalid, or expired session cookie"
// @Failure		403	{object}	ErrorEnvelope	"forbidden: no account with the caller's email in `tenant_id`"
// @Failure		404	{object}	ErrorEnvelope	"not_found: `tenant_id` doesn't exist"
// @Failure		500	{object}	ErrorEnvelope	"internal_error"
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
		targetTenant, err := deps.Tenancy.GetTenant(ctx, targetTenantID)
		if errors.Is(err, tenancy.ErrNotFound) {
			WriteError(c, http.StatusNotFound, CodeNotFound, "tenant not found")
			return
		} else if err != nil {
			WriteInternalError(c, err, "tenant lookup")
			return
		}

		var targetUserID string
		if current.OrganizationID == targetTenant.OrganizationID {
			// Same org: the caller's user_id is already the right
			// identity there (User is organization-scoped) — just
			// confirm a live membership exists.
			if _, err := deps.Tenancy.GetMembership(ctx, current.UserID, targetTenantID); err != nil {
				if errors.Is(err, tenancy.ErrNotFound) {
					WriteError(c, http.StatusForbidden, CodeForbidden, "you don't have an account in this tenant")
					return
				}
				WriteInternalError(c, err, "target membership lookup")
				return
			}
			targetUserID = current.UserID
		} else {
			// Cross-org: a different, unrelated User row — found only by
			// the caller's own email (never client-supplied).
			me, err := deps.Tenancy.GetUser(ctx, current.UserID)
			if err != nil {
				WriteInternalError(c, err, "current user lookup")
				return
			}
			if ok, err := canMatchAcrossOrgs(ctx, deps, me, current.SessionAuthTime); err != nil {
				WriteInternalError(c, err, "verified email lookup")
				return
			} else if !ok {
				WriteError(c, http.StatusForbidden, CodeForbidden, "you don't have an account in this tenant")
				return
			}
			targetUser, err := deps.Tenancy.GetUserByEmail(ctx, targetTenant.OrganizationID, me.Email)
			if errors.Is(err, tenancy.ErrNotFound) {
				WriteError(c, http.StatusForbidden, CodeForbidden, "you don't have an account in this tenant")
				return
			}
			if err != nil {
				WriteInternalError(c, err, "target user lookup")
				return
			}
			targetUserID = targetUser.ID
		}

		maxLifetime, idleTimeout := deps.SessionMaxLifetime, deps.SessionIdleTimeout
		if settings, err := tenancy.EffectiveSettings(ctx, deps.Tenancy, deps.Org, targetTenantID); err == nil {
			maxLifetime, idleTimeout = session.ResolveLifetimes(settings, deps.SessionMaxLifetime, deps.SessionIdleTimeout)
		} else {
			slog.WarnContext(ctx, "resolving effective settings for switched session lifetimes failed — using configured defaults",
				"tenant_id", targetTenantID, "error", err)
		}
		// A switch hands over the sign-in, not a new one: the new session
		// ends when the old one would have.
		if !current.SessionExpiresAt.IsZero() {
			remaining := time.Until(current.SessionExpiresAt)
			if remaining <= 0 {
				WriteError(c, http.StatusUnauthorized, CodeUnauthorized, "invalid or expired session")
				return
			}
			maxLifetime = min(maxLifetime, remaining)
		}

		// The new session descends from the same sign-in, so a revoke of the
		// user who signed in reaches it even across organizations.
		plaintext, sess, err := session.CreateFrom(ctx, deps.Sessions, targetUserID, targetTenantID,
			c.Request.UserAgent(), c.ClientIP(), maxLifetime, idleTimeout,
			session.Origin{AuthTime: current.SessionAuthTime, RootUserID: sessionRoot(current)})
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
			event := newAuditEvent(c, audit.ActionSessionSwitchTenant)
			// targetUserID, not the principal's own — the cross-org branch
			// above resolves a different tenancy.User row entirely (same
			// person, different org's directory entry).
			event.Actor = targetUserID
			event.Metadata["from_tenant_id"] = current.TenantID
			event.Metadata["to_tenant_id"] = targetTenantID
			event.TenantID = targetTenantID
			if err := deps.Audit.Record(ctx, event); err != nil {
				slog.WarnContext(ctx, "audit record failed", "err", err)
			}
		}
		c.JSON(http.StatusCreated, sessionResponse{TenantID: targetTenantID, ExpiresAt: sess.ExpiresAt})
	}
}
