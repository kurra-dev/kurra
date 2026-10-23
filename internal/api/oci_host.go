package api

import (
	"net/http"
	"net/url"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/registries"
)

// OCIHosted serves the /v2/ API of the Docker registries of kind hosted: the
// registry the request resolved to is passed in, and the implementation
// (internal/ocihosted) checks the token's push permission and the license
// for writes itself, so it can audit a refused attempt.
type OCIHosted interface {
	Serve(c *gin.Context, reg registries.Registry)
}

// ociTokenPath is the distribution-spec token endpoint the 401 challenge
// points clients at.
const ociTokenPath = "/v2/token"

// NewOCIHostHandler returns the handler for Docker and Helm registries on
// their registry hostnames (internal/registries/hostlistener): the registry the
// request resolved to is attached to its context, and the handler serves the
// distribution-spec API at the host root, which is where docker, helm,
// containerd, crane, skopeo and oras address it. Register it for the docker
// and helm ecosystems with hostlistener.RegisterHostnameHandler.
//
// Every request needs a token of the tenant that owns the registry, sent as a
// bearer token or as the password of HTTP Basic, which is what `docker login`
// and `helm registry login` store per host; an unauthenticated one is
// answered with the bearer challenge that points at the token endpoint of the
// same host. Reads of a registry of either kind need the ecosystem's read
// permission: oci:pull for Docker, helm:pull for Helm. A hosted registry is
// served by deps.OCIHosted (Docker) or deps.HelmHosted (Helm), which check
// the push permission and the license for writes; a mirror is a pull-through
// cache of its upstream and refuses every write.
func NewOCIHostHandler(deps Deps) http.Handler {
	engine := newEngine(deps)
	engine.Use(SecurityHeaders(httpsBase(deps)))
	engine.Use(TracingMiddleware(deps.TracerProvider, deps.MeterProvider), TraceIDHeader(), RequestLogger(), AbortConnection(), gin.Recovery(), WithAuditLogger(deps.Audit))
	engine.Use(ociHostRegistry)
	engine.Any("/*rest", WithOCIAuth(deps.Tokens, deps.PermissionResolver), ociSameTenant, ociRegistryAccess, ociReadPermission,
		TenantRateLimit(deps), ociByKind(deps))
	return engine
}

// ociHostRegistry attaches the registry the host listener resolved to the
// request, and refuses a request that has none or whose registry is not a
// Docker or Helm registry.
func ociHostRegistry(c *gin.Context) {
	reg, ok := registries.FromContext(c.Request.Context())
	if !ok || (reg.Ecosystem != ecosystem.Docker && reg.Ecosystem != ecosystem.Helm) {
		ociError(c, http.StatusNotFound, "NAME_UNKNOWN", "registry not found")
		return
	}
	c.Set(registryContextKey, reg)
}

// ociSameTenant refuses a token of a tenant other than the registry's owner.
// Hostnames are global, so a token that is valid for kurra is not enough.
func ociSameTenant(c *gin.Context) {
	if PrincipalFrom(c).TenantID != RegistryFrom(c).TenantID {
		ociError(c, http.StatusForbidden, "DENIED", "this token does not belong to the tenant that owns this registry")
	}
}

// ociReadPermission requires the registry's read permission for a read: oci:pull
// for a Docker registry, helm:pull for a Helm one (oci:pull grants nothing on
// Helm). The version probe and the token endpoint need only a valid token, so
// `docker login` and `helm registry login` work for a token that can push but
// not pull. Writes are checked by whoever serves them.
func ociReadPermission(c *gin.Context) {
	switch c.Request.URL.Path {
	case "/v2", "/v2/", ociTokenPath:
		return
	}
	if !isReadMethod(c.Request.Method) {
		return
	}
	perm, _ := RegistryPermission(RegistryFrom(c).Ecosystem, c.Request.Method)
	if perm != "" && !HasPermission(PrincipalFrom(c), perm) {
		ociError(c, http.StatusForbidden, "DENIED", "insufficient permission: this token lacks the "+string(perm)+" permission")
	}
}

func isReadMethod(method string) bool {
	return method == http.MethodGet || method == http.MethodHead || method == http.MethodOptions
}

// ociByKind serves the request with the registry's own kind of handler.
func ociByKind(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		reg := RegistryFrom(c)
		if c.Request.URL.Path == ociTokenPath {
			if c.Request.Method != http.MethodGet && c.Request.Method != http.MethodPost {
				c.AbortWithStatus(http.StatusNotFound)
				return
			}
			OCITokenHandler(c)
			return
		}
		if reg.Kind == registries.KindHosted {
			var hostedHandler OCIHosted
			switch {
			case reg.Ecosystem == ecosystem.Helm && deps.HelmHosted != nil:
				hostedHandler = deps.HelmHosted
			case reg.Ecosystem == ecosystem.Docker && deps.OCIHosted != nil:
				hostedHandler = deps.OCIHosted
			default:
				ociError(c, http.StatusNotFound, "NAME_UNKNOWN", "registry not found")
				return
			}
			hostedHandler.Serve(c, reg)
			return
		}
		m, ok := ociMirrorOf(reg)
		if !ok {
			ociError(c, http.StatusBadGateway, "UNKNOWN", "the registry's upstream is not configured")
			return
		}
		RequireUpstreamAccess(deps, reg.ID)(c)
		if c.IsAborted() {
			return
		}
		ociMirrorHandler(m, deps)(c)
	}
}

// dockerBlobFetchSetting is a Docker mirror's own blob_fetch_mode, empty when
// it sets none.
func dockerBlobFetchSetting(reg registries.Registry) string {
	if reg.Ecosystem != ecosystem.Docker {
		return ""
	}
	m, _ := reg.Settings[registries.SettingBlobFetchMode].(string)
	return m
}

// ociMirrorOf is the mirror a mirror registry stands for. Its registry id
// keys the mirror's cache entries and catalog rows, so two mirrors of one
// upstream never share them.
func ociMirrorOf(reg registries.Registry) (ociMirror, bool) {
	u, err := url.Parse(reg.UpstreamURL)
	if err != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") {
		return ociMirror{}, false
	}
	return ociMirror{
		upstreamID: reg.ID, ecosystem: reg.Ecosystem, host: u.Host, scheme: u.Scheme,
		registryID: reg.ID, tenantID: reg.TenantID, credentialID: reg.UpstreamCredentialID,
		blobFetchMode: dockerBlobFetchSetting(reg),
	}, true
}
