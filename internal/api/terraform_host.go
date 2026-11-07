package api

import (
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/rbac"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/registries/hostlistener"
	tfregistry "github.com/kurra-dev/kurra/internal/registry/terraform"
	"github.com/kurra-dev/kurra/internal/terraformpackage"
)

// terraformLoginHost is the registry host a login started on: the host the
// request arrived on, which the listener found among the registry's hosts, so
// `terraform login` round-trips on whichever name the CLI was given. Without
// a usable Host it is the registry's primary hostname.
func terraformLoginHost(c *gin.Context) string {
	if host, ok := hostlistener.NormalizeHost(c.Request.Host); ok {
		return host
	}
	return RegistryFrom(c).Hostname
}

// terraformDiscoveryPath is where Terraform looks for a host's service
// discovery document.
const terraformDiscoveryPath = "/.well-known/terraform.json"

// terraformError answers in the shape the Terraform registry protocols use:
// {"errors": ["message"]}.
func terraformError(c *gin.Context, status int, message string) {
	c.AbortWithStatusJSON(status, gin.H{"errors": []string{message}})
}

// NewTerraformHostHandler returns the handler for Terraform registries on
// their registry hostnames (internal/registries/hostlistener): the registry
// the request resolved to is attached to its context, and the handler serves
// the service discovery document and the module and provider registry
// protocols for it. Register it for the terraform ecosystem with
// hostlistener.RegisterHostnameHandler.
//
// A hosted registry answers from what was published to it (Deps.TerraformHosted)
// and a miss is a 404: nothing falls through to an upstream. A mirror keeps
// the live-proxy handlers. Every route except discovery and the archive
// downloads needs a bearer token of the tenant that owns the registry; the
// archive downloads authenticate with the signed token in their URL, because
// Terraform sends no credentials to them.
func NewTerraformHostHandler(deps Deps) http.Handler {
	engine := newEngine(deps)
	engine.HandleMethodNotAllowed = true
	engine.Use(SecurityHeaders(httpsBase(deps)))
	engine.Use(TracingMiddleware(deps.TracerProvider, deps.MeterProvider), TraceIDHeader(), RequestLogger(), StreamTransfers(deps), AbortConnection(), gin.Recovery(), bodyReadDeadline(deps), WithAuditLogger(deps.Audit))
	engine.Use(terraformHostRegistry)

	engine.GET(terraformDiscoveryPath, terraformDiscoveryHandler(deps))
	engine.HEAD(terraformDiscoveryPath, terraformDiscoveryHandler(deps))

	authed := func(h gin.HandlerFunc) []gin.HandlerFunc {
		return []gin.HandlerFunc{withTerraformAuth(deps.Tokens, deps.PermissionResolver), terraformSameTenant, terraformRegistryAccess, terraformClientIPAccess(deps), TenantRateLimit(deps), h}
	}

	// authedRead registers a document route for GET and HEAD. A hosted registry
	// answers both; a mirror proxies the document and answers GET only.
	authedRead := func(g *gin.RouterGroup, path string, mirror gin.HandlerFunc, hosted func(c *gin.Context, reg registries.Registry)) {
		chain := append(authed(terraformRequirePull), terraformHostedEnabled(deps), terraformByKind(deps, terraformMirrorGetOnly(mirror), hosted))
		g.GET(path, chain...)
		g.HEAD(path, chain...)
	}

	providers := engine.Group("/terraform/providers/v1")
	authedRead(providers, "/:namespace/:type/versions", terraformProviderVersionsHandler(deps),
		func(c *gin.Context, reg registries.Registry) {
			deps.TerraformHosted.ProviderVersions(c, reg, strings.ToLower(c.Param("namespace")), strings.ToLower(c.Param("type")))
		})
	authedRead(providers, "/:namespace/:type/:version/download/:os/:arch", terraformProviderDownloadMetaHandler(deps),
		func(c *gin.Context, reg registries.Registry) {
			deps.TerraformHosted.ProviderDownload(c, reg, strings.ToLower(c.Param("namespace")), strings.ToLower(c.Param("type")), c.Param("version"), c.Param("os"), c.Param("arch"))
		})
	// The archive routes authenticate off the token in their URL: no
	// principal exists until it is decoded, so the rate limit is checked
	// there too.
	zip := terraformByKind(deps, terraformMirrorArchiveHandler(deps, tfregistry.MirrorProviderZip), hostedArchive(deps, tfregistry.HostedProviderZip, func(c *gin.Context, reg registries.Registry, tok tfregistry.HostedToken) {
		deps.TerraformHosted.ProviderArchive(c, reg, tok)
	}))
	providers.GET("/archive/:namespace/:type/:version/:os/:arch/:enc", zip)
	providers.HEAD("/archive/:namespace/:type/:version/:os/:arch/:enc", zip)
	file := func(kind, mirrorKind string) gin.HandlerFunc {
		return terraformByKind(deps, terraformMirrorGetOnly(terraformMirrorArchiveHandler(deps, mirrorKind)), hostedArchive(deps, kind, func(c *gin.Context, reg registries.Registry, tok tfregistry.HostedToken) {
			deps.TerraformHosted.ProviderFile(c, reg, tok)
		}))
	}
	shasums, signature := file(tfregistry.HostedProviderShasum, tfregistry.MirrorProviderShasums), file(tfregistry.HostedProviderSig, tfregistry.MirrorProviderSig)
	providers.GET("/archive/:namespace/:type/:version/shasums/:enc", shasums)
	providers.HEAD("/archive/:namespace/:type/:version/shasums/:enc", shasums)
	providers.GET("/archive/:namespace/:type/:version/signature/:enc", signature)
	providers.HEAD("/archive/:namespace/:type/:version/signature/:enc", signature)

	modules := engine.Group("/terraform/modules/v1")
	authedRead(modules, "/:namespace/:name/:system/versions", terraformModuleVersionsHandler(deps),
		func(c *gin.Context, reg registries.Registry) {
			deps.TerraformHosted.ModuleVersions(c, reg, strings.ToLower(c.Param("namespace")), strings.ToLower(c.Param("name")), strings.ToLower(c.Param("system")))
		})
	authedRead(modules, "/:namespace/:name/:system/:version/download", terraformModuleDownloadMetaHandler(deps),
		func(c *gin.Context, reg registries.Registry) {
			deps.TerraformHosted.ModuleDownload(c, reg, strings.ToLower(c.Param("namespace")), strings.ToLower(c.Param("name")), strings.ToLower(c.Param("system")), c.Param("version"))
		})
	module := terraformByKind(deps, terraformMirrorArchiveHandler(deps, tfregistry.MirrorModule), hostedArchive(deps, tfregistry.HostedModule, func(c *gin.Context, reg registries.Registry, tok tfregistry.HostedToken) {
		deps.TerraformHosted.ModuleArchive(c, reg, tok)
	}))
	modules.GET("/archive/:namespace/:name/:system/:version/:enc", module)
	modules.HEAD("/archive/:namespace/:name/:system/:version/:enc", module)

	// The protocols define no write operation. A write method is answered
	// with a clear 405, authenticated first so a hosted registry can audit
	// who tried; discovery needs no token, so its 405 does not either.
	engine.NoMethod(terraformDiscoveryMethod, withTerraformAuth(deps.Tokens, deps.PermissionResolver), terraformSameTenant, terraformRegistryAccess, terraformClientIPAccess(deps), terraformUnsupported(deps))
	engine.NoRoute(terraformNotFound)

	return engine
}

