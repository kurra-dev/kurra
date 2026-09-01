package api

import (
	"net/http"

	"github.com/gin-gonic/gin"
)

// meTenant/meOrganization are the trimmed name/slug views meHandler
// returns — never the full tenancy.Tenant/org.Organization (which
// includes Settings, a freeform map not every caller of /me should see).
type meTenant struct {
	ID           string `json:"id"`
	Name         string `json:"name"`
	Slug         string `json:"slug"`
	MaxUpstreams int    `json:"max_upstreams"`
}

type meOrganization struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Slug string `json:"slug"`
}

type meResponse struct {
	UserID       string         `json:"user_id"`
	Role         string         `json:"role"`
	Tenant       meTenant       `json:"tenant"`
	Organization meOrganization `json:"organization"`
}

// meHandler serves GET /api/v1/me: the caller's own identity — no
// RequireAdminRole, since every authenticated principal (any role) needs
// this to render anything past sign-in. This is the one route the web
// console can call without already knowing its own tenant_id/org_id —
// every other admin route needs both in the path. See
// the frontend plan and
// the session auth design.
//
// @Summary		Get the caller's own identity
// @Description	Works for any authenticated principal, any role — a bearer token or a
// @Description	session cookie alike. Resolves tenant/organization display name and slug
// @Description	so the web console doesn't need a second call just to render its own nav.
// @Tags			admin
// @Security		BearerAuth
// @Success		200	{object}	meResponse
// @Failure		500	{object}	APIError	"internal_error"
// @Router			/api/v1/me [get]
func meHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		principal := PrincipalFrom(c)
		ctx := c.Request.Context()

		tenant, err := deps.Tenancy.GetTenant(ctx, principal.TenantID)
		if err != nil {
			WriteInternalError(c, err, "tenant lookup")
			return
		}
		organization, err := deps.Org.GetOrganization(ctx, principal.OrganizationID)
		if err != nil {
			WriteInternalError(c, err, "organization lookup")
			return
		}

		c.JSON(http.StatusOK, meResponse{
			UserID: principal.UserID,
			Role:   string(principal.Role),
			Tenant: meTenant{ID: tenant.ID, Name: tenant.Name, Slug: tenant.Slug, MaxUpstreams: tenant.MaxUpstreams},
			Organization: meOrganization{
				ID:   organization.ID,
				Name: organization.Name,
				Slug: organization.Slug,
			},
		})
	}
}
