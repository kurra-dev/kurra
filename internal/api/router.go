// Package api is the HTTP layer: routing, auth, and ecosystem/admin
// handlers. See the architecture doc.
package api

import (
	"net/http"

	"github.com/gin-gonic/gin"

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

// init sets gin's release mode as soon as this package loads, not just
// once NewRouter has run — gin.New() is also called per-request by
// oci.go's ociEngine, and defaults to noisy debug-mode output otherwise
// (gin's own init() runs before Go's -test flags are registered, so it
// can't detect "go test" and default to its own test mode the way it
// does outside of package init order).
func init() {
	gin.SetMode(gin.ReleaseMode)
}

// NewRouter builds the top-level HTTP handler for the cachegate API.
func NewRouter(deps Deps) http.Handler {
	engine := gin.New()
	engine.HandleMethodNotAllowed = true
	engine.Use(gin.Recovery())

	engine.GET("/healthz", handleHealth)

	// Ecosystem routes — each ecosystem owns its own auth wrapper (see
	// auth_middleware.go), scoped to the scheme its real tooling sends.
	engine.GET("/npm/*pkg", withNpmAuth(deps.Tokens), npmHandler(deps))
	engine.GET("/pypi/simple/:name/", withPypiAuth(deps.Tokens), pypiSimpleHandler(deps))
	engine.GET("/pypi/files/:name/*path", withPypiAuth(deps.Tokens), pypiFileHandler(deps))
	engine.GET("/nuget/v3/index.json", withNugetAuth(deps.Tokens), nugetIndexHandler)
	// :version/:filename registered before the static index.json sibling
	// below — gin's route tree only resolves a static-vs-param conflict
	// under the same parent correctly when the param route is inserted
	// first (verified empirically; reversed order 404s the param route).
	engine.GET("/nuget/v3-flatcontainer/:id/:version/:filename", withNugetAuth(deps.Tokens), nugetPackageHandler(deps))
	engine.GET("/nuget/v3-flatcontainer/:id/index.json", withNugetAuth(deps.Tokens), nugetVersionsHandler)

	// Go modules — see gomod.go's doc comment.
	engine.GET("/go/*module", withGoAuth(deps.Tokens), goModHandler(deps))

	// Cargo (Rust) — see cargo.go's cargoHandler doc for why this is one
	// route rather than three.
	engine.GET("/cargo/*path", withCargoAuth(deps.Tokens), cargoHandler(deps))

	// Maven — see maven.go.
	engine.GET("/maven/*path", withMavenAuth(deps.Tokens), mavenHandler(deps))

	// Docker/OCI + Helm are NOT here — see oci.go's NewHostRouter doc
	// comment. Real OCI clients only ever address "<host>/v2/..." with no
	// path prefix, so tenant-configured upstreams are dispatched by Host
	// header ahead of this engine (wired up in cmd/cachegate/main.go), not
	// a route on it.

	// Terraform (providers + modules) — see terraform.go's doc comment.
	// The three /oauth/terraform/... routes implement `terraform
	// login`/`tofu login` — see terraform_oauth.go's package doc. No
	// revoke/logout route: the token this flow issues is an ordinary
	// auth.Token, revoked the same way any other token is (DELETE
	// /api/v1/tenants/{tenantID}/tokens/{tokenID}), and cachegate has no
	// server-side session for a logout.v1 URL to end.
	engine.GET("/.well-known/terraform.json", terraformDiscoveryHandler)
	engine.GET("/oauth/terraform/authz", terraformAuthzHandler)
	engine.POST("/oauth/terraform/authz", terraformAuthzApproveHandler(deps))
	engine.POST("/oauth/terraform/token", terraformTokenHandler(deps))

	engine.GET("/terraform/providers/v1/:namespace/:type/versions", withTerraformAuth(deps.Tokens), terraformProviderVersionsHandler)
	engine.GET("/terraform/providers/v1/:namespace/:type/:version/download/:os/:arch", withTerraformAuth(deps.Tokens), terraformProviderDownloadMetaHandler)
	// The archive route below is deliberately NOT withTerraformAuth: it
	// self-authenticates off {enc}'s signed tenant/project — see
	// terraformProviderArchiveHandler's doc in terraform.go for why.
	engine.GET("/terraform/providers/v1/archive/:namespace/:type/:version/:os/:arch/:enc", terraformProviderArchiveHandler(deps))
	engine.GET("/terraform/modules/v1/:namespace/:name/:system/versions", withTerraformAuth(deps.Tokens), terraformModuleVersionsHandler)
	engine.GET("/terraform/modules/v1/:namespace/:name/:system/:version/download", withTerraformAuth(deps.Tokens), terraformModuleDownloadMetaHandler)
	engine.GET("/terraform/modules/v1/archive/:namespace/:name/:system/:version/:enc", terraformModuleArchiveHandler(deps))

	// Admin API — RBAC-checked, bearer-only (not an ecosystem convention).
	engine.POST("/api/v1/tenants/:tenantID/projects", withAdminAuth(deps.Tokens), requireRole(tenancy.RoleAdmin), createProjectHandler(deps))
	engine.POST("/api/v1/tenants/:tenantID/tokens", withAdminAuth(deps.Tokens), requireRole(tenancy.RoleAdmin), createTokenHandler(deps))
	engine.DELETE("/api/v1/tenants/:tenantID/tokens/:tokenID", withAdminAuth(deps.Tokens), requireRole(tenancy.RoleAdmin), revokeTokenHandler(deps))
	engine.GET("/api/v1/tenants/:tenantID/usage", withAdminAuth(deps.Tokens), requireRole(tenancy.RoleReadOnly), tenantUsageHandler(deps))

	// Organization/tenant hierarchy + settings overrides — see
	// internal/org, tenancy.EffectiveSettings and the architecture doc.
	// Organization creation itself stays bootstrap-only, same as tenant
	// creation was before this — see cmd/cachegate/main.go's bootstrap.
	engine.POST("/api/v1/organizations/:orgID/tenants", withAdminAuth(deps.Tokens), requireRole(tenancy.RoleAdmin), createOrgTenantHandler(deps))
	engine.GET("/api/v1/organizations/:orgID/settings", withAdminAuth(deps.Tokens), requireRole(tenancy.RoleReadOnly), getOrgSettingsHandler(deps))
	engine.PUT("/api/v1/organizations/:orgID/settings", withAdminAuth(deps.Tokens), requireRole(tenancy.RoleAdmin), putOrgSettingsHandler(deps))
	engine.GET("/api/v1/tenants/:tenantID/settings", withAdminAuth(deps.Tokens), requireRole(tenancy.RoleReadOnly), getTenantSettingsHandler(deps))
	engine.PUT("/api/v1/tenants/:tenantID/settings", withAdminAuth(deps.Tokens), requireRole(tenancy.RoleAdmin), putTenantSettingsHandler(deps))

	// Tenant-configured OCI upstreams — CRUD only; dispatch is
	// hostname-based via NewHostRouter, not a route on this engine.
	engine.POST("/api/v1/tenants/:tenantID/upstreams", withAdminAuth(deps.Tokens), requireRole(tenancy.RoleAdmin), createUpstreamHandler(deps))
	engine.GET("/api/v1/tenants/:tenantID/upstreams", withAdminAuth(deps.Tokens), requireRole(tenancy.RoleReadOnly), listUpstreamsHandler(deps))
	engine.DELETE("/api/v1/tenants/:tenantID/upstreams/:upstreamID", withAdminAuth(deps.Tokens), requireRole(tenancy.RoleAdmin), deleteUpstreamHandler(deps))

	// Tenant-configured upstream credentials — outbound auth cachegate
	// attaches to a fetch instead of always going anonymous. See
	// internal/credential and the architecture doc.
	engine.POST("/api/v1/tenants/:tenantID/credentials", withAdminAuth(deps.Tokens), requireRole(tenancy.RoleAdmin), createCredentialHandler(deps))
	engine.GET("/api/v1/tenants/:tenantID/credentials", withAdminAuth(deps.Tokens), requireRole(tenancy.RoleReadOnly), listCredentialsHandler(deps))
	engine.DELETE("/api/v1/tenants/:tenantID/credentials/:credentialID", withAdminAuth(deps.Tokens), requireRole(tenancy.RoleAdmin), deleteCredentialHandler(deps))

	return engine
}
