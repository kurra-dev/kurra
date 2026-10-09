package api

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/githubauth"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

type createInviteRequest struct {
	GitHubLogin string `json:"github_login"`
	Role        string `json:"role"`
} //@name CreateInviteRequest

// createInviteHandler pre-authorizes a GitHub login for tenantID —
// "+ Invite by GitHub" on the web console's Users screen, distinct from
// (and additive to) POST .../users: that endpoint creates a directory-only
// User stub with no way to ever sign in, while an accepted invite grants
// a real GitHub OAuth sign-in straight into tenantID under role. See
// the GitHub invite design.
//
// @Summary		Invite a GitHub login
// @Description	Requires the `users:write` permission on `tenant_id`. Pre-authorizes github_login
// @Description	(case-insensitive) to sign in to this tenant under role, the first time that
// @Description	login signs in with GitHub, bypassing the ordinary sign-up flow, which is
// @Description	otherwise closed. Expires automatically after 14 days if never accepted.
// @Description	Behaviour changes: the role may not include permissions the caller does not hold
// @Description	(403 `permission_escalation`, system admin exempt). A live invite holds a seat:
// @Description	403 `quota_exceeded` once members plus live invites reach the organization's member
// @Description	limit (`max_members`, unlimited when unset); consuming the invite then needs no
// @Description	further check. The response carries `invited_by_email` and `expired`.
// @Tags			users
// @Produce		json
// @Security		BearerAuth
// @Param			tenant_id	path	string					true	"Tenant ID"
// @Param			body		body	createInviteRequest	true	"GitHub login + role"
// @Success		201	{object}	tenancy.Invite
// @Failure		400	{object}	ErrorEnvelope	"bad_request: malformed body"
// @Failure		403	{object}	ErrorEnvelope	"permission_escalation: the role holds permissions the caller does not (keys in details); quota_exceeded: member limit reached"
// @Failure		409	{object}	ErrorEnvelope	"conflict: this tenant already has a live pending invite for this login"
// @Failure		422	{object}	ErrorEnvelope	"validation_error: missing github_login, or bad role"
// @Failure		500	{object}	ErrorEnvelope	"internal_error"
// @Router			/api/v1/tenants/{tenant_id}/invites [post]
func createInviteHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		tenantID := c.Param("tenant_id")
		if !SameAdminTenant(c, tenantID) {
			return
		}

		var req createInviteRequest
		if err := c.ShouldBindJSON(&req); err != nil {
			WriteError(c, http.StatusBadRequest, CodeBadRequest, "invalid request body")
			return
		}
		if req.GitHubLogin == "" {
			WriteError(c, http.StatusUnprocessableEntity, CodeValidationError, "github_login is required",
				FieldError{Field: "github_login", Message: "is required"})
			return
		}
		githubUserID, ok := resolveInviteGitHubID(c, deps, req.GitHubLogin)
		if !ok {
			return
		}
		if ms := memberStoreOf(deps); ms != nil {
			createInviteWithMembers(c, deps, ms, tenantID, req.GitHubLogin, githubUserID, req.Role)
			return
		}
		ctx := c.Request.Context()
		role, ok := ValidateRoleName(ctx, deps.RBAC, tenantID, req.Role)
		if !ok {
			WriteError(c, http.StatusUnprocessableEntity, CodeValidationError, RoleValidationMessage,
				FieldError{Field: "role", Message: RoleValidationFieldMessage})
			return
		}

		invitedBy := PrincipalFrom(c).UserID
		invite, err := deps.Tenancy.CreateInvite(ctx, tenantID, req.GitHubLogin, role, invitedBy, tenancy.WithGitHubUserID(githubUserID))
		if errors.Is(err, tenancy.ErrInviteAlreadyPending) {
			WriteError(c, http.StatusConflict, CodeConflict, "this tenant already has a pending invite for this github login")
			return
		}
		if err != nil {
			WriteInternalError(c, err, "create invite")
			return
		}

		if deps.Audit != nil {
			event := newAuditEvent(c, audit.ActionTenantInviteCreate)
			event.Detail = fmt.Sprintf("github_login=%s role=%s", req.GitHubLogin, role)
			event.TenantID = tenantID
			if err := deps.Audit.Record(ctx, event); err != nil {
				slog.WarnContext(ctx, "audit record failed", "err", err)
			}
		}
		c.JSON(http.StatusCreated, invite)
	}
}

