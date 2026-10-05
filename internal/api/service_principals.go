package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/pagination"
	"github.com/kurra-dev/kurra/internal/rbac"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

const (
	maxServicePrincipalNameLen        = 100
	maxServicePrincipalDescriptionLen = 1000

	ceilingRoleMessage      = "role must be publisher, reader or a custom role holding only registry permissions"
	ceilingRoleFieldMessage = "must be publisher, reader or a custom role holding only registry permissions"
)

type createServicePrincipalRequest struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	// Role is the ceiling of every token of the principal: publisher,
	// reader, or a custom role holding only registry permissions.
	Role string `json:"role"`
} //@name CreateServicePrincipalRequest

// updateServicePrincipalRequest changes only the fields it carries.
type updateServicePrincipalRequest struct {
	Name        *string `json:"name,omitempty"`
	Description *string `json:"description,omitempty"`
	Role        *string `json:"role,omitempty"`
	Disabled    *bool   `json:"disabled,omitempty"`
} //@name UpdateServicePrincipalRequest

type createServicePrincipalTokenRequest struct {
	Name string `json:"name"`
	// Permissions the token holds: registry permissions only, each within
	// the principal's role and held by the caller.
	Permissions []string `json:"permissions"`
	// RegistryScope is "all" (every registry of the tenant, including later
	// ones) or "selected" (only registry_ids).
	RegistryScope auth.RegistryScope `json:"registry_scope"`
	RegistryIDs   []string           `json:"registry_ids,omitempty"`
	// ExpiresInDays and NeverExpires work as on POST /me/tokens.
	ExpiresInDays *float64 `json:"expires_in_days,omitempty"`
	NeverExpires  bool     `json:"never_expires,omitempty"`
} //@name CreateServicePrincipalTokenRequest

// servicePrincipalsOf writes a 501 and returns nil when no store is wired.
func servicePrincipalsOf(c *gin.Context, deps Deps) auth.ServicePrincipalStore {
	if deps.ServicePrincipals == nil {
		WriteError(c, http.StatusNotImplemented, CodeNotImplemented, "service principals are not available in this deployment")
		return nil
	}
	return deps.ServicePrincipals
}

// servicePrincipalIDParam returns the path's service principal id, or writes
// a 404 for one that cannot exist.
func servicePrincipalIDParam(c *gin.Context) (string, bool) {
	id := c.Param("service_principal_id")
	if !validUUID(id) {
		WriteError(c, http.StatusNotFound, CodeNotFound, "service principal not found")
		return "", false
	}
	return id, true
}

// writeServicePrincipalError answers a store error.
func writeServicePrincipalError(c *gin.Context, err error, what string) {
	switch {
	case errors.Is(err, tenancy.ErrNotFound):
		WriteError(c, http.StatusNotFound, CodeNotFound, "service principal not found")
	case errors.Is(err, auth.ErrServicePrincipalNameTaken):
		WriteError(c, http.StatusConflict, CodeConflict, "a service principal with this name already exists",
			FieldError{Field: "name", Message: "is already used by another service principal of this tenant"})
	case errors.Is(err, auth.ErrServicePrincipalDisabled):
		WriteError(c, http.StatusConflict, CodeConflict, "the service principal is disabled; enable it before minting a token")
	default:
		WriteInternalError(c, err, what)
	}
}

// validServicePrincipalName trims name and writes a 422 when it is empty or
// too long.
func validServicePrincipalName(c *gin.Context, name string) (string, bool) {
	name = strings.TrimSpace(name)
	if name == "" {
		WriteError(c, http.StatusUnprocessableEntity, CodeValidationError, "name is required",
			FieldError{Field: "name", Message: "is required"})
		return "", false
	}
	if utf8.RuneCountInString(name) > maxServicePrincipalNameLen {
		WriteError(c, http.StatusUnprocessableEntity, CodeValidationError, "name is too long",
			FieldError{Field: "name", Message: "must be at most " + strconv.Itoa(maxServicePrincipalNameLen) + " characters"})
		return "", false
	}
	return name, true
}

