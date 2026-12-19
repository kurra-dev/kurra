package api

import (
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/githubauth"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

// myInvite is a pending invite addressed to the caller's GitHub login.
type myInvite struct {
	ID               string    `json:"id"`
	TenantID         string    `json:"tenant_id"`
	TenantName       string    `json:"tenant_name"`
	OrganizationID   string    `json:"organization_id"`
	OrganizationName string    `json:"organization_name"`
	Role             string    `json:"role"`
	InvitedByEmail   string    `json:"invited_by_email,omitempty"`
	ExpiresAt        time.Time `json:"expires_at"`
	CreatedAt        time.Time `json:"created_at"`
} //@name MyInvite

func toMyInvite(o githubauth.UserInvite) myInvite {
	return myInvite{
		ID:               o.Invite.ID,
		TenantID:         o.Tenant.ID,
		TenantName:       o.Tenant.Name,
		OrganizationID:   o.Tenant.OrganizationID,
		OrganizationName: o.OrganizationName,
		Role:             string(o.Invite.Role),
		InvitedByEmail:   o.Invite.InvitedByEmail,
		ExpiresAt:        o.Invite.ExpiresAt,
		CreatedAt:        o.Invite.CreatedAt,
	}
}

// listMyInvitesHandler lists the live invites addressed to the caller's
// GitHub login for tenants they are not already in.
//
// @Summary		List my pending invites
// @Description	Live (unconsumed, unexpired) invites addressed to the GitHub login linked to
// @Description	the caller's account, across organizations, minus tenants the caller already
// @Description	belongs to. Empty when the account has no GitHub identity. Browser session
// @Description	only, any role.
// @Tags			me
// @Produce		json
// @Security		BearerAuth
// @Success		200	{object}	object{data=[]myInvite}
// @Failure		403	{object}	ErrorEnvelope	"forbidden: a bearer token"
// @Failure		500	{object}	ErrorEnvelope	"internal_error"
// @Router			/api/v1/me/invites [get]
func listMyInvitesHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		principal := PrincipalFrom(c)
		if principal.UserID == "" {
			WriteError(c, http.StatusForbidden, CodeForbidden, "an unattributed token has no invites")
			return
		}
		data := []myInvite{}
		if deps.GitHubAuth != nil {
			offers, err := deps.GitHubAuth.InvitesForUser(c.Request.Context(), principal.UserID)
			if err != nil {
				WriteInternalError(c, err, "list my invites")
				return
			}
			for _, o := range offers {
				data = append(data, toMyInvite(o))
			}
		}
		c.JSON(http.StatusOK, gin.H{"data": data})
	}
}

// acceptMyInviteResponse names where the caller landed. The session is
// unchanged: switching into the tenant is POST /api/v1/tenants/{tenant_id}/sessions.
type acceptMyInviteResponse struct {
	TenantID         string `json:"tenant_id"`
	TenantName       string `json:"tenant_name"`
	OrganizationID   string `json:"organization_id"`
	OrganizationName string `json:"organization_name"`
	Role             string `json:"role"`
} //@name AcceptMyInviteResponse

// myInviteAction is the shared shell of accept and decline: a browser
// session is required (a bearer token must not be able to join its owner to
// another organization), then act runs against the matching offer.
func myInviteAction(deps Deps, auditAction string, act func(c *gin.Context, userID, inviteID string) (githubauth.UserInvite, error), respond func(c *gin.Context, o githubauth.UserInvite)) gin.HandlerFunc {
	return func(c *gin.Context) {
		principal := PrincipalFrom(c)
		if principal.UserID == "" {
			WriteError(c, http.StatusForbidden, CodeForbidden, "an unattributed token can't act on invites")
			return
		}
		if _, ok := bearerToken(c.Request); ok {
			WriteError(c, http.StatusForbidden, CodeForbidden, "answering an invite requires a browser session, not a bearer token")
			return
		}
		if deps.GitHubAuth == nil {
			WriteError(c, http.StatusNotFound, CodeNotFound, "invite not found")
			return
		}
		inviteID := c.Param("invite_id")
		o, err := act(c, principal.UserID, inviteID)
		var seatErr *tenancy.SeatLimitError
		switch {
		case errors.As(err, &seatErr):
			writeSeatLimit(c, seatErr)
			return
		case errors.Is(err, githubauth.ErrInviteNotFound):
			WriteError(c, http.StatusNotFound, CodeNotFound, "invite not found")
			return
		case errors.Is(err, errInviteWhileSSODecides):
			WriteError(c, http.StatusConflict, CodeConflict, err.Error())
			return
		case errors.Is(err, githubauth.ErrEmailRequired), errors.Is(err, githubauth.ErrEmailClaimed):
			WriteError(c, http.StatusForbidden, CodeForbidden, err.Error())
			return
		case err != nil:
			WriteInternalError(c, err, "my invite: "+auditAction)
			return
		}
		if deps.Audit != nil {
			event := newAuditEvent(c, auditAction)
			event.Metadata["invite_id"] = inviteID
			event.TenantID = o.Tenant.ID
			if err := deps.Audit.Record(c.Request.Context(), event); err != nil {
				slog.WarnContext(c.Request.Context(), "audit record failed", "err", err)
			}
		}
		respond(c, o)
	}
}