// GitHubUserResolver finds the numeric id of the GitHub account that has a
// login, satisfied by *githubauth.Handler.
type GitHubUserResolver interface {
	ResolveUserID(ctx context.Context, login string) (string, error)
}

// resolveInviteGitHubID binds an invite to the account that has login now: a
// login can change hands before the invite is taken, the id cannot. It
// returns false after writing the response when the login names no account or
// GitHub cannot be asked.
func resolveInviteGitHubID(c *gin.Context, deps Deps, login string) (string, bool) {
	var resolver GitHubUserResolver
	switch {
	case deps.GitHubUsers != nil:
		resolver = deps.GitHubUsers
	case deps.GitHubAuth != nil:
		resolver = deps.GitHubAuth
	default:
		WriteError(c, http.StatusNotImplemented, CodeNotImplemented, "invites need GitHub sign-in, which is not configured on this deployment")
		return "", false
	}
	id, err := resolver.ResolveUserID(c.Request.Context(), login)
	switch {
	case errors.Is(err, githubauth.ErrGitHubUserNotFound):
		WriteError(c, http.StatusUnprocessableEntity, CodeValidationError, "no GitHub account has this login",
			FieldError{Field: "github_login", Message: "no GitHub account has this login"})
		return "", false
	case err != nil:
		slog.WarnContext(c.Request.Context(), "invite: resolving the GitHub login failed", "err", err)
		WriteError(c, http.StatusBadGateway, CodeBadGateway, "could not check the GitHub login with GitHub; try again shortly")
		return "", false
	}
	return id, true
}

// listInvitesHandler lists tenantID's live (unconsumed) pending invites
// — backs the web console's Users screen "Pending invites" section.
//
// @Summary		List pending GitHub invites
// @Description	Requires the `users:read` permission on `tenant_id`. Live (not yet accepted) invites
// @Description	only: an invite stops appearing here as soon as it's accepted. Expired invites are
// @Description	still listed (`expired: true`) so they can be revoked; `invited_by_email` names the
// @Description	inviter when they still exist.
// @Tags			users
// @Produce		json
// @Security		BearerAuth
// @Param			tenant_id	path	string	true	"Tenant ID"
// @Success		200	{array}		tenancy.Invite
// @Failure		500	{object}	ErrorEnvelope	"internal_error"
// @Router			/api/v1/tenants/{tenant_id}/invites [get]
func listInvitesHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		tenantID := c.Param("tenant_id")
		if !SameAdminTenant(c, tenantID) {
			return
		}

		invites, err := deps.Tenancy.ListInvites(c.Request.Context(), tenantID)
		if err != nil {
			WriteInternalError(c, err, "list invites")
			return
		}
		c.JSON(http.StatusOK, invites)
	}
}

// revokeInviteHandler deletes a pending invite outright — see
// tenancy.Store.RevokeInvite's doc for why this doesn't reuse
// consumed_at.
//
// @Summary		Revoke a pending GitHub invite
// @Description	Requires the `admin` role on `tenant_id`.
// @Tags			users
// @Produce		json
// @Security		BearerAuth
// @Param			tenant_id	path	string	true	"Tenant ID"
// @Param			invite_id	path	string	true	"Invite ID"
// @Success		204	"no body"
// @Failure		404	{object}	ErrorEnvelope	"not_found: `invite_id` not found, or not in this tenant"
// @Failure		500	{object}	ErrorEnvelope	"internal_error"
// @Router			/api/v1/tenants/{tenant_id}/invites/{invite_id} [delete]
func revokeInviteHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		tenantID := c.Param("tenant_id")
		if !SameAdminTenant(c, tenantID) {
			return
		}

		inviteID := c.Param("invite_id")
		ctx := c.Request.Context()
		err := deps.Tenancy.RevokeInvite(ctx, tenantID, inviteID)
		if errors.Is(err, tenancy.ErrNotFound) {
			WriteError(c, http.StatusNotFound, CodeNotFound, "invite not found")
			return
		}
		if err != nil {
			WriteInternalError(c, err, "revoke invite")
			return
		}

		if deps.Audit != nil {
			event := newAuditEvent(c, audit.ActionTenantInviteRevoke)
			event.Detail = "invite_id=" + inviteID
			event.TenantID = tenantID
			if err := deps.Audit.Record(ctx, event); err != nil {
				slog.WarnContext(ctx, "audit record failed", "err", err)
			}
		}
		c.AbortWithStatus(http.StatusNoContent)
	}
}
