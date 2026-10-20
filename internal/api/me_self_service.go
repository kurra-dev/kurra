package api

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/pagination"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

// This file is the self-service counterpart to admin.go's tenant-wide
// token/session admin routes: a principal manages their OWN personal
// tokens and OWN sessions without tokens:write/sessions:revoke, which only
// admin holds. Minting a personal token needs tokens:self. Listing and
// revoking one's own tokens is open to a browser session of any role and to
// a bearer token holding tokens:self; sessions are browser-session only.

// createMyTokenRequest has no role field: a personal token always
// inherits the caller's own current role, so there's no picker here.
type createMyTokenRequest struct {
	Name string `json:"name"`
	// ExpiresInDays is optional: a whole number of days, at least 1 and at
	// most the effective token_max_lifetime_days when one is set (see GET
	// /me's token_lifetime). Omitted means the default: 90 days, or the
	// maximum when that is lower. A float64 so a fractional value is a 422,
	// not a 400 decode error.
	ExpiresInDays *float64 `json:"expires_in_days,omitempty"`
	// NeverExpires asks for a token that does not expire. Refused (422)
	// while a maximum lifetime is set, and not combinable with
	// expires_in_days.
	NeverExpires bool `json:"never_expires,omitempty"`
	// Permissions are the permission keys the token holds: at least one,
	// and none the caller does not hold itself.
	Permissions []string `json:"permissions"`
	// RegistryIDs limits the token to these registries, which then may only
	// be given registry permissions. Empty means every registry of the
	// tenant, including ones created later.
	RegistryIDs []string `json:"registry_ids,omitempty"`
} //@name CreateMyTokenRequest

// createMyTokenHandler mints a personal API token for the calling
// principal — always attributed to them (never req.UserID, which
// doesn't exist on this request type at all) and always at their own
// current role, never an admin-chosen one. A self-service route must
// never let the caller mint themselves a MORE privileged token than they
// already hold.
//
// @Summary		Create a personal API token
// @Description	Requires the `tokens:self` permission. Always attributed
// @Description	to the caller. The token holds only the `permissions` requested, each of
// @Description	which the caller must hold itself (403 permission_escalation otherwise),
// @Description	and its owner's own permissions still bound it at every request. An org-scoped
// @Description	permission is held only through the caller's organization role, and the token
// @Description	keeps it only while its owner's organization role grants it. With
// @Description	`registry_ids` it reaches only those registries and may hold only
// @Description	registry permissions; without, every registry of the tenant. A token
// @Description	authenticated by a bearer token (not a session) needs tokens:write to
// @Description	create another. For a machine token see POST
// @Description	/api/v1/tenants/{tenant_id}/service-principals/{service_principal_id}/tokens.
// @Description	Lifetime: omitted, the token lives
// @Description	90 days, or the effective token_max_lifetime_days when that is shorter;
// @Description	expires_in_days sets it, up to that maximum when one is set (422 above it);
// @Description	never_expires gives a token that does not expire, only while no maximum is set.
// @Description	`name` is required and may not be `bootstrap-admin`, which is reserved (any case).
// @Tags			me
// @Accept			json
// @Produce		json
// @Security		BearerAuth
// @Param			body	body	createMyTokenRequest	true	"Token name, permissions, optional registries and lifetime"
// @Success		201	{object}	auth.Token
// @Failure		400	{object}	ErrorEnvelope	"bad_request: malformed body"
// @Failure		403	{object}	ErrorEnvelope	"permission_escalation: a permission or registry the caller does not hold; forbidden: no tokens:self, or a bearer token without tokens:write"
// @Failure		422	{object}	ErrorEnvelope	"validation_error: missing or reserved name, missing permissions, unknown registry, tenant-wide permission with registry_ids, or an invalid lifetime"
// @Failure		500	{object}	ErrorEnvelope	"internal_error"
// @Router			/api/v1/me/tokens [post]
func createMyTokenHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		var req createMyTokenRequest
		if err := c.ShouldBindJSON(&req); err != nil {
			WriteError(c, http.StatusBadRequest, CodeBadRequest, "invalid request body")
			return
		}
		if fe := tokenNameProblem(req.Name); fe != nil {
			if fe.Message == "is reserved" {
				recordTokenCreateRefused(c, "reserved_name", "")
			}
			WriteError(c, http.StatusUnprocessableEntity, CodeValidationError, fe.Field+" "+fe.Message, *fe)
			return
		}
		name := strings.TrimSpace(req.Name)

		life, ok := lifetimeFromRequest(c, req.ExpiresInDays, req.NeverExpires)
		if !ok {
			return
		}

		principal := PrincipalFrom(c)
		if refuseUnattributedTokens(c, principal) || refuseTokenMinting(c) {
			return
		}
		scope, ok := tokenScopeFromRequest(c, deps, principal.TenantID, req.Permissions, req.RegistryIDs)
		if !ok {
			return
		}
		ctx := c.Request.Context()
		token, err := issueUserTokenWithLifetime(ctx, deps, principal.TenantID, name, principal.Role, principal.UserID, life, &scope)
		if writeLifetimeError(c, err) {
			return
		}
		if err != nil {
			WriteInternalError(c, err, "create my token")
			return
		}

		if deps.Audit != nil {
			event := newAuditEvent(c, audit.ActionTokenCreate)
			event.Detail = fmt.Sprintf("name=%q role=%s permissions=%s registries=%s", name, principal.Role, strings.Join(scope.Permissions, ","), registriesForAudit(scope))
			if token.ExpiresAt != nil {
				event.Detail += " expires_at=" + token.ExpiresAt.UTC().Format(time.RFC3339)
			}
			if err := deps.Audit.Record(ctx, event); err != nil {
				slog.WarnContext(ctx, "audit record failed", "err", err)
			}
		}
		c.JSON(http.StatusCreated, token)
	}
}