func validServicePrincipalDescription(c *gin.Context, description string) bool {
	if utf8.RuneCountInString(description) > maxServicePrincipalDescriptionLen {
		WriteError(c, http.StatusUnprocessableEntity, CodeValidationError, "description is too long",
			FieldError{Field: "description", Message: "must be at most " + strconv.Itoa(maxServicePrincipalDescriptionLen) + " characters"})
		return false
	}
	return true
}

// ceilingRoleAllowed reports whether role may bound a service principal: the
// publisher or reader system role, or a custom role whose every key is a
// registry permission. The member conveniences those two system roles carry
// (content reads, tokens:self) never reach a principal's token, which holds
// only registry permissions.
func ceilingRoleAllowed(ctx context.Context, store rbac.Store, role rbac.Role) (bool, error) {
	if role.IsSystem {
		return role.Name == string(tenancy.RolePublisher) || role.Name == string(tenancy.RoleReader), nil
	}
	perms, err := store.PermissionsForRole(ctx, role.ID)
	if err != nil {
		return false, err
	}
	if len(perms) == 0 {
		return false, nil
	}
	for k := range perms {
		if !rbac.IsRegistryScoped(k) {
			return false, nil
		}
	}
	return true, nil
}

// resolveCeilingRole resolves name to a role that may bound a service
// principal and that grants no registry permission the caller lacks, or
// writes the 422 or 403 and reports false.
func resolveCeilingRole(c *gin.Context, deps Deps, tenantID, name string) (rbac.Role, bool) {
	role, ok := resolveRoleForWrite(c, deps, tenantID, name)
	if !ok {
		return rbac.Role{}, false
	}
	ctx := c.Request.Context()
	allowed, err := ceilingRoleAllowed(ctx, deps.RBAC, role)
	if err != nil {
		WriteInternalError(c, err, "check service principal role")
		return rbac.Role{}, false
	}
	if !allowed {
		WriteError(c, http.StatusUnprocessableEntity, CodeValidationError, ceilingRoleMessage,
			FieldError{Field: "role", Message: ceilingRoleFieldMessage})
		return rbac.Role{}, false
	}
	// Only the role's registry permissions can reach the principal, so only
	// those must be the caller's own.
	missing, err := missingPermissions(ctx, deps, PrincipalFrom(c), role.ID)
	if err != nil {
		WriteInternalError(c, err, "permission check")
		return rbac.Role{}, false
	}
	var details []FieldError
	for _, k := range missing {
		if rbac.IsRegistryScoped(k) {
			details = append(details, FieldError{Field: "permissions", Message: k})
		}
	}
	if len(details) > 0 {
		WriteError(c, http.StatusForbidden, CodePermissionEscalation, escalationGrantMessage, details...)
		return rbac.Role{}, false
	}
	return role, true
}

func recordServicePrincipalEvent(c *gin.Context, deps Deps, action, tenantID, servicePrincipalID, detail string) {
	event := newAuditEvent(c, action)
	event.TenantID = tenantID
	event.Detail = detail
	event.Metadata["target_service_principal_id"] = servicePrincipalID
	recordAudit(c, deps, event)
}

