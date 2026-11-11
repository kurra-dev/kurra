package api

import (
	"context"
	"errors"
	"log/slog"
	"maps"
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/entitlement"
	"github.com/kurra-dev/kurra/internal/orgaccess"
	"github.com/kurra-dev/kurra/internal/rbac"
	"github.com/kurra-dev/kurra/internal/session"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

type addOrgMembershipRequest struct {
	UserID string `json:"user_id"`
	Role   string `json:"role"`
} //@name AddOrgMembershipRequest

func writeLastOwner(c *gin.Context, action string) {
	WriteError(c, http.StatusConflict, CodeConflict,
		"cannot "+action+" the last owner: the organization would be left without an owner",
		FieldError{Field: "user_id", Message: "is the only owner of this organization"})
}

func recordOrgMembershipAudit(c *gin.Context, deps Deps, action, orgID string, metadata map[string]any) {
	event := newAuditEvent(c, action)
	event.TenantID = ""
	event.OrganizationID = orgID
	maps.Copy(event.Metadata, metadata)
	recordAudit(c, deps, event)
}

// listOrgMembershipsHandler lists org_id's memberships.
//
// @Summary		List organization memberships
// @Description	Requires the `org_memberships:read` permission on `org_id`, held by the owner and auditor organization roles.
// @Tags			memberships
// @Produce		json
// @Security		BearerAuth
// @Param			org_id	path	string	true	"Organization ID"
// @Success		200	{object}	object{data=[]orgaccess.Membership}
// @Failure		403	{object}	ErrorEnvelope	"forbidden"
// @Failure		500	{object}	ErrorEnvelope	"internal_error"
// @Router			/api/v1/organizations/{org_id}/memberships [get]
func listOrgMembershipsHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		orgID := c.Param("org_id")
		if !RequireOrgPermission(c, orgID, rbac.PermissionOrgMembershipsRead) {
			return
		}
		memberships, err := deps.OrgMemberships.ListMemberships(c.Request.Context(), orgID)
		if err != nil {
			WriteInternalError(c, err, "list organization memberships")
			return
		}
		c.JSON(http.StatusOK, gin.H{"data": memberships})
	}
}

// createOrgMembershipHandler grants a user of org_id an organization role,
// or changes the role of an existing membership.
//
// Granting needs org_memberships:write, and the user must belong to the
// organization. Owner is available in every build; auditor and viewer need
// the advanced RBAC entitlement. Demoting the last owner is refused.
//
// The one exception: the bootstrap token, unattributed and short-lived, may
// make a user the organization's first owner while the organization has no
// owner at all. That is how a fresh deployment gets its first human owner:
// with the bootstrap token, create a user in the tenant (POST
// /tenants/{tenant_id}/users) and make them owner here; they then sign in
// and create their own tokens (POST /me/tokens). Once any owner exists the
// bootstrap token is refused like every other unattributed principal, and
// workload identity tokens never act here.
//
// @Summary		Grant an organization role
// @Description	Requires the `org_memberships:write` permission on `org_id`, held by the owner organization role.
// @Description	The `auditor` and `viewer` roles need the advanced RBAC entitlement. While the organization
// @Description	has no owner, the bootstrap admin token may add its first owner.
// @Tags			memberships
// @Produce		json
// @Security		BearerAuth
// @Param			org_id	path	string					true	"Organization ID"
// @Param			body	body	addOrgMembershipRequest	true	"User ID and role"
// @Success		200	{object}	orgaccess.Membership	"role of an existing membership changed"
// @Success		201	{object}	orgaccess.Membership
// @Failure		400	{object}	ErrorEnvelope	"bad_request: malformed body"
// @Failure		403	{object}	ErrorEnvelope	"forbidden: not an owner, role not licensed, or the organization already has an owner"
// @Failure		409	{object}	ErrorEnvelope	"conflict: would demote the last owner"
// @Failure		422	{object}	ErrorEnvelope	"validation_error: bad role or user"
// @Failure		500	{object}	ErrorEnvelope	"internal_error"
// @Router			/api/v1/organizations/{org_id}/memberships [post]
func createOrgMembershipHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		orgID := c.Param("org_id")
		principal := PrincipalFrom(c)
		if principal.OrganizationID != orgID {
			WriteError(c, http.StatusForbidden, CodeForbidden, "organization mismatch")
			return
		}
		firstOwner := principal.UserID == "" && principal.BootstrapToken
		if !firstOwner && !RequireOrgPermission(c, orgID, rbac.PermissionOrgMembershipsWrite) {
			return
		}

		var req addOrgMembershipRequest
		if !BindJSON(c, &req) {
			return
		}
		role := tenancy.OrgRole(req.Role)
		if !orgaccess.ValidRole(role) {
			WriteError(c, http.StatusUnprocessableEntity, CodeValidationError, "role must be owner, auditor, or viewer",
				FieldError{Field: "role", Message: "must be one of: owner, auditor, viewer"})
			return
		}
		if firstOwner && role != tenancy.OrgRoleOwner {
			WriteError(c, http.StatusForbidden, CodeForbidden, "the bootstrap token may only add the organization's first owner")
			return
		}

		ctx := c.Request.Context()
		if orgaccess.Licensed(role) {
			licensed := false
			if deps.Entitlement != nil {
				var err error
				licensed, err = deps.Entitlement.HasFeature(ctx, orgID, entitlement.FeatureAdvancedRBAC)
				if err != nil {
					WriteInternalError(c, err, "entitlement lookup")
					return
				}
			}
			if !licensed {
				WriteError(c, http.StatusForbidden, CodeForbidden, "the auditor and viewer organization roles are not licensed for this organization",
					FieldError{Field: "role", Message: "not licensed"})
				return
			}
		}

		if req.UserID == "" || !validUUID(req.UserID) {
			writeUserNotInOrg(c)
			return
		}
		user, err := deps.Tenancy.GetUser(ctx, req.UserID)
		if errors.Is(err, tenancy.ErrNotFound) || (err == nil && user.OrganizationID != orgID) {
			writeUserNotInOrg(c)
			return
		}
		if err != nil {
			WriteInternalError(c, err, "user lookup")
			return
		}

		var m orgaccess.Membership
		var previous tenancy.OrgRole
		if firstOwner {
			m, err = deps.OrgMemberships.GrantFirstOwner(ctx, user.ID, orgID)
		} else {
			m, previous, err = deps.OrgMemberships.GrantOrgRole(ctx, user.ID, orgID, role)
		}
		switch {
		case errors.Is(err, orgaccess.ErrOwnerExists):
			WriteError(c, http.StatusForbidden, CodeForbidden, "the organization already has an owner")
			return
		case errors.Is(err, orgaccess.ErrLastOwner):
			writeLastOwner(c, "demote")
			return
		case err != nil:
			WriteInternalError(c, err, "grant organization role")
			return
		}

		metadata := map[string]any{"target_user_id": user.ID, "role": string(role)}
		if previous != "" {
			ch := audit.Changes{}
			ch.Set("role", string(previous), string(role))
			metadata = ch.Apply(metadata)
		}
		if firstOwner {
			metadata["via"] = "bootstrap_token"
		}
		deps.PermissionResolver.ForgetOrgRole(user.ID, orgID)
		recordOrgMembershipAudit(c, deps, audit.ActionOrgMembershipGrant, orgID, metadata)

		status := http.StatusCreated
		if previous != "" {
			status = http.StatusOK
		}
		c.JSON(status, m)
	}
}