// reachableTenantsForIdentity resolves every tenant, within principal's
// own organization, where their identity holds a membership — the same
// set createTenantSessionHandler lets a browser session switch into,
// computed here instead so "my tokens" can aggregate across all of them
// without making the caller switch tenants first. A User row is
// organization-scoped (see tenancy.User's doc): principal.UserID is the
// same id in every one of these tenants, so there's a single source of
// truth here, not the per-tenant resolution this used to need. The
// organization is the hard boundary: nothing outside
// principal.OrganizationID is ever consulted. An unattributed bearer
// token (no UserID, e.g. the bootstrap admin token) has no broader
// identity to resolve, so it maps only its own current tenant, same as
// before this aggregation existed.
func reachableTenantsForIdentity(ctx context.Context, deps Deps, principal auth.Principal) ([]tenancy.Tenant, error) {
	if principal.UserID == "" {
		t, err := deps.Tenancy.GetTenant(ctx, principal.TenantID)
		if err != nil {
			return nil, err
		}
		return []tenancy.Tenant{t}, nil
	}

	page, err := deps.Tenancy.ListTenantsForUserInOrg(ctx, principal.UserID, principal.OrganizationID, tenancy.TenantListFilter{Limit: pagination.MaxLimit})
	if err != nil {
		return nil, err
	}
	return page.Records, nil
}

// refuseUnattributedTokens writes a 403 and reports true for a principal
// with no user (workload identity, bootstrap or unattributed tokens): an
// empty owner would match every token in the tenant.
func refuseUnattributedTokens(c *gin.Context, principal auth.Principal) bool {
	if principal.UserID != "" {
		return false
	}
	WriteError(c, http.StatusForbidden, CodeForbidden, "personal tokens are only available to signed-in users")
	return true
}

// refuseSessionlessPrincipal writes a 403 and reports true for a principal
// with no user, such as a service principal's token: it has no sessions.
func refuseSessionlessPrincipal(c *gin.Context, principal auth.Principal) bool {
	if principal.UserID != "" {
		return false
	}
	WriteError(c, http.StatusForbidden, CodeForbidden, "sessions are only available to signed-in users")
	return true
}

// myTokenResponse is a token's details plus the display name of the
// tenant it belongs to (including a sibling tenant in the caller's own
// organization), so callers never need to resolve a tenant ID to a name
// themselves.
type myTokenResponse struct {
	auth.Token
	TenantName string `json:"tenant_name"`
} //@name MyToken