// createServicePrincipalHandler creates a service principal.
//
// @Summary		Create a service principal
// @Description	Requires `service_principals:write`. A service principal is a tenant-owned machine
// @Description	identity: its tokens belong to it, not to a person, so they keep working when the
// @Description	member who created it leaves. `role` is the ceiling of every token it holds, checked
// @Description	at each request: `publisher`, `reader`, or a custom role holding only registry
// @Description	permissions (422 otherwise, including for admin, auditor and security_manager). The
// @Description	caller must hold every registry permission of the role (403 permission_escalation).
// @Description	`name` is unique within the tenant, ignoring case.
// @Tags			service-principals
// @Accept			json
// @Produce		json
// @Security		BearerAuth
// @Param			tenant_id	path	string							true	"Tenant ID"
// @Param			body		body	createServicePrincipalRequest	true	"Name, optional description and the ceiling role"
// @Success		201	{object}	auth.ServicePrincipal
// @Failure		400	{object}	ErrorEnvelope	"bad_request: malformed body"
// @Failure		403	{object}	ErrorEnvelope	"forbidden: no service_principals:write; permission_escalation: the role holds a registry permission the caller does not"
// @Failure		409	{object}	ErrorEnvelope	"conflict: the name is already used"
// @Failure		422	{object}	ErrorEnvelope	"validation_error: missing or too long name, too long description, or a role that cannot bound a service principal"
// @Failure		500	{object}	ErrorEnvelope	"internal_error"
// @Failure		501	{object}	ErrorEnvelope	"not_implemented"
// @Router			/api/v1/tenants/{tenant_id}/service-principals [post]
func createServicePrincipalHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		tenantID := c.Param("tenant_id")
		if !SameAdminTenant(c, tenantID) {
			return
		}
		store := servicePrincipalsOf(c, deps)
		if store == nil {
			return
		}
		var req createServicePrincipalRequest
		if err := c.ShouldBindJSON(&req); err != nil {
			WriteError(c, http.StatusBadRequest, CodeBadRequest, "invalid request body")
			return
		}
		name, ok := validServicePrincipalName(c, req.Name)
		if !ok || !validServicePrincipalDescription(c, req.Description) {
			return
		}
		role, ok := resolveCeilingRole(c, deps, tenantID, req.Role)
		if !ok {
			return
		}
		sp, err := store.CreateServicePrincipal(c.Request.Context(), tenantID, name, req.Description, role.ID, PrincipalFrom(c).UserID)
		if err != nil {
			writeServicePrincipalError(c, err, "create service principal")
			return
		}
		recordServicePrincipalEvent(c, deps, audit.ActionServicePrincipalCreate, tenantID, sp.ID,
			fmt.Sprintf("service_principal=%s name=%q role=%s", sp.ID, sp.Name, sp.Role))
		c.JSON(http.StatusCreated, sp)
	}
}

// listServicePrincipalsHandler lists a tenant's service principals.
//
// @Summary		List service principals
// @Description	Requires `service_principals:read`. Oldest first; deleted principals are not listed.
// @Tags			service-principals
// @Produce		json
// @Security		BearerAuth
// @Param			tenant_id	path	string	true	"Tenant ID"
// @Param			cursor		query	string	false	"Opaque pagination cursor from a prior response's meta.next_cursor"
// @Param			limit		query	int		false	"Page size (default 50, max 200)"
// @Success		200	{object}	object{data=[]auth.ServicePrincipal,meta=paginationMeta}
// @Failure		400	{object}	ErrorEnvelope	"bad_request: invalid cursor"
// @Failure		403	{object}	ErrorEnvelope	"forbidden"
// @Failure		500	{object}	ErrorEnvelope	"internal_error"
// @Failure		501	{object}	ErrorEnvelope	"not_implemented"
// @Router			/api/v1/tenants/{tenant_id}/service-principals [get]
func listServicePrincipalsHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		tenantID := c.Param("tenant_id")
		if !SameAdminTenant(c, tenantID) {
			return
		}
		store := servicePrincipalsOf(c, deps)
		if store == nil {
			return
		}
		limit, _ := strconv.Atoi(c.Query("limit"))
		page, err := store.ListServicePrincipals(c.Request.Context(), tenantID, auth.ServicePrincipalListFilter{Cursor: c.Query("cursor"), Limit: limit})
		if errors.Is(err, pagination.ErrInvalidCursor) {
			WriteError(c, http.StatusBadRequest, CodeBadRequest, "invalid cursor")
			return
		}
		if err != nil {
			WriteInternalError(c, err, "list service principals")
			return
		}
		records := page.Records
		if records == nil {
			records = []auth.ServicePrincipal{}
		}
		c.JSON(http.StatusOK, gin.H{
			"data": records,
			"meta": paginationMeta{NextCursor: page.NextCursor, HasMore: page.HasMore},
		})
	}
}

