package api

import (
	"errors"
	"fmt"
	"log/slog"
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

type createInviteRequest struct {
	GitHubLogin string `json:"github_login"`
	Role        string `json:"role"`
}

// createInviteHandler pre-authorizes a GitHub login for tenantID —
// "+ Invite by GitHub" on the web console's Users screen, distinct from
// (and additive to) POST .../users: that endpoint creates a directory-only
// User stub with no way to ever sign in, while an accepted invite grants
// a real GitHub OAuth sign-in straight into tenantID under role. See
// the GitHub invite design.
//
// @Summary		Invite a GitHub login
// @Description	Requires RoleAdmin on tenant_id. Pre-authorizes github_login (case-insensitive)
// @Description	for this tenant under role; internal/githubauth's provision() consumes it on
// @Description	that login's first "Sign in with GitHub", instead of the ordinary onboarding/
// @Description	signup-disabled paths. Expires after tenancy.DefaultInviteExpiry if never accepted.
// @Tags			admin
// @Security		BearerAuth
// @Param			tenant_id	path	string					true	"Tenant ID"
// @Param			body		body	createInviteRequest	true	"GitHub login + role"
// @Success		201	{object}	tenancy.Invite
// @Failure		400	{object}	APIError	"bad_request: malformed body"
// @Failure		409	{object}	APIError	"conflict: this tenant already has a live pending invite for this login"
// @Failure		422	{object}	APIError	"validation_error: missing github_login, or bad role"
// @Failure		500	{object}	APIError	"internal_error"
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
		ctx := c.Request.Context()
		role, ok := ValidateRoleName(ctx, deps.RBAC, tenantID, req.Role)
		if !ok {
			WriteError(c, http.StatusUnprocessableEntity, CodeValidationError, RoleValidationMessage,
				FieldError{Field: "role", Message: RoleValidationFieldMessage})
			return
		}

		invitedBy := PrincipalFrom(c).UserID
		invite, err := deps.Tenancy.CreateInvite(ctx, tenantID, req.GitHubLogin, role, invitedBy)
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

// listInvitesHandler lists tenantID's live (unconsumed) pending invites
// — backs the web console's Users screen "Pending invites" section.
//
// @Summary		List pending GitHub invites
// @Description	Requires RoleReadOnly on tenant_id. Live (unconsumed) invites only; an
// @Description	accepted invite stops appearing here once internal/githubauth's provision()
// @Description	consumes it.
// @Tags			admin
// @Security		BearerAuth
// @Param			tenant_id	path	string	true	"Tenant ID"
// @Success		200	{array}		tenancy.Invite
// @Failure		500	{object}	APIError	"internal_error"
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
// @Description	Requires RoleAdmin on tenant_id.
// @Tags			admin
// @Security		BearerAuth
// @Param			tenant_id	path	string	true	"Tenant ID"
// @Param			invite_id	path	string	true	"Invite ID"
// @Success		204	"no body"
// @Failure		404	{object}	APIError	"not_found: invite_id not found, or not in this tenant"
// @Failure		500	{object}	APIError	"internal_error"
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