// listMyTokensHandler lists the caller's own personal tokens across
// every tenant of their organization where their identity has an
// account — not just whichever tenant their current session/token
// happens to be scoped to. No route lists another member's tokens, so
// this never returns anyone else's. See reachableTenantsForIdentity's
// doc for the cross-tenant aggregation and why the organization is
// still a hard boundary.
//
// @Summary		List my personal API tokens
// @Description	A browser session of any role, or a bearer token holding
// @Description	`tokens:self` (403 otherwise): never any other
// @Description	user's tokens, whatever the caller's role. Aggregates across
// @Description	every tenant of the caller's own organization where they have an
// @Description	account, not just their current tenant.
// @Tags			me
// @Produce		json
// @Security		BearerAuth
// @Success		200	{object}	object{data=[]myTokenResponse}
// @Failure		403	{object}	ErrorEnvelope	"forbidden: a bearer token without tokens:self"
// @Failure		500	{object}	ErrorEnvelope	"internal_error"
// @Router			/api/v1/me/tokens [get]
func listMyTokensHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		ctx := c.Request.Context()
		principal := PrincipalFrom(c)
		if refuseUnattributedTokens(c, principal) {
			return
		}

		reachable, err := reachableTenantsForIdentity(ctx, deps, principal)
		if err != nil {
			WriteInternalError(c, err, "resolve reachable tenants")
			return
		}

		var all []myTokenResponse
		for _, t := range reachable {
			page, err := deps.Tokens.ListTokens(ctx, t.ID, auth.TokenListFilter{
				CreatedBy: principal.UserID,
				Limit:     pagination.MaxLimit,
			})
			if err != nil {
				WriteInternalError(c, err, "list my tokens")
				return
			}
			for _, tok := range page.Records {
				all = append(all, myTokenResponse{Token: tok, TenantName: t.Name})
			}
		}
		sort.Slice(all, func(i, j int) bool { return all[i].CreatedAt.After(all[j].CreatedAt) })

		c.JSON(http.StatusOK, gin.H{"data": all})
	}
}

// revokeMyTokenHandler revokes one of the caller's own personal
// tokens, wherever in their organization it lives — 404s (not 403) for
// a token_id that exists but belongs to someone else or a different
// organization entirely, same "don't confirm existence" posture as
// every other tenant-scoped lookup in this file. Ownership is checked
// by listing the caller's own tokens in each reachable tenant (see
// reachableTenantsForIdentity's doc) rather than adding a GetToken(id)
// method just for this one call site — RevokeToken itself still takes
// the matched tenant_id, so the SQL layer's own tenant filter is the
// actual boundary, this loop just finds which tenant to pass it.
//
// @Summary		Revoke one of my personal API tokens
// @Description	A browser session of any role, or a bearer token holding
// @Description	`tokens:self`; any bearer token may revoke the token it is
// @Description	using (403 otherwise). 404s for a
// @Description	`token_id` that isn't one of the caller's own, in any tenant of their
// @Description	own organization.
// @Tags			me
// @Produce		json
// @Security		BearerAuth
// @Param			token_id	path	string	true	"Token ID"
// @Success		204	"no body"
// @Failure		403	{object}	ErrorEnvelope	"forbidden: a bearer token without tokens:self revoking another token"
// @Failure		404	{object}	ErrorEnvelope	"not_found"
// @Failure		500	{object}	ErrorEnvelope	"internal_error"
// @Router			/api/v1/me/tokens/{token_id} [delete]
func revokeMyTokenHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		ctx := c.Request.Context()
		principal := PrincipalFrom(c)
		tokenID := c.Param("token_id")
		if refuseUnattributedTokens(c, principal) {
			return
		}

		reachable, err := reachableTenantsForIdentity(ctx, deps, principal)
		if err != nil {
			WriteInternalError(c, err, "resolve reachable tenants")
			return
		}

		for _, tenant := range reachable {
			page, err := deps.Tokens.ListTokens(ctx, tenant.ID, auth.TokenListFilter{
				CreatedBy: principal.UserID,
				Limit:     pagination.MaxLimit,
			})
			if err != nil {
				WriteInternalError(c, err, "list my tokens")
				return
			}
			for _, t := range page.Records {
				if t.ID == tokenID && t.CreatedBy == principal.UserID {
					if err := deps.Tokens.RevokeToken(ctx, tenant.ID, tokenID); err != nil {
						WriteInternalError(c, err, "revoke my token")
						return
					}
					if deps.Audit != nil {
						event := newAuditEvent(c, audit.ActionTokenRevoke)
						event.Detail = "token_id=" + tokenID
						// The tenant that actually holds the token, which
						// can be a sibling tenant of the caller's own
						// organization — see reachableTenantsForIdentity's
						// doc — not necessarily principal.TenantID.
						event.TenantID = tenant.ID
						if err := deps.Audit.Record(ctx, event); err != nil {
							slog.WarnContext(ctx, "audit record failed", "err", err)
						}
					}
					c.AbortWithStatus(http.StatusNoContent)
					return
				}
			}
		}
		WriteError(c, http.StatusNotFound, CodeNotFound, "token not found")
	}
}