// getServicePrincipalHandler returns one service principal.
//
// @Summary		Get a service principal
// @Description	Requires `service_principals:read`.
// @Tags			service-principals
// @Produce		json
// @Security		BearerAuth
// @Param			tenant_id				path	string	true	"Tenant ID"
// @Param			service_principal_id	path	string	true	"Service principal ID"
// @Success		200	{object}	auth.ServicePrincipal
// @Failure		403	{object}	ErrorEnvelope	"forbidden"
// @Failure		404	{object}	ErrorEnvelope	"not_found"
// @Failure		500	{object}	ErrorEnvelope	"internal_error"
// @Failure		501	{object}	ErrorEnvelope	"not_implemented"
// @Router			/api/v1/tenants/{tenant_id}/service-principals/{service_principal_id} [get]
func getServicePrincipalHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		tenantID := c.Param("tenant_id")
		if !SameAdminTenant(c, tenantID) {
			return
		}
		store := servicePrincipalsOf(c, deps)
		if store == nil {
			return
		}
		id, ok := servicePrincipalIDParam(c)
		if !ok {
			return
		}
		sp, err := store.GetServicePrincipal(c.Request.Context(), tenantID, id)
		if err != nil {
			writeServicePrincipalError(c, err, "get service principal")
			return
		}
		c.JSON(http.StatusOK, sp)
	}
}

// updateServicePrincipalHandler changes a service principal.
//
// @Summary		Update a service principal
// @Description	Requires `service_principals:write`. Changes only the fields sent. A new `role`
// @Description	follows the same rules as on create and bounds the principal's existing tokens
// @Description	from their next request. `disabled: true` stops every token of the principal from
// @Description	authenticating until it is set back to false.
// @Tags			service-principals
// @Accept			json
// @Produce		json
// @Security		BearerAuth
// @Param			tenant_id				path	string							true	"Tenant ID"
// @Param			service_principal_id	path	string							true	"Service principal ID"
// @Param			body					body	updateServicePrincipalRequest	true	"Fields to change"
// @Success		200	{object}	auth.ServicePrincipal
// @Failure		400	{object}	ErrorEnvelope	"bad_request: malformed body"
// @Failure		403	{object}	ErrorEnvelope	"forbidden: no service_principals:write; permission_escalation: the role holds a registry permission the caller does not"
// @Failure		404	{object}	ErrorEnvelope	"not_found"
// @Failure		409	{object}	ErrorEnvelope	"conflict: the name is already used"
// @Failure		422	{object}	ErrorEnvelope	"validation_error: no field to change, bad name or description, or a role that cannot bound a service principal"
// @Failure		500	{object}	ErrorEnvelope	"internal_error"
// @Failure		501	{object}	ErrorEnvelope	"not_implemented"
// @Router			/api/v1/tenants/{tenant_id}/service-principals/{service_principal_id} [patch]
func updateServicePrincipalHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		tenantID := c.Param("tenant_id")
		if !SameAdminTenant(c, tenantID) {
			return
		}
		store := servicePrincipalsOf(c, deps)
		if store == nil {
			return
		}
		id, ok := servicePrincipalIDParam(c)
		if !ok {
			return
		}
		var req updateServicePrincipalRequest
		if err := c.ShouldBindJSON(&req); err != nil {
			WriteError(c, http.StatusBadRequest, CodeBadRequest, "invalid request body")
			return
		}
		if req.Name == nil && req.Description == nil && req.Role == nil && req.Disabled == nil {
			WriteError(c, http.StatusUnprocessableEntity, CodeValidationError, "at least one of name, description, role or disabled is required")
			return
		}
		ctx := c.Request.Context()
		if _, err := store.GetServicePrincipal(ctx, tenantID, id); err != nil {
			writeServicePrincipalError(c, err, "get service principal")
			return
		}

		update := auth.ServicePrincipalUpdate{Description: req.Description, Disabled: req.Disabled}
		var changes []string
		if req.Name != nil {
			name, ok := validServicePrincipalName(c, *req.Name)
			if !ok {
				return
			}
			update.Name = &name
			changes = append(changes, fmt.Sprintf("name=%q", name))
		}
		if req.Description != nil {
			if !validServicePrincipalDescription(c, *req.Description) {
				return
			}
			changes = append(changes, "description")
		}
		if req.Role != nil {
			role, ok := resolveCeilingRole(c, deps, tenantID, *req.Role)
			if !ok {
				return
			}
			update.RoleID = &role.ID
			changes = append(changes, "role="+role.Name)
		}
		if req.Disabled != nil {
			changes = append(changes, "disabled="+strconv.FormatBool(*req.Disabled))
		}

		sp, err := store.UpdateServicePrincipal(ctx, tenantID, id, update)
		if err != nil {
			writeServicePrincipalError(c, err, "update service principal")
			return
		}
		recordServicePrincipalEvent(c, deps, audit.ActionServicePrincipalUpdate, tenantID, sp.ID,
			"service_principal="+sp.ID+" "+strings.Join(changes, " "))
		c.JSON(http.StatusOK, sp)
	}
}

