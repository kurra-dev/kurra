package api

import (
	"log/slog"
	"net/http"
	"sort"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

// meTenant is a condensed view of the caller's tenant — just enough to
// render it in the console, not the tenant's full configuration.
type meTenant struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Slug string `json:"slug"`
} //@name MeTenant

type meOrganization struct {
	ID   string `json:"id"`
	Name string `json:"name"`
} //@name MeOrganization

type meResponse struct {
	UserID string `json:"user_id"`
	// ServicePrincipalID is set when the caller is a service principal's
	// token; user_id is then empty.
	ServicePrincipalID string `json:"service_principal_id,omitempty"`
	// Role is the caller's role in its current tenant; null for an
	// organization session, which has no tenant.
	Role *string `json:"role" extensions:"x-nullable"`
	// OrgRole is the caller's role in its organization: null when it has
	// none, and always null for an unattributed token or a service
	// principal. The org-scoped permissions it grants are already in
	// permissions.
	OrgRole *string `json:"org_role" enums:"owner,auditor,viewer" extensions:"x-nullable"`
	// Tenant is the tenant the caller is working in; null for an
	// organization session: someone with an organization role and no
	// tenant membership, who can use only the organization's own routes.
	Tenant       *meTenant      `json:"tenant" extensions:"x-nullable"`
	Organization meOrganization `json:"organization"`

	// The caller's full set of resolved permissions, sorted for a stable
	// response. Use this list, not the display-only `role` field above, to
	// decide what the caller can actually do: a tenant's own custom role
	// shows exactly the permissions it grants, not just what a system role
	// name would imply. Always present as a list (empty, not omitted, if
	// the caller has no resolved permissions), so callers can distinguish
	// "no permissions" from a missing field.
	Permissions []string `json:"permissions"`

	// The caller's display name and avatar, when kurra has profile data
	// for them. Omitted entirely for API tokens or accounts kurra has no
	// profile information for, not sent as an empty string, since the
	// console treats an omitted field differently from a blank one.
	Login     string `json:"login,omitempty"`
	Name      string `json:"name,omitempty"`
	AvatarURL string `json:"avatar_url,omitempty"`

	// The personal-token lifetime that applies in the caller's current
	// tenant (tenant setting capped by the organization's).
	TokenLifetime *meTokenLifetime `json:"token_lifetime,omitempty"`
} //@name Me

// meTokenLifetime: default_days is what POST /me/tokens applies when
// expires_in_days is omitted, 90 or the maximum when that is lower.
// max_days is the most it accepts, and is absent when no maximum is
// set: then any lifetime is accepted, and never_expires too.
type meTokenLifetime struct {
	DefaultDays float64  `json:"default_days"`
	MaxDays     *float64 `json:"max_days,omitempty"`
} //@name MeTokenLifetime

// meHandler serves GET /api/v1/me: the caller's own identity — no
// RequireAdminPermission, since every authenticated principal (any role)
// needs this to render anything past sign-in. This is the one route the
// web console can call without already knowing its own tenant_id/org_id —
// every other admin route needs both in the path.
//
// @Summary		Get the caller's own identity
// @Description	Works for any authenticated principal, any role: a bearer token or a
// @Description	session cookie alike. Resolves the tenant's display name/slug and the
// @Description	organization's display name inline, so a caller doesn't need a second
// @Description	request just to get them. `org_role` is the caller's organization role (`owner`,
// @Description	`auditor` or `viewer`): null without one, and for an unattributed token or a
// @Description	service principal.
// @Tags			me
// @Produce		json
// @Security		BearerAuth
// @Success		200	{object}	meResponse
// @Failure		500	{object}	ErrorEnvelope	"internal_error"
// @Router			/api/v1/me [get]
func meHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		principal := PrincipalFrom(c)
		ctx := c.Request.Context()

		var tenant *meTenant
		var role *string
		if principal.TenantID != "" {
			t, err := deps.Tenancy.GetTenant(ctx, principal.TenantID)
			if err != nil {
				WriteInternalError(c, err, "tenant lookup")
				return
			}
			tenant = &meTenant{ID: t.ID, Name: t.Name, Slug: t.Slug}
			name := string(principal.Role)
			role = &name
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

		var lifetime *meTokenLifetime
		if tenant == nil {
			// No tenant, so no personal tokens to mint.
		} else if settings, err := tenancy.EffectiveSettings(ctx, deps.Tenancy, deps.Org, principal.TenantID); err != nil {
			slog.WarnContext(ctx, "resolving token lifetime failed", "tenant_id", principal.TenantID, "error", err)
		} else {
			defaultDays, ceiling, capped := tokenLifetimeDefaults(settings)
			lifetime = &meTokenLifetime{DefaultDays: defaultDays}
			if capped {
				lifetime.MaxDays = &ceiling
			}
		}

		c.JSON(http.StatusOK, meResponse{
			UserID:             principal.UserID,
			ServicePrincipalID: principal.ServicePrincipalID,
			Role:               role,
			OrgRole:            meOrgRole(c, deps, principal),
			Permissions:        permissions,
			Tenant:             tenant,
			Organization: meOrganization{
				ID:   organization.ID,
				Name: organization.Name,
			},
			Login:     profile.Login,
			Name:      profile.Name,
			AvatarURL: profile.AvatarURL,

			TokenLifetime: lifetime,
		})
	}
}

// meOrgRole resolves the caller's organization role through the permission
// resolver's cache, nil when it has none. A failed lookup is logged and
// reported as none, the same way the resolver then withholds the role's
// permissions.
func meOrgRole(c *gin.Context, deps Deps, principal auth.Principal) *string {
	if deps.PermissionResolver == nil || principal.UserID == "" || principal.ServicePrincipalID != "" {
		return nil
	}
	ctx := c.Request.Context()
	role, err := deps.PermissionResolver.OrgRole(ctx, principal.UserID, principal.OrganizationID)
	if err != nil {
		slog.WarnContext(ctx, "resolving organization role failed", "organization_id", principal.OrganizationID, "error", err)
		return nil
	}
	if role == "" {
		return nil
	}
	name := string(role)
	return &name
}