// meSessionResponse is a session's metadata — enough to tell sessions
// apart and identify the caller's own, but never in a form that could
// be replayed to authenticate as that session.
type meSessionResponse struct {
	ID         string    `json:"id"`
	UserAgent  string    `json:"user_agent"`
	IP         string    `json:"ip"`
	CreatedAt  time.Time `json:"created_at"`
	LastSeenAt time.Time `json:"last_seen_at"`
	IsCurrent  bool      `json:"is_current"`
} //@name MySession

// listMySessionsHandler lists every live session belonging to the
// calling principal — the web console's "Active sessions" card.
// IsCurrent compares against auth.Principal.SessionID. A browser session
// is required: a bearer token is refused before this handler runs.
//
// @Summary		List my active sessions
// @Description	Browser session only, any role (403 for a bearer token).
// @Tags			me
// @Produce		json
// @Security		BearerAuth
// @Success		200	{object}	object{data=[]meSessionResponse}
// @Failure		403	{object}	ErrorEnvelope	"forbidden: a bearer token"
// @Failure		500	{object}	ErrorEnvelope	"internal_error"
// @Router			/api/v1/me/sessions [get]
func listMySessionsHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		principal := PrincipalFrom(c)
		if refuseSessionlessPrincipal(c, principal) {
			return
		}
		sessions, err := deps.Sessions.ListSessionsForUser(c.Request.Context(), principal.UserID)
		if err != nil {
			WriteInternalError(c, err, "list my sessions")
			return
		}
		out := make([]meSessionResponse, len(sessions))
		for i, s := range sessions {
			out[i] = meSessionResponse{
				ID:         s.ID,
				UserAgent:  s.UserAgent,
				IP:         s.IP,
				CreatedAt:  s.CreatedAt,
				LastSeenAt: s.LastSeenAt,
				IsCurrent:  s.ID == principal.SessionID,
			}
		}
		c.JSON(http.StatusOK, gin.H{"data": out})
	}
}

// revokeMySessionHandler ends one specific OTHER session of the
// caller's — rejects a session_id matching the caller's own current
// session (auth.Principal.SessionID) outright, since ending the
// session making this very request needs the ordinary sign-out flow
// (which the browser can act on immediately), not a background API
// call whose success the current page can't act on the same way.
//
// @Summary		Log out one of my other sessions
// @Description	Browser session only, any role (403 for a bearer token). 403s for the
// @Description	caller's own current session. Use the ordinary sign-out flow for that.
// @Tags			me
// @Produce		json
// @Security		BearerAuth
// @Param			session_id	path	string	true	"Session ID"
// @Success		204	"no body"
// @Failure		403	{object}	ErrorEnvelope	"forbidden: a bearer token, or can't log out your own current session here"
// @Failure		404	{object}	ErrorEnvelope	"not_found"
// @Failure		500	{object}	ErrorEnvelope	"internal_error"
// @Router			/api/v1/me/sessions/{session_id} [delete]
func revokeMySessionHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		principal := PrincipalFrom(c)
		if refuseSessionlessPrincipal(c, principal) {
			return
		}
		sessionID := c.Param("session_id")
		if sessionID != "" && sessionID == principal.SessionID {
			WriteError(c, http.StatusForbidden, CodeForbidden, "can't log out your own current session here")
			return
		}

		ctx := c.Request.Context()
		sessions, err := deps.Sessions.ListSessionsForUser(ctx, principal.UserID)
		if err != nil {
			WriteInternalError(c, err, "list my sessions")
			return
		}
		found := false
		for _, s := range sessions {
			if s.ID == sessionID {
				found = true
				break
			}
		}
		if !found {
			WriteError(c, http.StatusNotFound, CodeNotFound, "session not found")
			return
		}

		if err := deps.Sessions.RevokeByID(ctx, sessionID); err != nil {
			WriteInternalError(c, err, "revoke session")
			return
		}

		if deps.Audit != nil {
			event := newAuditEvent(c, audit.ActionSessionRevoke)
			event.Detail = "session_id=" + sessionID
			if err := deps.Audit.Record(ctx, event); err != nil {
				slog.WarnContext(ctx, "audit record failed", "err", err)
			}
		}
		c.AbortWithStatus(http.StatusNoContent)
	}
}