// deleteServicePrincipalHandler deletes a service principal and revokes its
// tokens.
//
// @Summary		Delete a service principal
// @Description	Requires `service_principals:write`. Revokes every token of the principal in the
// @Description	same transaction; the audit event records how many. Its name becomes free again.
// @Tags			service-principals
// @Produce		json
// @Security		BearerAuth
// @Param			tenant_id				path	string	true	"Tenant ID"
// @Param			service_principal_id	path	string	true	"Service principal ID"
// @Success		204	"no body"
// @Failure		403	{object}	ErrorEnvelope	"forbidden"
// @Failure		404	{object}	ErrorEnvelope	"not_found"
// @Failure		500	{object}	ErrorEnvelope	"internal_error"
// @Failure		501	{object}	ErrorEnvelope	"not_implemented"
// @Router			/api/v1/tenants/{tenant_id}/service-principals/{service_principal_id} [delete]
func deleteServicePrincipalHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		tenantID := c.Param("tenant_id")
		if !SameAdminTenant(c, tenantID) {
			return
		}
		store := servicePrincipalsOf(c, deps)
		if store == nil {
			return
		}
		id, ok := servicePrincipalIDParam(c)
		if !ok {
			return
		}
		revoked, err := store.DeleteServicePrincipal(c.Request.Context(), tenantID, id)
		if err != nil {
			writeServicePrincipalError(c, err, "delete service principal")
			return
		}
		recordServicePrincipalEvent(c, deps, audit.ActionServicePrincipalDelete, tenantID, id,
			fmt.Sprintf("service_principal=%s revoked_tokens=%d", id, revoked))
		c.AbortWithStatus(http.StatusNoContent)
	}
}

// requireServicePrincipalMint is RequireAdminPermission(service_principals:write)
// for the mint route, auditing the refusal like every other refused mint.
func requireServicePrincipalMint(c *gin.Context) {
	if !HasPermission(PrincipalFrom(c), rbac.PermissionServicePrincipalsWrite) {
		recordTokenCreateRefused(c, "service_principals_write_required", "service_principal="+c.Param("service_principal_id"))
		WriteError(c, http.StatusForbidden, CodeForbidden, "insufficient permission")
		return
	}
	c.Next()
}

