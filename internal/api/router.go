// Package api is the HTTP layer: routing, auth, and ecosystem/admin
// handlers. See the architecture doc.
package api

import (
	"net/http"

	"github.com/therealgambo/cachegate/internal/auth"
	"github.com/therealgambo/cachegate/internal/cache"
	"github.com/therealgambo/cachegate/internal/credential"
	"github.com/therealgambo/cachegate/internal/org"
	"github.com/therealgambo/cachegate/internal/registry"
	"github.com/therealgambo/cachegate/internal/tenancy"
	"github.com/therealgambo/cachegate/internal/upstream"
	"github.com/therealgambo/cachegate/internal/usage"
)

// Deps holds every dependency the API layer routes requests to.
type Deps struct {
	Registry    *registry.Manager
	Gateway     *cache.Gateway
	Tokens      auth.TokenStore
	Tenancy     tenancy.Store
	Org         org.Store
	Upstreams   upstream.Store
	Credentials credential.Store
	Usage       usage.Store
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

	// Docker/OCI + Helm are NOT here — see oci.go's NewHostRouter doc
	// comment. Real OCI clients only ever address "<host>/v2/..." with no
	// path prefix, so tenant-configured upstreams are dispatched by Host
	// header ahead of this mux (wired up in cmd/cachegate/main.go), not a
	// route on it.

	// Terraform (providers + modules) — see terraform.go's doc comment.
	// The three /oauth/terraform/... routes implement `terraform
	// login`/`tofu login` — see terraform_oauth.go's package doc. No
	// revoke/logout route: the token this flow issues is an ordinary
	// auth.Token, revoked the same way any other token is (DELETE
	// /api/v1/tenants/{tenantID}/tokens/{tokenID}), and cachegate has no
	// server-side session for a logout.v1 URL to end.
	mux.HandleFunc("GET /.well-known/terraform.json", terraformDiscoveryHandler)
	mux.HandleFunc("GET /oauth/terraform/authz", terraformAuthzHandler)
	mux.HandleFunc("POST /oauth/terraform/authz", terraformAuthzApproveHandler(deps))
	mux.HandleFunc("POST /oauth/terraform/token", terraformTokenHandler(deps))

	mux.HandleFunc("GET /terraform/providers/v1/{namespace}/{type}/versions", withTerraformAuth(deps.Tokens, terraformProviderVersionsHandler))
	mux.HandleFunc("GET /terraform/providers/v1/{namespace}/{type}/{version}/download/{os}/{arch}", withTerraformAuth(deps.Tokens, terraformProviderDownloadMetaHandler))
	// The two archive routes below are deliberately NOT withTerraformAuth:
	// they self-authenticate off {enc}'s signed tenant/project — see
	// terraformProviderArchiveHandler's doc in terraform.go for why.
	mux.HandleFunc("GET /terraform/providers/v1/archive/{namespace}/{type}/{version}/{os}/{arch}/{enc}", terraformProviderArchiveHandler(deps))
	mux.HandleFunc("GET /terraform/modules/v1/{namespace}/{name}/{system}/versions", withTerraformAuth(deps.Tokens, terraformModuleVersionsHandler))
	mux.HandleFunc("GET /terraform/modules/v1/{namespace}/{name}/{system}/{version}/download", withTerraformAuth(deps.Tokens, terraformModuleDownloadMetaHandler))
	mux.HandleFunc("GET /terraform/modules/v1/archive/{namespace}/{name}/{system}/{version}/{enc}", terraformModuleArchiveHandler(deps))

	// Admin API — RBAC-checked, bearer-only (not an ecosystem convention).
	mux.HandleFunc("POST /api/v1/tenants/{tenantID}/projects", withAdminAuth(deps.Tokens, requireRole(tenancy.RoleAdmin, createProjectHandler(deps))))
	mux.HandleFunc("POST /api/v1/tenants/{tenantID}/tokens", withAdminAuth(deps.Tokens, requireRole(tenancy.RoleAdmin, createTokenHandler(deps))))
	mux.HandleFunc("DELETE /api/v1/tenants/{tenantID}/tokens/{tokenID}", withAdminAuth(deps.Tokens, requireRole(tenancy.RoleAdmin, revokeTokenHandler(deps))))
	mux.HandleFunc("GET /api/v1/tenants/{tenantID}/usage", withAdminAuth(deps.Tokens, requireRole(tenancy.RoleReadOnly, tenantUsageHandler(deps))))

	// Organization/tenant hierarchy + settings overrides — see
	// internal/org, tenancy.EffectiveSettings and the architecture doc.
	// Organization creation itself stays bootstrap-only, same as tenant
	// creation was before this — see cmd/cachegate/main.go's bootstrap.
	mux.HandleFunc("POST /api/v1/organizations/{orgID}/tenants", withAdminAuth(deps.Tokens, requireRole(tenancy.RoleAdmin, createOrgTenantHandler(deps))))
	mux.HandleFunc("GET /api/v1/organizations/{orgID}/settings", withAdminAuth(deps.Tokens, requireRole(tenancy.RoleReadOnly, getOrgSettingsHandler(deps))))
	mux.HandleFunc("PUT /api/v1/organizations/{orgID}/settings", withAdminAuth(deps.Tokens, requireRole(tenancy.RoleAdmin, putOrgSettingsHandler(deps))))
	mux.HandleFunc("GET /api/v1/tenants/{tenantID}/settings", withAdminAuth(deps.Tokens, requireRole(tenancy.RoleReadOnly, getTenantSettingsHandler(deps))))
	mux.HandleFunc("PUT /api/v1/tenants/{tenantID}/settings", withAdminAuth(deps.Tokens, requireRole(tenancy.RoleAdmin, putTenantSettingsHandler(deps))))

	// Tenant-configured OCI upstreams — CRUD only; dispatch is
	// hostname-based via NewHostRouter, not a route on this mux.
	mux.HandleFunc("POST /api/v1/tenants/{tenantID}/upstreams", withAdminAuth(deps.Tokens, requireRole(tenancy.RoleAdmin, createUpstreamHandler(deps))))
	mux.HandleFunc("GET /api/v1/tenants/{tenantID}/upstreams", withAdminAuth(deps.Tokens, requireRole(tenancy.RoleReadOnly, listUpstreamsHandler(deps))))
	mux.HandleFunc("DELETE /api/v1/tenants/{tenantID}/upstreams/{upstreamID}", withAdminAuth(deps.Tokens, requireRole(tenancy.RoleAdmin, deleteUpstreamHandler(deps))))

	// Tenant-configured upstream credentials — outbound auth cachegate
	// attaches to a fetch instead of always going anonymous. See
	// internal/credential and the architecture doc.
	mux.HandleFunc("POST /api/v1/tenants/{tenantID}/credentials", withAdminAuth(deps.Tokens, requireRole(tenancy.RoleAdmin, createCredentialHandler(deps))))
	mux.HandleFunc("GET /api/v1/tenants/{tenantID}/credentials", withAdminAuth(deps.Tokens, requireRole(tenancy.RoleReadOnly, listCredentialsHandler(deps))))
	mux.HandleFunc("DELETE /api/v1/tenants/{tenantID}/credentials/{credentialID}", withAdminAuth(deps.Tokens, requireRole(tenancy.RoleAdmin, deleteCredentialHandler(deps))))

	return mux
}