// revokeMyOtherSessionsHandler is the bulk "log out of my other
// sessions" action — RevokeAllForUserExcept leaves the caller's own
// current session live, so this never signs the calling browser tab
// out of itself. A bearer token is refused before this handler runs, so
// the caller always has a current session to preserve.
//
// @Summary		Log out my other sessions
// @Description	Browser session only, any role (403 for a bearer token). Never ends the
// @Description	session making this very request.
// @Tags			me
// @Produce		json
// @Security		BearerAuth
// @Success		204	"no body"
// @Failure		403	{object}	ErrorEnvelope	"forbidden: a bearer token"
// @Failure		500	{object}	ErrorEnvelope	"internal_error"
// @Router			/api/v1/me/sessions [delete]
func revokeMyOtherSessionsHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		principal := PrincipalFrom(c)
		if refuseSessionlessPrincipal(c, principal) {
			return
		}
		ctx := c.Request.Context()
		if err := deps.Sessions.RevokeAllForUserExcept(ctx, principal.UserID, principal.SessionID); err != nil {
			WriteInternalError(c, err, "revoke other sessions")
			return
		}
		// From a session derived in another organization, the sign-in it
		// descends from and that user's other sessions are the same person's.
		if root := principal.SessionRootUserID; root != "" && root != principal.UserID {
			if err := deps.Sessions.RevokeAllForUserExcept(ctx, root, principal.SessionID); err != nil {
				WriteInternalError(c, err, "revoke other sessions")
				return
			}
		}

		if deps.Audit != nil {
			event := newAuditEvent(c, audit.ActionSessionRevokeAll)
			event.Detail = "self, excludes current session"
			if err := deps.Audit.Record(ctx, event); err != nil {
				slog.WarnContext(ctx, "audit record failed", "err", err)
			}
		}
		c.AbortWithStatus(http.StatusNoContent)
	}
}

// myActivityRow is one entry in the caller's own recent activity, not
// gated by a permission key — the actor is omitted, since every row is
// already known to be the caller's own, and the tenant name is included
// directly so callers never need to resolve a tenant ID to a name
// themselves.
type myActivityRow struct {
	Action     string    `json:"action"`
	Artifact   string    `json:"artifact,omitempty"`
	Detail     string    `json:"detail,omitempty"`
	TenantName string    `json:"tenant_name,omitempty"`
	CreatedAt  time.Time `json:"created_at"`
} //@name MyActivityEvent

// myActivityMeta carries this endpoint's pagination and filtering
// metadata. The cursor is opaque — treat it as a token to pass back
// as-is, not a value to parse. available_actions lists every action
// value currently usable with the action filter.
type myActivityMeta struct {
	NextCursor       string   `json:"next_cursor,omitempty"`
	HasMore          bool     `json:"has_more"`
	AvailableActions []string `json:"available_actions"`
} //@name MyActivityMeta

