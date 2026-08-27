// Package api is the HTTP layer: routing, auth, and ecosystem/admin
// handlers. See the architecture doc.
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

	// Ecosystem routes — each ecosystem owns its own auth wrapper (see
	// auth_middleware.go), scoped to the scheme its real tooling sends.
	mux.HandleFunc("GET /npm/{pkg...}", withNpmAuth(deps.Tokens, npmHandler(deps)))
	mux.HandleFunc("GET /pypi/simple/{name}/", withPypiAuth(deps.Tokens, pypiSimpleHandler(deps)))
	mux.HandleFunc("GET /pypi/files/{name}/{path...}", withPypiAuth(deps.Tokens, pypiFileHandler(deps)))
	mux.HandleFunc("GET /nuget/v3/index.json", withNugetAuth(deps.Tokens, nugetIndexHandler))
	mux.HandleFunc("GET /nuget/v3-flatcontainer/{id}/index.json", withNugetAuth(deps.Tokens, nugetVersionsHandler))
	mux.HandleFunc("GET /nuget/v3-flatcontainer/{id}/{version}/{filename}", withNugetAuth(deps.Tokens, nugetPackageHandler(deps)))

	// Go modules — see gomod.go's doc comment.
	mux.HandleFunc("GET /go/{module...}", withGoAuth(deps.Tokens, goModHandler(deps)))

	// Cargo (Rust) — see cargo.go.
	mux.HandleFunc("GET /cargo/config.json", withCargoAuth(deps.Tokens, cargoConfigHandler))
	mux.HandleFunc("GET /cargo/api/v1/crates/{crate}/{version}/download", withCargoAuth(deps.Tokens, cargoDownloadHandler(deps)))
	mux.HandleFunc("GET /cargo/{path...}", withCargoAuth(deps.Tokens, cargoIndexHandler))

	// Maven — see maven.go.
	mux.HandleFunc("GET /maven/{path...}", withMavenAuth(deps.Tokens, mavenHandler(deps)))

	// Docker/OCI + Helm (shared OCI distribution-spec implementation) — see
	// oci.go's doc comment, including its auth-scope and real-client-
	// reachability caveats.
	mux.HandleFunc("GET /oci/docker/{registry}/v2/{path...}", withOCIAuth(deps.Tokens, ociDockerHandler(deps)))
	mux.HandleFunc("GET /oci/helm/{registry}/v2/{path...}", withOCIAuth(deps.Tokens, ociHelmHandler(deps)))

	// Terraform (providers + modules) — see terraform.go's doc comment.
	mux.HandleFunc("GET /.well-known/terraform.json", terraformDiscoveryHandler)
	mux.HandleFunc("GET /terraform/providers/v1/{namespace}/{type}/versions", withTerraformAuth(deps.Tokens, terraformProviderVersionsHandler))
	mux.HandleFunc("GET /terraform/providers/v1/{namespace}/{type}/{version}/download/{os}/{arch}", withTerraformAuth(deps.Tokens, terraformProviderDownloadMetaHandler))
	mux.HandleFunc("GET /terraform/providers/v1/archive/{namespace}/{type}/{version}/{os}/{arch}/{enc}", withTerraformAuth(deps.Tokens, terraformProviderArchiveHandler(deps)))
	mux.HandleFunc("GET /terraform/modules/v1/{namespace}/{name}/{system}/versions", withTerraformAuth(deps.Tokens, terraformModuleVersionsHandler))
	mux.HandleFunc("GET /terraform/modules/v1/{namespace}/{name}/{system}/{version}/download", withTerraformAuth(deps.Tokens, terraformModuleDownloadMetaHandler))
	mux.HandleFunc("GET /terraform/modules/v1/archive/{namespace}/{name}/{system}/{version}/{enc}", withTerraformAuth(deps.Tokens, terraformModuleArchiveHandler(deps)))

	// Admin API — RBAC-checked, bearer-only (not an ecosystem convention).
	mux.HandleFunc("POST /api/v1/tenants/{tenantID}/projects", withAdminAuth(deps.Tokens, requireRole(tenancy.RoleAdmin, createProjectHandler(deps))))
	mux.HandleFunc("POST /api/v1/tenants/{tenantID}/tokens", withAdminAuth(deps.Tokens, requireRole(tenancy.RoleAdmin, createTokenHandler(deps))))
	mux.HandleFunc("DELETE /api/v1/tenants/{tenantID}/tokens/{tokenID}", withAdminAuth(deps.Tokens, requireRole(tenancy.RoleAdmin, revokeTokenHandler(deps))))
	mux.HandleFunc("GET /api/v1/tenants/{tenantID}/usage", withAdminAuth(deps.Tokens, requireRole(tenancy.RoleReadOnly, tenantUsageHandler(deps))))

	return mux
}