// createServicePrincipalTokenHandler mints a token owned by a service
// principal.
//
// @Summary		Mint a service principal token
// @Description	Requires `service_principals:write`. The plaintext token is returned exactly once.
// @Description	`permissions` is required: registry permissions only, each held by the caller
// @Description	(403 permission_escalation otherwise) and granted by the principal's role (422
// @Description	otherwise). `registry_scope` is required: `all`, or `selected` with `registry_ids`.
// @Description	Lifetime works as on POST /api/v1/me/tokens. At every request the token is bounded
// @Description	by the principal's live role and stops working when the principal is disabled or
// @Description	deleted. It can never mint tokens, nor act on /me, organization or admin routes.
// @Description	Every refusal is audited as `token.create_refused`.
// @Tags			service-principals
// @Accept			json
// @Produce		json
// @Security		BearerAuth
// @Param			tenant_id				path	string								true	"Tenant ID"
// @Param			service_principal_id	path	string								true	"Service principal ID"
// @Param			body					body	createServicePrincipalTokenRequest	true	"Token name, permissions, registry scope and lifetime"
// @Success		201	{object}	auth.Token
// @Failure		400	{object}	ErrorEnvelope	"bad_request: malformed body"
// @Failure		403	{object}	ErrorEnvelope	"forbidden: no service_principals:write; permission_escalation: a permission or registry the caller does not hold"
// @Failure		404	{object}	ErrorEnvelope	"not_found"
// @Failure		409	{object}	ErrorEnvelope	"conflict: the service principal is disabled"
// @Failure		422	{object}	ErrorEnvelope	"validation_error: missing name, permissions or registry_scope; a permission that is not a registry permission or that the principal's role does not grant; unknown registry; invalid lifetime"
// @Failure		500	{object}	ErrorEnvelope	"internal_error"
// @Failure		501	{object}	ErrorEnvelope	"not_implemented"
// @Router			/api/v1/tenants/{tenant_id}/service-principals/{service_principal_id}/tokens [post]
func createServicePrincipalTokenHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		tenantID := c.Param("tenant_id")
		if !SameAdminTenant(c, tenantID) {
			return
		}
		store := servicePrincipalsOf(c, deps)
		if store == nil {
			return
		}
		id, ok := servicePrincipalIDParam(c)
		if !ok {
			return
		}
		about := "service_principal=" + id
		refused := func(reason, detail string) {
			recordTokenCreateRefused(c, reason, strings.TrimSpace(about+" "+detail))
		}

		var req createServicePrincipalTokenRequest
		if err := c.ShouldBindJSON(&req); err != nil {
			refused("invalid_request", "")
			WriteError(c, http.StatusBadRequest, CodeBadRequest, "invalid request body")
			return
		}
		ctx := c.Request.Context()
		sp, err := store.GetServicePrincipal(ctx, tenantID, id)
		if err != nil {
			if errors.Is(err, tenancy.ErrNotFound) {
				refused("not_found", "")
			}
			writeServicePrincipalError(c, err, "get service principal")
			return
		}
		if sp.Disabled {
			refused("service_principal_disabled", "")
			writeServicePrincipalError(c, auth.ErrServicePrincipalDisabled, "")
			return
		}
		if fe := servicePrincipalTokenShape(req); fe != nil {
			refused("invalid_request", "field="+fe.Field)
			WriteError(c, http.StatusUnprocessableEntity, CodeValidationError, fe.Field+" "+fe.Message, *fe)
			return
		}
		var notRegistry []FieldError
		for _, k := range dedupeSorted(req.Permissions) {
			if !rbac.IsRegistryScoped(k) {
				notRegistry = append(notRegistry, FieldError{Field: "permissions", Message: k + " is not a registry permission"})
			}
		}
		if len(notRegistry) > 0 {
			refused("not_registry_permission", "")
			WriteError(c, http.StatusUnprocessableEntity, CodeValidationError, "a service principal token can only hold registry permissions", notRegistry...)
			return
		}

		scope, ok := tokenScopeFromRequest(c, deps, tenantID, req.Permissions, req.RegistryIDs)
		if !ok {
			// Escalation refusals are recorded inside; record the rest.
			if c.Writer.Status() == http.StatusUnprocessableEntity {
				refused("invalid_scope", "")
			}
			return
		}
		if scope.RegistryScope != req.RegistryScope {
			refused("registry_not_held", "registry_scope="+string(req.RegistryScope))
			WriteError(c, http.StatusForbidden, CodePermissionEscalation, "you cannot grant a token a registry you cannot use yourself",
				FieldError{Field: "registry_scope", Message: string(req.RegistryScope)})
			return
		}

		if deps.RBAC == nil {
			WriteInternalError(c, errors.New("no rbac store"), "service principal role permissions")
			return
		}
		ceiling, err := deps.RBAC.PermissionsForRole(ctx, sp.RoleID)
		if err != nil {
			WriteInternalError(c, err, "service principal role permissions")
			return
		}
		var outside []FieldError
		for _, k := range scope.Permissions {
			if _, ok := ceiling[k]; !ok {
				outside = append(outside, FieldError{Field: "permissions", Message: k + " is not granted by the service principal's role"})
			}
		}
		if len(outside) > 0 {
			refused("outside_role", "")
			WriteError(c, http.StatusUnprocessableEntity, CodeValidationError, "the service principal's role does not grant every requested permission", outside...)
			return
		}

		life, ok := lifetimeFromRequest(c, req.ExpiresInDays, req.NeverExpires)
		if !ok {
			refused("invalid_lifetime", "")
			return
		}
		lifetime, err := resolveTokenLifetime(ctx, deps, tenantID, life)
		if writeLifetimeError(c, err) {
			refused("lifetime_above_ceiling", "")
			return
		}
		if err != nil {
			WriteInternalError(c, err, "token lifetime")
			return
		}
		var expiresAt *time.Time
		if lifetime != 0 {
			t := time.Now().Add(lifetime)
			expiresAt = &t
		}

		token, err := store.CreateServicePrincipalToken(ctx, tenantID, id, strings.TrimSpace(req.Name), expiresAt, scope)
		if err != nil {
			if errors.Is(err, tenancy.ErrNotFound) || errors.Is(err, auth.ErrServicePrincipalDisabled) {
				refused("service_principal_unavailable", "")
			}
			writeServicePrincipalError(c, err, "create service principal token")
			return
		}

		event := newAuditEvent(c, audit.ActionTokenCreate)
		event.TenantID = tenantID
		event.Detail = fmt.Sprintf("name=%q %s permissions=%s registries=%s", token.Name, about, strings.Join(scope.Permissions, ","), registriesForAudit(scope))
		if token.ExpiresAt != nil {
			event.Detail += " expires_at=" + token.ExpiresAt.UTC().Format(time.RFC3339)
		}
		event.Metadata["target_service_principal_id"] = id
		event.Metadata["token_id"] = token.ID
		recordAudit(c, deps, event)

		// token.Plaintext is only ever returned here, once.
		c.JSON(http.StatusCreated, token)
	}
}