// acceptMyInviteHandler joins the caller to the invite's tenant.
//
// @Summary		Accept a pending invite
// @Description	Joins the caller to the invite's tenant under its role and consumes the invite.
// @Description	An invite to another organization creates the caller's account there, linked
// @Description	to the same GitHub identity. The session is not switched: use
// @Description	POST /api/v1/tenants/{tenant_id}/sessions to move into the tenant. Browser
// @Description	session only.
// @Tags			me
// @Produce		json
// @Security		BearerAuth
// @Param			invite_id	path	string	true	"Invite ID"
// @Success		200	{object}	acceptMyInviteResponse
// @Failure		403	{object}	ErrorEnvelope	"forbidden: bearer token, or no verified email"
// @Failure		404	{object}	ErrorEnvelope	"not_found: no such pending invite for the caller"
// @Failure		409	{object}	ErrorEnvelope	"conflict: the organization's single sign-on rules decide tenant access"
// @Failure		500	{object}	ErrorEnvelope	"internal_error"
// @Router			/api/v1/me/invites/{invite_id}/accept [post]
func acceptMyInviteHandler(deps Deps) gin.HandlerFunc {
	return myInviteAction(deps, audit.ActionTenantInviteAccept,
		func(c *gin.Context, userID, inviteID string) (githubauth.UserInvite, error) {
			ctx := c.Request.Context()
			if deps.SSOAccess != nil {
				offers, err := deps.GitHubAuth.InvitesForUser(ctx, userID)
				if err != nil {
					return githubauth.UserInvite{}, err
				}
				for _, o := range offers {
					if o.Invite.ID != inviteID {
						continue
					}
					if err := inviteAcceptable(ctx, deps, o.Tenant.OrganizationID); err != nil {
						return githubauth.UserInvite{}, err
					}
				}
			}
			return deps.GitHubAuth.AcceptInviteForUser(ctx, userID, inviteID)
		},
		func(c *gin.Context, o githubauth.UserInvite) {
			c.JSON(http.StatusOK, acceptMyInviteResponse{
				TenantID:         o.Tenant.ID,
				TenantName:       o.Tenant.Name,
				OrganizationID:   o.Tenant.OrganizationID,
				OrganizationName: o.OrganizationName,
				Role:             string(o.Invite.Role),
			})
		})
}

// declineMyInviteHandler deletes the invite.
//
// @Summary		Decline a pending invite
// @Description	Deletes the invite, as an admin's revoke does; the inviter can invite again.
// @Description	Browser session only.
// @Tags			me
// @Security		BearerAuth
// @Param			invite_id	path	string	true	"Invite ID"
// @Success		204	"no body"
// @Failure		403	{object}	ErrorEnvelope	"forbidden: bearer token"
// @Failure		404	{object}	ErrorEnvelope	"not_found: no such pending invite for the caller"
// @Failure		500	{object}	ErrorEnvelope	"internal_error"
// @Router			/api/v1/me/invites/{invite_id}/decline [post]
func declineMyInviteHandler(deps Deps) gin.HandlerFunc {
	return myInviteAction(deps, audit.ActionTenantInviteDecline,
		func(c *gin.Context, userID, inviteID string) (githubauth.UserInvite, error) {
			return deps.GitHubAuth.DeclineInviteForUser(c.Request.Context(), userID, inviteID)
		},
		func(c *gin.Context, _ githubauth.UserInvite) {
			c.AbortWithStatus(http.StatusNoContent)
		})
}