// OrgRoleRemoved ends what userID's organization role in organizationID gave:
// its cached answer here, and every organization session (one with no
// tenant), which nothing else authenticates. Their tenant sessions stay.
// Without it a removed owner's organization session would keep working until
// the role cache expired on every replica, and a later grant of the role
// would bring old sessions back. A failure to end the sessions is logged: the
// role is already gone, so they fail at the next uncached check anyway.
func OrgRoleRemoved(ctx context.Context, resolver *PermissionResolver, sessions session.Store, userID, organizationID string) {
	resolver.ForgetOrgRole(userID, organizationID)
	if sessions == nil {
		return
	}
	if err := sessions.RevokeAllForUserInTenant(ctx, userID, ""); err != nil {
		slog.ErrorContext(ctx, "ending organization sessions after an organization role was removed failed",
			"user_id", userID, "organization_id", organizationID, "err", err)
	}
}

func writeUserNotInOrg(c *gin.Context) {
	WriteError(c, http.StatusUnprocessableEntity, CodeValidationError, "user_id does not belong to this organization",
		FieldError{Field: "user_id", Message: "does not belong to this organization"})
}

// removeOrgMembershipHandler removes user_id's membership in org_id.
//
// @Summary		Remove an organization membership
// @Description	Requires the `org_memberships:write` permission on `org_id`, held by the owner organization role.
// @Description	The last owner cannot be removed.
// @Tags			memberships
// @Produce		json
// @Security		BearerAuth
// @Param			org_id	path	string	true	"Organization ID"
// @Param			user_id	path	string	true	"User ID"
// @Success		204	"no body"
// @Failure		403	{object}	ErrorEnvelope	"forbidden"
// @Failure		404	{object}	ErrorEnvelope	"not_found"
// @Failure		409	{object}	ErrorEnvelope	"conflict: would remove the last owner"
// @Failure		500	{object}	ErrorEnvelope	"internal_error"
// @Router			/api/v1/organizations/{org_id}/memberships/{user_id} [delete]
func removeOrgMembershipHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		orgID := c.Param("org_id")
		if !RequireOrgPermission(c, orgID, rbac.PermissionOrgMembershipsWrite) {
			return
		}
		userID := c.Param("user_id")
		removed, err := deps.OrgMemberships.RemoveMembership(c.Request.Context(), userID, orgID)
		switch {
		case errors.Is(err, orgaccess.ErrNotFound):
			WriteError(c, http.StatusNotFound, CodeNotFound, "membership not found")
			return
		case errors.Is(err, orgaccess.ErrLastOwner):
			writeLastOwner(c, "remove")
			return
		case err != nil:
			WriteInternalError(c, err, "remove organization membership")
			return
		}
		OrgRoleRemoved(c.Request.Context(), deps.PermissionResolver, deps.Sessions, userID, orgID)
		recordOrgMembershipAudit(c, deps, audit.ActionOrgMembershipRemove, orgID,
			map[string]any{"target_user_id": userID, "role": string(removed)})
		c.AbortWithStatus(http.StatusNoContent)
	}
}