// servicePrincipalTokenShape checks the fields of a mint request that need no
// lookup, returning the first one at fault.
func servicePrincipalTokenShape(req createServicePrincipalTokenRequest) *FieldError {
	name := strings.TrimSpace(req.Name)
	switch {
	case name == "":
		return &FieldError{Field: "name", Message: "is required"}
	case name == auth.BootstrapTokenName:
		return &FieldError{Field: "name", Message: "is reserved"}
	case len(dedupeSorted(req.Permissions)) == 0:
		return &FieldError{Field: "permissions", Message: "at least one permission is required"}
	}
	switch req.RegistryScope {
	case auth.RegistryScopeAll:
		if len(dedupeSorted(req.RegistryIDs)) > 0 {
			return &FieldError{Field: "registry_ids", Message: "must be empty when registry_scope is all"}
		}
	case auth.RegistryScopeSelected:
		if len(dedupeSorted(req.RegistryIDs)) == 0 {
			return &FieldError{Field: "registry_ids", Message: "at least one registry is required when registry_scope is selected"}
		}
	default:
		return &FieldError{Field: "registry_scope", Message: "must be all or selected"}
	}
	return nil
}

// listServicePrincipalTokensHandler lists a service principal's live tokens.
//
// @Summary		List a service principal's tokens
// @Description	Requires `service_principals:read`. Live (unrevoked, unexpired) tokens only; plaintext
// @Description	is never included.
// @Tags			service-principals
// @Produce		json
// @Security		BearerAuth
// @Param			tenant_id				path	string	true	"Tenant ID"
// @Param			service_principal_id	path	string	true	"Service principal ID"
// @Param			cursor					query	string	false	"Opaque pagination cursor from a prior response's meta.next_cursor"
// @Param			limit					query	int		false	"Page size (default 50, max 200)"
// @Success		200	{object}	object{data=[]auth.Token,meta=paginationMeta}
// @Failure		400	{object}	ErrorEnvelope	"bad_request: invalid cursor"
// @Failure		403	{object}	ErrorEnvelope	"forbidden"
// @Failure		404	{object}	ErrorEnvelope	"not_found"
// @Failure		500	{object}	ErrorEnvelope	"internal_error"
// @Failure		501	{object}	ErrorEnvelope	"not_implemented"
// @Router			/api/v1/tenants/{tenant_id}/service-principals/{service_principal_id}/tokens [get]
func listServicePrincipalTokensHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		tenantID := c.Param("tenant_id")
		if !SameAdminTenant(c, tenantID) {
			return
		}
		store := servicePrincipalsOf(c, deps)
		if store == nil {
			return
		}
		id, ok := servicePrincipalIDParam(c)
		if !ok {
			return
		}
		ctx := c.Request.Context()
		if _, err := store.GetServicePrincipal(ctx, tenantID, id); err != nil {
			writeServicePrincipalError(c, err, "get service principal")
			return
		}
		limit, _ := strconv.Atoi(c.Query("limit"))
		page, err := deps.Tokens.ListTokens(ctx, tenantID, auth.TokenListFilter{Cursor: c.Query("cursor"), Limit: limit, ServicePrincipalID: id})
		if errors.Is(err, pagination.ErrInvalidCursor) {
			WriteError(c, http.StatusBadRequest, CodeBadRequest, "invalid cursor")
			return
		}
		if err != nil {
			WriteInternalError(c, err, "list service principal tokens")
			return
		}
		records := page.Records
		if records == nil {
			records = []auth.Token{}
		}
		c.JSON(http.StatusOK, gin.H{
			"data": records,
			"meta": paginationMeta{NextCursor: page.NextCursor, HasMore: page.HasMore},
		})
	}
}