// terraformDiscoveryMethod answers a wrong method on the unauthenticated
// discovery document without asking for a token.
func terraformDiscoveryMethod(c *gin.Context) {
	if c.Request.URL.Path == terraformDiscoveryPath {
		c.Header("Allow", "GET, HEAD")
		terraformError(c, http.StatusMethodNotAllowed, "the discovery document is read-only")
	}
}

// terraformNotFound answers an unknown path in the registry protocols' error
// shape.
func terraformNotFound(c *gin.Context) {
	terraformError(c, http.StatusNotFound, "not found")
}

// terraformMirrorGetOnly refuses HEAD on a mirror route that proxies a
// document: the upstream's answer is not mirrored for HEAD.
func terraformMirrorGetOnly(h gin.HandlerFunc) gin.HandlerFunc {
	return func(c *gin.Context) {
		if c.Request.Method == http.MethodHead {
			c.Header("Allow", "GET")
			terraformError(c, http.StatusMethodNotAllowed, "this route of a mirror registry answers GET only")
			return
		}
		h(c)
	}
}

// terraformUnsupported answers a method a route does not have. A hosted
// registry audits the attempt; a mirror takes no writes and records nothing.
func terraformUnsupported(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		reg := RegistryFrom(c)
		if reg.Kind == registries.KindHosted && deps.TerraformHosted != nil {
			deps.TerraformHosted.ServeUnsupported(c, reg)
			return
		}
		c.Header("Allow", "GET, HEAD")
		terraformError(c, http.StatusMethodNotAllowed, "this registry is read-only")
	}
}

