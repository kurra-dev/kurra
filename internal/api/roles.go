package api

import (
	"errors"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/rbac"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

// RoleResponse is one role (system or tenant-defined custom) with its full
// permission bundle embedded. tenant_id is omitted entirely for a system
// role rather than sent as null.
type RoleResponse struct {
	ID          string    `json:"id"`
	TenantID    string    `json:"tenant_id,omitempty"`
	Name        string    `json:"name"`
	Description string    `json:"description,omitempty"`
	IsSystem    bool      `json:"is_system"`
	Permissions []string  `json:"permissions"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
	// MemberCount/TokenCount: this tenant's users and tokens holding the
	// role (the references that make a delete 409). Always present on
	// list and get; omitted on create/update responses (nil).
	MemberCount *int `json:"member_count,omitempty"`
	TokenCount  *int `json:"token_count,omitempty"`
} //@name CustomRole

// NewRoleResponse renders role with its permission keys; usage is left nil.
func NewRoleResponse(role rbac.Role, perms map[string]struct{}) RoleResponse {
	keys := make([]string, 0, len(perms))
	for k := range perms {
		keys = append(keys, k)
	}
	resp := RoleResponse{
		ID:          role.ID,
		Name:        role.Name,
		Description: role.Description,
		IsSystem:    role.IsSystem,
		Permissions: keys,
		CreatedAt:   role.CreatedAt,
		UpdatedAt:   role.UpdatedAt,
	}
	if role.TenantID != nil {
		resp.TenantID = *role.TenantID
	}
	return resp
}

// WithUsage sets the member and token counts.
func (r RoleResponse) WithUsage(u rbac.RoleUsage) RoleResponse {
	m, t := u.Members, u.Tokens
	r.MemberCount, r.TokenCount = &m, &t
	return r
}

// ResolveOwnedRole looks up roleID and confirms it's either a system role
// or belongs to tenantID — the tenant-scoping check rbac.Store.GetRole
// itself deliberately doesn't do (see its doc). Writes the response and
// returns ok=false on any failure — not_found rather than forbidden for
// a role belonging to another tenant, per contributing/api.md's "never
// leak cross-tenant existence" rule.
func ResolveOwnedRole(c *gin.Context, store rbac.Store, tenantID, roleID string) (rbac.Role, bool) {
	role, err := store.GetRole(c.Request.Context(), roleID)
	if errors.Is(err, rbac.ErrNotFound) {
		WriteError(c, http.StatusNotFound, CodeNotFound, "role not found")
		return rbac.Role{}, false
	}
	if err != nil {
		WriteInternalError(c, err, "get role")
		return rbac.Role{}, false
	}
	if !role.IsSystem && (role.TenantID == nil || *role.TenantID != tenantID) {
		WriteError(c, http.StatusNotFound, CodeNotFound, "role not found")
		return rbac.Role{}, false
	}
	return role, true
}

// listRolesHandler returns every system role plus the tenant's own custom
// roles. Reading is open at every license tier so the console can show the
// built-in roles; only creating, editing and deleting custom roles is
// licensed (see the enterprise custom-roles routes).
//
// @Summary		List a tenant's roles
// @Description	Every system role plus `tenant_id`'s own custom roles. Requires the `roles:read` permission. Available at every license tier; creating custom roles is an enterprise feature.
// @Description	Each role carries `member_count` and `token_count` (this tenant's users and tokens holding it).
// @Tags			roles
// @Produce		json
// @Security		BearerAuth
// @Param			tenant_id	path	string	true	"Tenant ID"
// @Success		200	{object}	object{data=[]RoleResponse}
// @Failure		500	{object}	ErrorEnvelope	"internal_error"
// @Router			/api/v1/tenants/{tenant_id}/roles [get]
func listRolesHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		tenantID := c.Param("tenant_id")
		if !SameAdminTenant(c, tenantID) {
			return
		}
		writeTenantRoles(c, deps, tenantID)
	}
}

// listOrgTenantRolesHandler is listRolesHandler from the organization: an
// owner granting access to any tenant (a member, an SSO binding) picks from
// that tenant's roles without working in it.
//
// @Summary		List a tenant's roles, from its organization
// @Description	Every system role plus `tenant_id`'s own custom roles, as GET /tenants/{tenant_id}/roles answers. Requires the `org_tenants:read` permission on `org_id`; works from any tenant of the organization, or none.
// @Tags			roles
// @Produce		json
// @Security		BearerAuth
// @Param			org_id		path	string	true	"Organization ID"
// @Param			tenant_id	path	string	true	"Tenant ID"
// @Success		200	{object}	object{data=[]RoleResponse}
// @Failure		403	{object}	ErrorEnvelope	"forbidden"
// @Failure		404	{object}	ErrorEnvelope	"not_found: `tenant_id` not found, or belongs to a different organization"
// @Failure		500	{object}	ErrorEnvelope	"internal_error"
// @Router			/api/v1/organizations/{org_id}/tenants/{tenant_id}/roles [get]
func listOrgTenantRolesHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		orgID := c.Param("org_id")
		if !RequireOrgPermission(c, orgID, rbac.PermissionOrgTenantsRead) {
			return
		}
		tenantID := c.Param("tenant_id")
		tenant, err := deps.Tenancy.GetTenant(c.Request.Context(), tenantID)
		if errors.Is(err, tenancy.ErrNotFound) || (err == nil && tenant.OrganizationID != orgID) {
			WriteError(c, http.StatusNotFound, CodeNotFound, "tenant not found")
			return
		}
		if err != nil {
			WriteInternalError(c, err, "tenant lookup")
			return
		}
		writeTenantRoles(c, deps, tenantID)
	}
}

// writeTenantRoles answers every system role plus tenantID's custom roles,
// each with its permissions and usage.
func writeTenantRoles(c *gin.Context, deps Deps, tenantID string) {
	ctx := c.Request.Context()
	roles, err := deps.RBAC.ListRoles(ctx, tenantID)
	if err != nil {
		WriteInternalError(c, err, "list roles")
		return
	}
	// One PermissionsForRole call per role: a tenant has five system
	// roles plus however many custom ones a person deliberately made.
	usage, err := deps.RBAC.RoleUsageCounts(ctx, tenantID)
	if err != nil {
		WriteInternalError(c, err, "list roles")
		return
	}
	out := make([]RoleResponse, len(roles))
	for i, role := range roles {
		perms, err := deps.RBAC.PermissionsForRole(ctx, role.ID)
		if err != nil {
			WriteInternalError(c, err, "list roles")
			return
		}
		out[i] = NewRoleResponse(role, perms).WithUsage(usage[role.ID])
	}
	c.JSON(http.StatusOK, gin.H{"data": out})
}

// @Summary		Get a tenant's role
// @Description	`role_id` may be a system role or one of `tenant_id`'s own custom roles. Requires the `roles:read` permission.
// @Tags			roles
// @Produce		json
// @Security		BearerAuth
// @Param			tenant_id	path	string	true	"Tenant ID"
// @Param			role_id		path	string	true	"Role ID"
// @Success		200	{object}	RoleResponse
// @Failure		404	{object}	ErrorEnvelope	"not_found: `role_id` doesn't exist, or belongs to another tenant"
// @Failure		500	{object}	ErrorEnvelope	"internal_error"
// @Router			/api/v1/tenants/{tenant_id}/roles/{role_id} [get]
func getRoleHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		tenantID := c.Param("tenant_id")
		if !SameAdminTenant(c, tenantID) {
			return
		}
		ctx := c.Request.Context()
		role, ok := ResolveOwnedRole(c, deps.RBAC, tenantID, c.Param("role_id"))
		if !ok {
			return
		}
		perms, err := deps.RBAC.PermissionsForRole(ctx, role.ID)
		if err != nil {
			WriteInternalError(c, err, "get role")
			return
		}
		usage, err := deps.RBAC.RoleUsageCounts(ctx, tenantID)
		if err != nil {
			WriteInternalError(c, err, "get role")
			return
		}
		c.JSON(http.StatusOK, NewRoleResponse(role, perms).WithUsage(usage[role.ID]))
	}
}
