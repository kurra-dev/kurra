package api

import (
	"log/slog"
	"net/http"
	"sort"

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

	// Permissions is this principal's resolved permission set (see
	// auth.Principal.Permissions), sorted for a stable response — the web
	// console gates real UI (nav items, action buttons) on membership in
	// this list instead of the display-only Role name above, so a tenant's
	// own custom role shows/hides exactly what its actual permission
	// bundle allows, not just what the five system role *names* would
	// have. Empty, not omitted, for a principal no resolver ran for
	// (Permissions == nil on the principal — see its own doc) so the web
	// console can tell "resolved to nothing" from "field missing" the same
	// way HasPermission does server-side.
	Permissions []string `json:"permissions"`

	// Login/Name/AvatarURL are display-only, resolved via deps.Profile —
	// see Deps.Profile's doc. Omitted entirely for a principal no
	// resolver knows (a machine token, or Profile unset), not just
	// empty strings — the web console treats their absence as "fall
	// back to initials," not "an account with a blank name."
	Login     string `json:"login,omitempty"`
	Name      string `json:"name,omitempty"`
	AvatarURL string `json:"avatar_url,omitempty"`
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

		// Best-effort: a profile-resolution failure is cosmetic, never
		// worth failing the whole /me call over — this is the one route
		// every authenticated principal needs just to render at all.
		var profile Profile
		if deps.Profile != nil {
			p, ok, err := deps.Profile.ResolveProfile(ctx, principal.UserID)
			if err != nil {
				slog.WarnContext(ctx, "resolving display profile failed", "user_id", principal.UserID, "error", err)
			} else if ok {
				profile = p
			}
		}

		permissions := make([]string, 0, len(principal.Permissions))
		for p := range principal.Permissions {
			permissions = append(permissions, p)
		}
		sort.Strings(permissions)

		c.JSON(http.StatusOK, meResponse{
			UserID:      principal.UserID,
			Role:        string(principal.Role),
			Permissions: permissions,
			Tenant:      meTenant{ID: tenant.ID, Name: tenant.Name, Slug: tenant.Slug, MaxUpstreams: tenant.MaxUpstreams},
			Organization: meOrganization{
				ID:   organization.ID,
				Name: organization.Name,
				Slug: organization.Slug,
			},
			Login:     profile.Login,
			Name:      profile.Name,
			AvatarURL: profile.AvatarURL,
		})
	}
}
