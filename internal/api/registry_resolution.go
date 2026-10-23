package api

import (
	"errors"
	"log/slog"
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/rbac"
	"github.com/kurra-dev/kurra/internal/registries"
)

// registryContextKey is the gin.Context key the resolved registry is stored
// under, next to its place in the request context.
const registryContextKey = "registry"

// upstreamAccessContextKey holds the UpstreamAccessChecker WithUpstreamAccess
// installed, which ResolveRegistry applies to mirror registries.
const upstreamAccessContextKey = "upstream_access"

// WithUpstreamAccess is engine-level middleware making ResolveRegistry apply
// access (per-registry IP allowlists and token scopes) to every mirror it
// resolves. A nil access installs nothing.
func WithUpstreamAccess(access UpstreamAccessChecker) gin.HandlerFunc {
	return func(c *gin.Context) {
		if access != nil {
			c.Set(upstreamAccessContextKey, access)
		}
		c.Next()
	}
}

// RegistryFrom returns the registry ResolveRegistry attached to c.
func RegistryFrom(c *gin.Context) registries.Registry {
	return c.MustGet(registryContextKey).(registries.Registry)
}

// registryReadPermissions are the permissions each ecosystem's pulls need.
var registryReadPermissions = map[string]rbac.Permission{
	registries.Docker:    rbac.PermissionOCIPull,
	registries.Helm:      rbac.PermissionHelmPull,
	registries.NPM:       rbac.PermissionNPMPull,
	registries.PyPI:      rbac.PermissionPyPIPull,
	registries.Maven:     rbac.PermissionMavenPull,
	registries.NuGet:     rbac.PermissionNuGetPull,
	registries.Go:        rbac.PermissionGoPull,
	registries.Cargo:     rbac.PermissionCargoPull,
	registries.RubyGems:  rbac.PermissionRubyGemsPull,
	registries.Composer:  rbac.PermissionComposerPull,
	registries.Terraform: rbac.PermissionTerraformPull,
	registries.Apt:       rbac.PermissionAptPull,
	registries.RPM:       rbac.PermissionRPMPull,
	registries.Apk:       rbac.PermissionApkPull,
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
	registries.Go:        rbac.PermissionGoPublish,
	registries.Terraform: rbac.PermissionTerraformPublish,
	registries.Composer:  rbac.PermissionComposerPublish,
	registries.RPM:       rbac.PermissionRPMPublish,
	registries.Docker:    rbac.PermissionOCIPublish,
	registries.Helm:      rbac.PermissionHelmPublish,
}

// RegistryPermission is the permission a request of method needs on a
// registry of ecosystem: the read permission for GET, HEAD and OPTIONS, the
// write permission otherwise. An empty permission with ok true means a read
// the ecosystem maps no permission for, which a valid token suffices for. ok
// false means a write with no mapped permission, which nobody may do.
func RegistryPermission(ecosystem ecosystem.Ecosystem, method string) (perm rbac.Permission, ok bool) {
	switch method {
	case http.MethodGet, http.MethodHead, http.MethodOptions:
		return registryReadPermissions[string(ecosystem)], true
	}
	perm, ok = registryWritePermissions[string(ecosystem)]
	return perm, ok
}

// RegistryNotFound answers 404 for an unknown or removed registry. Removed
// registries look the same as unknown ones.
func RegistryNotFound(c *gin.Context) {
	WriteError(c, http.StatusNotFound, CodeNotFound, "registry not found")
}

// RegistryPublicURL is the URL clients use for reg (see registries.PublicURL),
// built on the configured public base URL. An empty baseURL, which only a
// test setup has, falls back to the request's own scheme and host.
func RegistryPublicURL(c *gin.Context, baseURL string, reg registries.Registry) string {
	if baseURL == "" {
		baseURL = SelfBaseURL(c)
	}
	return registries.PublicURL(reg, baseURL)
}

type resolveConfig struct {
	writeError     func(c *gin.Context, status int, code, message string)
	readOnly       bool
	skipPermission bool
	// skipWritePermission skips the check for write methods only.
	skipWritePermission bool
}

// ResolveOption adjusts ResolveRegistry.
type ResolveOption func(*resolveConfig)

