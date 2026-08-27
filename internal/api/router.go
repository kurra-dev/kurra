// Package api wires HTTP routes to the underlying registry, cache, auth,
// tenancy, and usage layers. Ecosystem routes mimic each upstream
// registry's own URL scheme (see npm.go / pypi.go / nuget.go) so existing
// package-manager tooling needs only a registry-URL config change.
package api

import (
	"net/http"

	"github.com/therealgambo/cachegate/internal/auth"
	"github.com/therealgambo/cachegate/internal/cache"
	"github.com/therealgambo/cachegate/internal/registry"
	"github.com/therealgambo/cachegate/internal/tenancy"
	"github.com/therealgambo/cachegate/internal/usage"
)

// Deps holds every dependency the API layer routes requests to.
type Deps struct {
	Registry *registry.Manager
	Gateway  *cache.Gateway
	Tokens   auth.TokenStore
	Tenancy  tenancy.Store
	Usage    usage.Store
}

// NewRouter builds the top-level HTTP handler for the cachegate API.
func NewRouter(deps Deps) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", handleHealth)

	// Ecosystem routes — every one requires a valid bearer token; the
	// ecosystem fetch path is gated purely by token validity, not by role
	// (see rbac.go).
	mux.HandleFunc("GET /npm/{pkg...}", withAuth(deps.Tokens, npmHandler(deps)))
	mux.HandleFunc("GET /pypi/simple/{name}/", withAuth(deps.Tokens, pypiSimpleHandler(deps)))
	mux.HandleFunc("GET /pypi/files/{name}/{path...}", withAuth(deps.Tokens, pypiFileHandler(deps)))
	mux.HandleFunc("GET /nuget/v3/index.json", withAuth(deps.Tokens, nugetIndexHandler))
	mux.HandleFunc("GET /nuget/v3-flatcontainer/{id}/index.json", withAuth(deps.Tokens, nugetVersionsHandler))
	mux.HandleFunc("GET /nuget/v3-flatcontainer/{id}/{version}/{filename}", withAuth(deps.Tokens, nugetPackageHandler(deps)))

	// Admin API — RBAC-checked (admin role required for every mutation;
	// read_only is enough to view usage).
	mux.HandleFunc("POST /api/v1/tenants/{tenantID}/projects", withAuth(deps.Tokens, requireRole(tenancy.RoleAdmin, createProjectHandler(deps))))
	mux.HandleFunc("POST /api/v1/tenants/{tenantID}/tokens", withAuth(deps.Tokens, requireRole(tenancy.RoleAdmin, createTokenHandler(deps))))
	mux.HandleFunc("DELETE /api/v1/tenants/{tenantID}/tokens/{tokenID}", withAuth(deps.Tokens, requireRole(tenancy.RoleAdmin, revokeTokenHandler(deps))))
	mux.HandleFunc("GET /api/v1/tenants/{tenantID}/usage", withAuth(deps.Tokens, requireRole(tenancy.RoleReadOnly, tenantUsageHandler(deps))))

	return mux
}
