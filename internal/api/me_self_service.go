package api

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"sort"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/pagination"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

// This file is the self-service counterpart to admin.go's tenant-wide
// token/session admin routes — see docs/design's Account screen: every
// authenticated principal, any role, needs to manage their OWN personal
// tokens and OWN sessions without needing tokens:write/sessions:revoke,
// which only admin holds today. None of these routes carry
// RequireAdminPermission for that reason, same posture as meHandler/
// listPermissionsHandler/listMyOrganizationsHandler above them.

// createMyTokenRequest deliberately has no role field — see
// createMyTokenHandler's doc for why a personal token always inherits
// the caller's own role rather than offering a picker.
type createMyTokenRequest struct {
	Name string `json:"name"`
}

// createMyTokenHandler mints a personal API token for the calling
// principal — always attributed to them (never req.UserID, which
// doesn't exist on this request type at all) and always at their own
// current role, never an admin-chosen one. That's not just the
// wireframe's own copy ("skips the role picker entirely — inherits the
// current session's role") but a real security requirement: unlike
// createTokenHandler (which only admin can reach, and only ever sets a
// role admin explicitly chose), a self-service route reachable by every
// role must never let the caller mint themselves a MORE privileged
// token than they already hold.
//
// @Summary		Create a personal API token
// @Description	Available to any authenticated principal, any role: always attributed
// @Description	to the caller and scoped to their own current role, matching the
// @Description	real CreateToken signature. See createTokenHandler for the tenant-wide,
// @Description	admin-only equivalent.
// @Tags			admin
// @Security		BearerAuth
// @Param			body	body	createMyTokenRequest	true	"Token name"
// @Success		201	{object}	auth.Token
// @Failure		400	{object}	APIError	"bad_request: malformed body"
// @Failure		422	{object}	APIError	"validation_error: missing name"
// @Failure		500	{object}	APIError	"internal_error"
// @Router			/api/v1/me/tokens [post]
func createMyTokenHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		var req createMyTokenRequest
		if err := c.ShouldBindJSON(&req); err != nil {
			WriteError(c, http.StatusBadRequest, CodeBadRequest, "invalid request body")
			return
		}
		if req.Name == "" {
			WriteError(c, http.StatusUnprocessableEntity, CodeValidationError, "name is required",
				FieldError{Field: "name", Message: "is required"})
			return
		}

		principal := PrincipalFrom(c)
		ctx := c.Request.Context()
		token, err := deps.Tokens.CreateToken(ctx, principal.TenantID, req.Name, principal.Role, principal.UserID)
		if err != nil {
			WriteInternalError(c, err, "create my token")
			return
		}

		if deps.Audit != nil {
			event := newAuditEvent(c, audit.ActionTokenCreate)
			event.Detail = fmt.Sprintf("name=%q role=%s", req.Name, principal.Role)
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

// myTokenResponse is auth.Token with the tenant name it belongs to
// attached server-side — so the web console can always render a real
// name for every row (including a token minted under a sibling tenant
// of the caller's own organization) without a client-side join, and
// without ever falling back to a raw tenant_id.
type myTokenResponse struct {
	auth.Token
	TenantName string `json:"tenant_name"`
}

// listMyTokensHandler lists the caller's own personal tokens across
// every tenant of their organization where their identity has an
// account — not just whichever tenant their current session/token
// happens to be scoped to. A separate surface from listTokensHandler
// (GET /tenants/{id}/tokens) rather than that route filtered
// client-side, for two real reasons: tokens:read isn't held by every
// role (auditor has neither tokens:read nor tokens:write), and a
// personal-token list has no business returning anyone else's tokens as
// raw response data just because a caller happened to also hold
// tokens:read. See reachableTenantsForIdentity's doc for the
// cross-tenant aggregation and why the organization is still a hard
// boundary.
//
// @Summary		List my personal API tokens
// @Description	Available to any authenticated principal, any role: never any other
// @Description	user's tokens, regardless of what the caller's role would otherwise let
// @Description	them see via GET /tenants/{tenant_id}/tokens. Aggregates across every
// @Description	tenant of the caller's own organization where their identity has an
// @Description	account, not just their current tenant.
// @Tags			admin
// @Security		BearerAuth
// @Success		200	{object}	object{data=[]myTokenResponse}
// @Failure		500	{object}	APIError	"internal_error"
// @Router			/api/v1/me/tokens [get]
func listMyTokensHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		ctx := c.Request.Context()
		principal := PrincipalFrom(c)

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
// @Description	Available to any authenticated principal, any role: 404s for a
// @Description	token_id that isn't one of the caller's own, in any tenant of their
// @Description	own organization.
// @Tags			admin
// @Security		BearerAuth
// @Param			token_id	path	string	true	"Token ID"
// @Success		204	"no body"
// @Failure		404	{object}	APIError	"not_found"
// @Failure		500	{object}	APIError	"internal_error"
// @Router			/api/v1/me/tokens/{token_id} [delete]
func revokeMyTokenHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		ctx := c.Request.Context()
		principal := PrincipalFrom(c)
		tokenID := c.Param("token_id")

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
				if t.ID == tokenID {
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

// meSessionResponse is session.Session trimmed to what the Account
// screen shows — never the session hash/id in a form anyone could
// replay, just enough to tell sessions apart and mark the caller's own.
type meSessionResponse struct {
	ID         string    `json:"id"`
	UserAgent  string    `json:"user_agent"`
	IP         string    `json:"ip"`
	CreatedAt  time.Time `json:"created_at"`
	LastSeenAt time.Time `json:"last_seen_at"`
	IsCurrent  bool      `json:"is_current"`
}

// listMySessionsHandler lists every live session belonging to the
// calling principal — the web console's "Active sessions" card.
// IsCurrent compares against auth.Principal.SessionID, empty (so never
// true) for a bearer-token-authenticated caller, which has no session
// to mark as current in the first place.
//
// @Summary		List my active sessions
// @Description	Available to any authenticated principal, any role.
// @Tags			admin
// @Security		BearerAuth
// @Success		200	{object}	object{data=[]meSessionResponse}
// @Failure		500	{object}	APIError	"internal_error"
// @Router			/api/v1/me/sessions [get]
func listMySessionsHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		principal := PrincipalFrom(c)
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
// @Description	Available to any authenticated principal, any role. 403s for the
// @Description	caller's own current session. Use the ordinary sign-out flow for that.
// @Tags			admin
// @Security		BearerAuth
// @Param			session_id	path	string	true	"Session ID"
// @Success		204	"no body"
// @Failure		403	{object}	APIError	"forbidden: can't log out your own current session here"
// @Failure		404	{object}	APIError	"not_found"
// @Failure		500	{object}	APIError	"internal_error"
// @Router			/api/v1/me/sessions/{session_id} [delete]
func revokeMySessionHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		principal := PrincipalFrom(c)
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
// out of itself. A bearer-token caller has an empty SessionID, which
// RevokeAllForUserExcept treats the same as RevokeAllForUser (nothing
// to except) — harmless: a machine token has no "current session" to
// preserve in the first place.
//
// @Summary		Log out my other sessions
// @Description	Available to any authenticated principal, any role. Never ends the
// @Description	session making this very request.
// @Tags			admin
// @Security		BearerAuth
// @Success		204	"no body"
// @Failure		500	{object}	APIError	"internal_error"
// @Router			/api/v1/me/sessions [delete]
func revokeMyOtherSessionsHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		principal := PrincipalFrom(c)
		ctx := c.Request.Context()
		if err := deps.Sessions.RevokeAllForUserExcept(ctx, principal.UserID, principal.SessionID); err != nil {
			WriteInternalError(c, err, "revoke other sessions")
			return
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

// myActivityRow is one row of the caller's own personal activity feed
// — the self-service counterpart to audit_events.go's auditEventRow,
// scoped to the caller's own actor identity instead of gated by
// audit:read. Actor itself is omitted: every row is already known to
// be the caller's own. TenantName is resolved server-side, same as
// myTokenResponse above, so the web console never needs a client-side
// tenant_id -> name join.
type myActivityRow struct {
	Action     string    `json:"action"`
	Artifact   string    `json:"artifact,omitempty"`
	Detail     string    `json:"detail,omitempty"`
	TenantName string    `json:"tenant_name,omitempty"`
	CreatedAt  time.Time `json:"created_at"`
}

// myActivityMeta is listMyActivityHandler's own response envelope —
// paginationMeta's NextCursor/HasMore (this endpoint's cursor is
// activityCursor's opaque encoding, not that shared type's own format,
// but the JSON shape is identical) plus AvailableActions, the known
// set the Activity tab's action filter can offer right now.
type myActivityMeta struct {
	NextCursor       string   `json:"next_cursor,omitempty"`
	HasMore          bool     `json:"has_more"`
	AvailableActions []string `json:"available_actions"`
}

// listMyActivityHandler lists the caller's own recent audit-trail
// activity — the Account screen's Activity tab, open to every role
// unlike GET /tenants/{tenant_id}/audit-events (audit_events.go),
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
// @Description	Available to any authenticated principal, any role: never anyone
// @Description	else's activity, regardless of the caller's own audit:read grant.
// @Description	Aggregates across every tenant of the caller's own organization
// @Description	where their identity has an account. Newest first.
// @Tags			admin
// @Security		BearerAuth
// @Param			limit	query	int		false	"Page size (default 50, max 200)"
// @Param			cursor	query	string	false	"Opaque pagination cursor from a previous page's meta.next_cursor"
// @Param			action	query	string	false	"Exact action value to filter to — see meta.available_actions for the known set"
// @Param			from	query	string	false	"RFC3339 lower bound (inclusive) on created_at"
// @Param			to		query	string	false	"RFC3339 upper bound (inclusive) on created_at"
// @Success		200	{object}	object{data=[]myActivityRow,meta=myActivityMeta}
// @Failure		400	{object}	APIError	"bad_request: invalid cursor, or a malformed from/to"
// @Failure		500	{object}	APIError	"internal_error"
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
