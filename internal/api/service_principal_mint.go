package api

import (
	"context"
	"errors"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/rbac"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

// Reasons MintServicePrincipalToken refuses, as recorded in audit events.
const (
	SPRefusalNotFound      = "service_principal_not_found"
	SPRefusalDisabled      = "service_principal_disabled"
	SPRefusalNotRegistry   = "not_registry_permission"
	SPRefusalOutsideRole   = "outside_role"
	SPRefusalNoRegistries  = "no_registries"
	SPRefusalNoPermissions = "no_permissions"
)

// ServicePrincipalMintRefusal is why MintServicePrincipalToken minted nothing.
type ServicePrincipalMintRefusal struct {
	Reason string
	// Permissions are the requested keys at fault, when the reason concerns
	// them.
	Permissions []string
}

func (r *ServicePrincipalMintRefusal) Error() string {
	if len(r.Permissions) == 0 {
		return "service principal token refused: " + r.Reason
	}
	return "service principal token refused: " + r.Reason + " (" + strings.Join(r.Permissions, ",") + ")"
}

// MintServicePrincipalToken mints a token owned by a service principal,
// holding exactly scope, for a live and enabled principal whose current role
// grants every permission of scope, all of them registry permissions. It does
// not judge who asks: callers check that themselves. A refusal is a
// *ServicePrincipalMintRefusal; any other error is internal. The returned
// principal is the one the token was checked against.
func MintServicePrincipalToken(ctx context.Context, deps Deps, tenantID, servicePrincipalID, name string, expiresAt *time.Time, scope auth.TokenScope) (auth.Token, auth.ServicePrincipal, error) {
	if deps.ServicePrincipals == nil || deps.RBAC == nil {
		return auth.Token{}, auth.ServicePrincipal{}, errors.New("api: service principal minting needs the service principal and rbac stores")
	}
	refused := func(reason string, keys ...string) error {
		return &ServicePrincipalMintRefusal{Reason: reason, Permissions: keys}
	}
	sp, err := deps.ServicePrincipals.GetServicePrincipal(ctx, tenantID, servicePrincipalID)
	if errors.Is(err, tenancy.ErrNotFound) {
		return auth.Token{}, auth.ServicePrincipal{}, refused(SPRefusalNotFound)
	}
	if err != nil {
		return auth.Token{}, auth.ServicePrincipal{}, err
	}
	if sp.Disabled {
		return auth.Token{}, sp, refused(SPRefusalDisabled)
	}
	if len(scope.Permissions) == 0 {
		return auth.Token{}, sp, refused(SPRefusalNoPermissions)
	}
	if scope.RegistryScope == auth.RegistryScopeSelected && len(scope.RegistryIDs) == 0 {
		return auth.Token{}, sp, refused(SPRefusalNoRegistries)
	}
	var notRegistry []string
	for _, k := range scope.Permissions {
		if !rbac.IsRegistryScoped(k) {
			notRegistry = append(notRegistry, k)
		}
	}
	if len(notRegistry) > 0 {
		return auth.Token{}, sp, refused(SPRefusalNotRegistry, notRegistry...)
	}
	outside, err := outsideServicePrincipalRole(ctx, deps, sp, scope.Permissions)
	if err != nil {
		return auth.Token{}, sp, err
	}
	if len(outside) > 0 {
		return auth.Token{}, sp, refused(SPRefusalOutsideRole, outside...)
	}

	token, err := deps.ServicePrincipals.CreateServicePrincipalToken(ctx, tenantID, servicePrincipalID, name, expiresAt, scope)
	switch {
	case errors.Is(err, tenancy.ErrNotFound):
		return auth.Token{}, sp, refused(SPRefusalNotFound)
	case errors.Is(err, auth.ErrServicePrincipalDisabled):
		return auth.Token{}, sp, refused(SPRefusalDisabled)
	case err != nil:
		return auth.Token{}, sp, err
	}
	return token, sp, nil
}

// outsideServicePrincipalRole returns the keys sp's current role does not
// grant, sorted.
func outsideServicePrincipalRole(ctx context.Context, deps Deps, sp auth.ServicePrincipal, keys []string) ([]string, error) {
	ceiling, err := deps.RBAC.PermissionsForRole(ctx, sp.RoleID)
	if err != nil {
		return nil, err
	}
	var outside []string
	for _, k := range keys {
		if _, ok := ceiling[k]; !ok {
			outside = append(outside, k)
		}
	}
	sort.Strings(outside)
	return outside, nil
}

// ServicePrincipalScope validates a permission subset and registry scope that
// the calling principal grants to tokens of sp, whether minted now or later
// by a rule such as a workload-identity trust policy. Each permission must be
// a registry permission, held by the caller and granted by sp's current role;
// registryScope must be all, or selected with registryIDs of sp's tenant that
// the caller may use. Otherwise it writes the response, records the refusal
// through refuse and reports false.
func ServicePrincipalScope(c *gin.Context, deps Deps, sp auth.ServicePrincipal, permissions []string, registryScope auth.RegistryScope, registryIDs []string, refuse func(reason string, meta map[string]any)) (auth.TokenScope, bool) {
	if fe := registryScopeShape(permissions, registryScope, registryIDs); fe != nil {
		refuse("invalid_request", map[string]any{"field": fe.Field})
		WriteError(c, http.StatusUnprocessableEntity, CodeValidationError, fe.Field+" "+fe.Message, *fe)
		return auth.TokenScope{}, false
	}
	var notRegistry []FieldError
	for _, k := range dedupeSorted(permissions) {
		if !rbac.IsRegistryScoped(k) {
			notRegistry = append(notRegistry, FieldError{Field: "permissions", Message: k + " is not a registry permission"})
		}
	}
	if len(notRegistry) > 0 {
		refuse(SPRefusalNotRegistry, nil)
		WriteError(c, http.StatusUnprocessableEntity, CodeValidationError, "a service principal token can only hold registry permissions", notRegistry...)
		return auth.TokenScope{}, false
	}

	scope, ok := tokenScopeFromRequestWith(c, deps, sp.TenantID, permissions, registryIDs, refuse)
	if !ok {
		// Escalation refusals are recorded inside; record the rest.
		if c.Writer.Status() == http.StatusUnprocessableEntity {
			refuse("invalid_scope", nil)
		}
		return auth.TokenScope{}, false
	}
	if scope.RegistryScope != registryScope {
		refuse("registry_not_held", map[string]any{"registry_scope": string(registryScope)})
		WriteError(c, http.StatusForbidden, CodePermissionEscalation, "you cannot grant a token a registry you cannot use yourself",
			FieldError{Field: "registry_scope", Message: string(registryScope)})
		return auth.TokenScope{}, false
	}

	if deps.RBAC == nil {
		WriteInternalError(c, errors.New("no rbac store"), "service principal role permissions")
		return auth.TokenScope{}, false
	}
	outside, err := outsideServicePrincipalRole(c.Request.Context(), deps, sp, scope.Permissions)
	if err != nil {
		WriteInternalError(c, err, "service principal role permissions")
		return auth.TokenScope{}, false
	}
	if len(outside) > 0 {
		details := make([]FieldError, len(outside))
		for i, k := range outside {
			details[i] = FieldError{Field: "permissions", Message: k + " is not granted by the service principal's role"}
		}
		refuse(SPRefusalOutsideRole, map[string]any{"permissions": outside})
		WriteError(c, http.StatusUnprocessableEntity, CodeValidationError, "the service principal's role does not grant every requested permission", details...)
		return auth.TokenScope{}, false
	}
	return scope, true
}

// registryScopeShape checks the permissions and registry scope fields of a
// request without any lookup, returning the first one at fault.
func registryScopeShape(permissions []string, registryScope auth.RegistryScope, registryIDs []string) *FieldError {
	if len(dedupeSorted(permissions)) == 0 {
		return &FieldError{Field: "permissions", Message: "at least one permission is required"}
	}
	switch registryScope {
	case auth.RegistryScopeAll:
		if len(dedupeSorted(registryIDs)) > 0 {
			return &FieldError{Field: "registry_ids", Message: "must be empty when registry_scope is all"}
		}
	case auth.RegistryScopeSelected:
		if len(dedupeSorted(registryIDs)) == 0 {
			return &FieldError{Field: "registry_ids", Message: "at least one registry is required when registry_scope is selected"}
		}
	default:
		return &FieldError{Field: "registry_scope", Message: "must be all or selected"}
	}
	return nil
}