// terraformHostRegistry attaches the registry the host listener resolved to
// the request, and refuses a request that has none or whose registry is not a
// Terraform registry.
func terraformHostRegistry(c *gin.Context) {
	reg, ok := registries.FromContext(c.Request.Context())
	if !ok || reg.Ecosystem != ecosystem.Terraform {
		terraformError(c, http.StatusNotFound, "registry not found")
		return
	}
	c.Set(registryContextKey, reg)
}

// terraformSameTenant refuses a token of a tenant other than the registry's
// owner. Hostnames are global, so a token that is valid for kurra is not
// enough.
func terraformSameTenant(c *gin.Context) {
	if PrincipalFrom(c).TenantID != RegistryFrom(c).TenantID {
		terraformError(c, http.StatusForbidden, "this token does not belong to the tenant that owns this registry")
	}
}

// terraformRequirePull refuses a token that lacks the Terraform pull
// permission. Archive downloads authenticate by signed URL instead and carry
// no principal to check.
func terraformRequirePull(c *gin.Context) {
	if !HasPermission(PrincipalFrom(c), rbac.PermissionTerraformPull) {
		terraformError(c, http.StatusForbidden, "insufficient permission")
	}
}

// terraformUpstreamAccess applies the per-registry client IP ranges to a
// registry, hosted or mirror, as the path-addressed ecosystems and OCI do. It
// writes the 403 (500 if the checker fails, which refuses) and reports false
// on a refusal; a deployment without a checker always passes. The principal
// must already be on the request.
func terraformUpstreamAccess(c *gin.Context, deps Deps, reg registries.Registry) bool {
	status, msg := checkUpstreamAccess(c, deps.UpstreamAccess, reg.ID)
	if status == 0 {
		return true
	}
	terraformError(c, status, msg)
	return false
}

// terraformClientIPAccess is terraformUpstreamAccess as middleware, for the routes
// that authenticate by bearer token.
func terraformClientIPAccess(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		terraformUpstreamAccess(c, deps, RegistryFrom(c))
	}
}

// terraformByKind runs mirror for a mirror registry and hosted for a hosted
// one.
func terraformByKind(deps Deps, mirror gin.HandlerFunc, hosted func(c *gin.Context, reg registries.Registry)) gin.HandlerFunc {
	return func(c *gin.Context) {
		reg := RegistryFrom(c)
		if reg.Kind != registries.KindHosted {
			mirror(c)
			return
		}
		if deps.TerraformHosted == nil {
			terraformError(c, http.StatusNotFound, "not found")
			return
		}
		hosted(c, reg)
	}
}

