package api

import (
	"errors"
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/rbac"
	"github.com/kurra-dev/kurra/internal/registries"
)

// registryContextKey is the gin.Context key the resolved registry is stored
// under, next to its place in the request context.
const registryContextKey = "registry"

// RegistryFrom returns the registry ResolveRegistry attached to c.
func RegistryFrom(c *gin.Context) registries.Registry {
	return c.MustGet(registryContextKey).(registries.Registry)
}

// registryReadPermissions are the ecosystems whose pulls have a permission of
// their own. Every other ecosystem's reads need only a valid token.
var registryReadPermissions = map[string]rbac.Permission{
	registries.Docker: rbac.PermissionOCIPull,
	registries.Helm:   rbac.PermissionHelmRead,
}

// registryWritePermissions are the publish permissions the ecosystem routes
// already enforce.
var registryWritePermissions = map[string]rbac.Permission{
	registries.NPM:       rbac.PermissionNPMPublish,
	registries.PyPI:      rbac.PermissionPyPIPublish,
	registries.Maven:     rbac.PermissionMavenPublish,
	registries.NuGet:     rbac.PermissionNuGetPublish,
	registries.Cargo:     rbac.PermissionCargoPublish,
	registries.RubyGems:  rbac.PermissionRubyGemsPublish,
	registries.Go:        rbac.PermissionGoModulesWrite,
	registries.Terraform: rbac.PermissionTerraformModulesWrite,
	registries.Composer:  rbac.PermissionComposerPackagesWrite,
	registries.RPM:       rbac.PermissionRPMPackagesWrite,
	registries.Docker:    rbac.PermissionOCIPush,
	registries.Helm:      rbac.PermissionHelmPush,
}

// RegistryPermission is the permission a request of method needs on a
// registry of ecosystem: the read permission for GET, HEAD and OPTIONS, the
// write permission otherwise. Empty means the ecosystem has none for that
// kind of request and a valid token suffices.
func RegistryPermission(ecosystem, method string) rbac.Permission {
	switch method {
	case http.MethodGet, http.MethodHead, http.MethodOptions:
		return registryReadPermissions[ecosystem]
	}
	return registryWritePermissions[ecosystem]
}

// RegistryNotFound answers 404 for an unknown or removed registry. Removed
// registries look the same as unknown ones.
func RegistryNotFound(c *gin.Context) {
	WriteError(c, http.StatusNotFound, CodeNotFound, "registry not found")
}

// ResolveRegistry is middleware for path-addressed registry routes such as
// /<ecosystem>/:slug/... . It must run after the ecosystem's auth middleware.
// It resolves the slug (route parameter slugParam) among the authenticated
// principal's tenant's registries of ecosystem, checks the principal holds the
// permission the ecosystem needs for the request method, and attaches the
// registry for handlers (RegistryFrom, registries.FromContext). An unknown or
// removed slug is a 404 and a missing permission a 403, both in the shared
// error envelope.
func ResolveRegistry(resolver *registries.Resolver, ecosystem, slugParam string) gin.HandlerFunc {
	return func(c *gin.Context) {
		v, ok := c.Get(principalContextKey)
		if !ok {
			WriteError(c, http.StatusUnauthorized, CodeUnauthorized, "authentication required")
			return
		}
		principal := v.(auth.Principal)

		reg, err := resolver.ResolvePath(c.Request.Context(), principal.TenantID, ecosystem, c.Param(slugParam))
		switch {
		case errors.Is(err, registries.ErrNotFound), errors.Is(err, registries.ErrRemoved):
			RegistryNotFound(c)
			return
		case err != nil:
			WriteInternalError(c, err, "resolve registry")
			return
		}
		if perm := RegistryPermission(ecosystem, c.Request.Method); perm != "" && !HasPermission(principal, perm) {
			WriteError(c, http.StatusForbidden, CodeForbidden, "insufficient permission")
			return
		}

		c.Set(registryContextKey, reg)
		c.Request = c.Request.WithContext(registries.NewContext(c.Request.Context(), reg))
		c.Next()
	}
}