// WithRegistryErrors replaces the error writer, for protocols whose clients
// expect their own error body (npm prints {"error": "..."}). The writer must
// abort the request.
func WithRegistryErrors(write func(c *gin.Context, status int, code, message string)) ResolveOption {
	return func(cfg *resolveConfig) {
		cfg.writeError = func(c *gin.Context, status int, code, message string) {
			write(c, status, code, message)
			c.Abort()
		}
	}
}

// AsReadRequest makes ResolveRegistry check the read permission whatever the
// request method, for POST routes that only read (npm audit).
func AsReadRequest() ResolveOption {
	return func(cfg *resolveConfig) { cfg.readOnly = true }
}

// WithHandlerPermissions skips the ecosystem permission check, for routes
// whose handler needs a different permission depending on what the request
// turns out to do (npm writes: publish, unpublish) and checks it itself. The
// request is still resolved and authenticated.
func WithHandlerPermissions() ResolveOption {
	return func(cfg *resolveConfig) { cfg.skipPermission = true }
}

// WithHandlerWritePermissions is WithHandlerPermissions for write methods
// only: reads (GET, HEAD, OPTIONS) still need the ecosystem's read
// permission, and the handler checks the write permission itself so it can
// audit a refused attempt.
func WithHandlerWritePermissions() ResolveOption {
	return func(cfg *resolveConfig) { cfg.skipWritePermission = true }
}

// ResolveRegistry is middleware for path-addressed registry routes such as
// /<ecosystem>/:slug/... . It must run after the ecosystem's auth middleware.
// It resolves the slug (route parameter slugParam) among the authenticated
// principal's tenant's registries of ecosystem, checks the principal holds the
// permission the ecosystem needs for the request method, and attaches the
// registry for handlers (RegistryFrom, registries.FromContext). An unknown or
// removed slug is a 404 and a missing permission a 403, both in the shared
// error envelope unless WithRegistryErrors says otherwise.
func ResolveRegistry(resolver *registries.Resolver, eco ecosystem.Ecosystem, slugParam string, opts ...ResolveOption) gin.HandlerFunc {
	var cfg resolveConfig
	for _, o := range opts {
		o(&cfg)
	}
	writeError := cfg.writeError
	if writeError == nil {
		writeError = func(c *gin.Context, status int, code, message string) { WriteError(c, status, code, message) }
	}
	return func(c *gin.Context) {
		v, ok := c.Get(principalContextKey)
		if !ok {
			writeError(c, http.StatusUnauthorized, CodeUnauthorized, "authentication required")
			return
		}
		principal := v.(auth.Principal)

		reg, err := resolver.ResolvePath(c.Request.Context(), principal.TenantID, eco, c.Param(slugParam))
		switch {
		case errors.Is(err, registries.ErrNotFound), errors.Is(err, registries.ErrRemoved):
			writeError(c, http.StatusNotFound, CodeNotFound, "registry not found")
			return
		case err != nil:
			slog.ErrorContext(c.Request.Context(), "resolve registry", "error", err)
			writeError(c, http.StatusInternalServerError, CodeInternalError, "internal error")
			return
		}
		if !mayUseRegistry(principal, reg.ID) {
			recordRegistryDenied(c, reg.ID)
			writeError(c, http.StatusForbidden, CodeForbidden, registryScopeDenied)
			return
		}
		method := c.Request.Method
		if cfg.readOnly {
			method = http.MethodGet
		}
		isRead := method == http.MethodGet || method == http.MethodHead || method == http.MethodOptions
		skip := cfg.skipPermission || cfg.skipWritePermission && !isRead
		if perm, mapped := RegistryPermission(eco, method); !skip && (!mapped || perm != "" && !HasPermission(principal, perm)) {
			writeError(c, http.StatusForbidden, CodeForbidden, "insufficient permission")
			return
		}

		if reg.Kind == registries.KindMirror {
			if access, _ := c.Get(upstreamAccessContextKey); access != nil {
				if status, msg := checkUpstreamAccess(c, access.(UpstreamAccessChecker), reg.ID); status != 0 {
					code := CodeForbidden
					if status == http.StatusInternalServerError {
						code = CodeInternalError
					}
					writeError(c, status, code, msg)
					return
				}
			}
		}

		c.Set(registryContextKey, reg)
		c.Request = c.Request.WithContext(registries.NewContext(c.Request.Context(), reg))
		c.Next()
	}
}