// revokeServicePrincipalTokenHandler revokes one of a service principal's
// tokens.
//
// @Summary		Revoke a service principal token
// @Description	Requires `service_principals:write`. 404 for a token that is not the principal's.
// @Tags			service-principals
// @Produce		json
// @Security		BearerAuth
// @Param			tenant_id				path	string	true	"Tenant ID"
// @Param			service_principal_id	path	string	true	"Service principal ID"
// @Param			token_id				path	string	true	"Token ID"
// @Success		204	"no body"
// @Failure		403	{object}	ErrorEnvelope	"forbidden"
// @Failure		404	{object}	ErrorEnvelope	"not_found"
// @Failure		500	{object}	ErrorEnvelope	"internal_error"
// @Failure		501	{object}	ErrorEnvelope	"not_implemented"
// @Router			/api/v1/tenants/{tenant_id}/service-principals/{service_principal_id}/tokens/{token_id} [delete]
func revokeServicePrincipalTokenHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		tenantID := c.Param("tenant_id")
		if !SameAdminTenant(c, tenantID) {
			return
		}
		store := servicePrincipalsOf(c, deps)
		if store == nil {
			return
		}
		id, ok := servicePrincipalIDParam(c)
		if !ok {
			return
		}
		tokenID := c.Param("token_id")
		if !validUUID(tokenID) {
			WriteError(c, http.StatusNotFound, CodeNotFound, "token not found")
			return
		}
		if err := store.RevokeServicePrincipalToken(c.Request.Context(), tenantID, id, tokenID); err != nil {
			if errors.Is(err, tenancy.ErrNotFound) {
				WriteError(c, http.StatusNotFound, CodeNotFound, "token not found")
				return
			}
			WriteInternalError(c, err, "revoke service principal token")
			return
		}
		event := newAuditEvent(c, audit.ActionTokenRevoke)
		event.TenantID = tenantID
		event.Detail = "token_id=" + tokenID + " service_principal=" + id
		event.Metadata["target_service_principal_id"] = id
		recordAudit(c, deps, event)
		c.AbortWithStatus(http.StatusNoContent)
	}
}