// listMyActivityHandler lists the caller's own recent audit-trail
// activity — the Account screen's Activity tab, open to every role's
// browser session (never a bearer token) unlike GET /tenants/{tenant_id}/audit-events (audit_events.go),
// which is gated by audit:read and held only by
// admin/security_manager/auditor. Filters audit.Store.ListForTenant by
// the caller's own actor identity instead of checking that permission,
// same "any role, own data only" posture as listMyTokensHandler.
//
// Aggregates across every tenant of the caller's organization where
// their identity has an account (see reachableTenantsForIdentity's
// doc), same as listMyTokensHandler — but genuinely cursor-paginated
// across that aggregate via a k-way merge (see activity_cursor.go's
// mergeActivityPage), so a caller with thousands of events can walk
// arbitrarily deep, not just the most recent couple hundred rows.
//
// An unattributed bearer token (no UserID, e.g. the bootstrap admin
// token) has no personal identity to filter by — rather than pass an
// empty Actor through to ListForTenant, which would disable the
// filter entirely and leak every actor's events in every reachable
// tenant, this returns an empty feed. There's nothing "mine" to show
// for an identity that isn't one.
//
// @Summary		List my own recent activity
// @Description	Browser session only, any role (403 for a bearer token): never anyone
// @Description	else's activity, regardless of whether the caller separately holds the
// @Description	`audit:read` permission. Aggregates across every tenant of the caller's
// @Description	own organization where they have an account. Newest first. Events carry no
// @Description	`metadata`: it can name other members (a role change's target, for example).
// @Tags			me
// @Produce		json
// @Security		BearerAuth
// @Param			limit	query	int		false	"Page size (default 50, max 200)"
// @Param			cursor	query	string	false	"Opaque pagination cursor from a previous page's meta.next_cursor"
// @Param			action	query	string	false	"Exact action value to filter to, see meta.available_actions for the known set"
// @Param			from	query	string	false	"RFC3339 lower bound (inclusive) on created_at"
// @Param			to		query	string	false	"RFC3339 upper bound (inclusive) on created_at"
// @Success		200	{object}	object{data=[]myActivityRow,meta=myActivityMeta}
// @Failure		400	{object}	ErrorEnvelope	"bad_request: invalid cursor, or a malformed from/to"
// @Failure		403	{object}	ErrorEnvelope	"forbidden: a bearer token"
// @Failure		500	{object}	ErrorEnvelope	"internal_error"
// @Router			/api/v1/me/activity [get]
func listMyActivityHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		ctx := c.Request.Context()
		principal := PrincipalFrom(c)

		if deps.AuditStore == nil || principal.UserID == "" {
			c.JSON(http.StatusOK, gin.H{"data": []myActivityRow{}, "meta": myActivityMeta{AvailableActions: []string{}}})
			return
		}

		limit, _ := strconv.Atoi(c.Query("limit"))
		limit = pagination.BoundLimit(limit, pagination.DefaultLimit, pagination.MaxLimit)

		prevCursor, err := decodeActivityCursor(c.Query("cursor"))
		if errors.Is(err, pagination.ErrInvalidCursor) {
			WriteError(c, http.StatusBadRequest, CodeBadRequest, "invalid cursor")
			return
		}

		filter := audit.Filter{Actor: principal.UserID, Action: c.Query("action"), Limit: limit}
		if raw := c.Query("from"); raw != "" {
			if filter.From, err = time.Parse(time.RFC3339, raw); err != nil {
				WriteError(c, http.StatusBadRequest, CodeBadRequest, "invalid from")
				return
			}
		}
		if raw := c.Query("to"); raw != "" {
			if filter.To, err = time.Parse(time.RFC3339, raw); err != nil {
				WriteError(c, http.StatusBadRequest, CodeBadRequest, "invalid to")
				return
			}
		}

		reachable, err := reachableTenantsForIdentity(ctx, deps, principal)
		if err != nil {
			WriteInternalError(c, err, "resolve reachable tenants")
			return
		}

		fetched := make(map[string]activityTenantPage, len(reachable))
		actionSet := make(map[string]struct{})
		for _, t := range reachable {
			if prevCursor.Done[t.ID] {
				continue
			}
			tenantFilter := filter
			tenantFilter.Cursor = prevCursor.Tenants[t.ID]
			page, err := deps.AuditStore.ListForTenant(ctx, t.ID, tenantFilter)
			if err != nil {
				WriteInternalError(c, err, "list my activity")
				return
			}
			fetched[t.ID] = activityTenantPage{tenantName: t.Name, page: page}

			actions, err := deps.AuditStore.ListDistinctActions(ctx, t.ID, audit.Filter{Actor: principal.UserID, From: filter.From, To: filter.To})
			if err != nil {
				WriteInternalError(c, err, "list my activity actions")
				return
			}
			for _, a := range actions {
				actionSet[a] = struct{}{}
			}
		}

		merged, nextCursor, hasMore := mergeActivityPage(fetched, prevCursor, limit)

		rows := make([]myActivityRow, len(merged))
		for i, m := range merged {
			rows[i] = myActivityRow{
				Action:     m.event.Action,
				Artifact:   m.event.Artifact,
				Detail:     m.event.Detail,
				TenantName: m.tenantName,
				CreatedAt:  m.event.CreatedAt,
			}
		}

		availableActions := make([]string, 0, len(actionSet))
		for a := range actionSet {
			availableActions = append(availableActions, a)
		}
		sort.Strings(availableActions)

		meta := myActivityMeta{HasMore: hasMore, AvailableActions: availableActions}
		if hasMore {
			meta.NextCursor = nextCursor.encode()
		}
		c.JSON(http.StatusOK, gin.H{"data": rows, "meta": meta})
	}
}
