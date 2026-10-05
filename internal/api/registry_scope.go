package api

import (
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/rbac"
)

const registryScopeDenied = "this token is not allowed to use this registry"

// mayUseRegistry reports whether p may act on the registry with registryID.
// An unscoped principal (a session, or a token for every registry) may; a
// token limited to chosen registries may only on those. An unrecognised scope
// fails closed.
func mayUseRegistry(p auth.Principal, registryID string) bool {
	switch p.RegistryScope {
	case "", auth.RegistryScopeAll:
		return true
	case auth.RegistryScopeSelected:
		_, ok := p.RegistryIDs[registryID]
		return ok
	}
	return false
}

// onlyRegistryScoped drops the permissions that are not tied to one
// registry from the set of a token limited to chosen registries, so a
// tenant-wide permission can never ride along on a registry-limited token.
func onlyRegistryScoped(perms map[string]struct{}) map[string]struct{} {
	out := make(map[string]struct{}, len(perms))
	for p := range perms {
		if rbac.IsRegistryScoped(p) {
			out[p] = struct{}{}
		}
	}
	return out
}

// registryScopeGuard refuses an admin API request that names a registry
// (/tenants/:tenant_id/registries/:registry_id/...) the token may not use.
// Every admin route that acts on one registry has that path shape.
func registryScopeGuard(c *gin.Context) {
	if id := c.Param("registry_id"); id != "" && !mayUseRegistry(PrincipalFrom(c), id) {
		recordRegistryDenied(c, id)
		WriteError(c, http.StatusForbidden, CodeForbidden, registryScopeDenied)
		return
	}
	c.Next()
}

// ociRegistryAccess is registryScopeGuard for a registry host's OCI routes.
func ociRegistryAccess(c *gin.Context) {
	if id := RegistryFrom(c).ID; !mayUseRegistry(PrincipalFrom(c), id) {
		recordRegistryDenied(c, id)
		ociError(c, http.StatusForbidden, "DENIED", registryScopeDenied)
	}
}

// terraformRegistryAccess is registryScopeGuard for a registry host's
// Terraform routes. Archive downloads authenticate by a signed URL that only
// these routes issue, so they need no check of their own.
func terraformRegistryAccess(c *gin.Context) {
	if id := RegistryFrom(c).ID; !mayUseRegistry(PrincipalFrom(c), id) {
		recordRegistryDenied(c, id)
		terraformError(c, http.StatusForbidden, registryScopeDenied)
	}
}