// hostedArchive authenticates a download of a hosted registry by the token in
// its URL and hands the decoded token to serve. The token must have been
// issued for this registry, tenant and kind of artifact, and for the item the
// URL names (the item in the token is what is served, so an edited URL gets a
// 401 rather than another item).
func hostedArchive(deps Deps, kind string, serve func(c *gin.Context, reg registries.Registry, tok tfregistry.HostedToken)) func(c *gin.Context, reg registries.Registry) {
	return func(c *gin.Context, reg registries.Registry) {
		tok, tenantID, organizationID, err := tfregistry.DecodeHostedToken(c.Param("enc"))
		if err != nil || tenantID != reg.TenantID || tok.RegistryID != reg.ID || tok.Kind != kind || !hostedTokenMatchesURL(c, tok) {
			c.String(http.StatusUnauthorized, "invalid or expired download token")
			return
		}
		principal := auth.Principal{TenantID: tenantID, OrganizationID: organizationID}
		setPrincipal(c, principal)
		if !terraformUpstreamAccess(c, deps, reg) {
			return
		}
		allowed, release := checkTenantRateLimit(c, deps, principal, writeRateLimited)
		if !allowed {
			return
		}
		defer release()
		if refuseDisabledHostedRead(c, deps.Gateway, tenantID, reg) {
			return
		}
		serve(c, reg, tok)
	}
}

// terraformHostedEnabled refuses a read of a hosted registry whose ecosystem
// the tenant switched off, as ResolveRegistry does for path-addressed routes.
func terraformHostedEnabled(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		refuseDisabledHostedRead(c, deps.Gateway, PrincipalFrom(c).TenantID, RegistryFrom(c))
	}
}

// hostedTokenMatchesURL reports whether the item the URL names is the one the
// token binds.
func hostedTokenMatchesURL(c *gin.Context, tok tfregistry.HostedToken) bool {
	if !strings.EqualFold(c.Param("namespace"), tok.Namespace) {
		return false
	}
	if key, err := terraformpackage.VersionKey(c.Param("version")); err != nil || key != tok.VersionKey {
		return false
	}
	switch tok.Kind {
	case tfregistry.HostedModule:
		return strings.EqualFold(c.Param("name"), tok.Name) && strings.EqualFold(c.Param("system"), tok.System)
	case tfregistry.HostedProviderZip:
		return strings.EqualFold(c.Param("type"), tok.Name) && c.Param("os") == tok.OS && c.Param("arch") == tok.Arch
	}
	return strings.EqualFold(c.Param("type"), tok.Name)
}

// terraformDiscoveryHandler serves /.well-known/terraform.json of a registry
// hostname, pointing the providers.v1 and modules.v1 services at the routes
// above and, when the console's public URL is configured, login.v1 at the
// console's login endpoints for `terraform login` and `tofu login`.
// Discovery is unauthenticated by design: it is how the client learns where
// to send credentials.
//
// The service URLs are root-relative, which clients resolve against the host
// they asked, so they never depend on the Host header kurra saw. login.v1 is
// absolute and on the console host (the registry host serves no console and
// no session); the client id names the registry host so the approval step can
// check the signed-in user belongs to the registry's tenant (see
// terraformClientIDFor). There is no logout.v1: see terraform_oauth.go.
//
// @Summary		Terraform service discovery (registry hostname)
// @Description	https://developer.hashicorp.com/terraform/internals/remote-service-discovery.
// @Description	Served by the registry hostname of a Terraform registry, `<slug>.<registry base domain>`,
// @Description	not by the API host. Unauthenticated by design: it's how the CLI learns where to
// @Description	send credentials in the first place.
// @Tags			terraform
// @Success		200	{object}	object	"providers.v1/modules.v1/login.v1 service discovery document"
// @Router			/.well-known/terraform.json [get]
func terraformDiscoveryHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		doc := gin.H{
			"providers.v1": "/terraform/providers/v1/",
			"modules.v1":   "/terraform/modules/v1/",
		}
		if base := strings.TrimRight(deps.BaseURL, "/"); base != "" {
			doc["login.v1"] = gin.H{
				"client":      terraformClientIDFor(terraformLoginHost(c)),
				"grant_types": []string{"authz_code"},
				"authz":       base + "/oauth/terraform/authz",
				"token":       base + "/oauth/terraform/token",
				"ports":       []int{terraformOAuthPortLow, terraformOAuthPortHigh},
			}
		}
		c.JSON(http.StatusOK, doc)
	}
}
