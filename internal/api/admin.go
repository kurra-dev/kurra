package api

import (
	"errors"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/therealgambo/cachegate/internal/credential"
	"github.com/therealgambo/cachegate/internal/tenancy"
	"github.com/therealgambo/cachegate/internal/upstream"
)

type createTenantRequest struct {
	Name string `json:"name"`
	Slug string `json:"slug"`
}

type settingsRequest struct {
	Settings map[string]any `json:"settings"`
}

type createUpstreamRequest struct {
	Name         string `json:"name"`
	Hostname     string `json:"hostname"`
	UpstreamHost string `json:"upstream_host"`
	Ecosystem    string `json:"ecosystem"`
}

type createCredentialRequest struct {
	Ecosystem string `json:"ecosystem"`
	// UpstreamID scopes this credential to one tenant-configured OCI
	// upstream (see POST .../upstreams) — required for "docker"/"helm",
	// must be empty for every other ecosystem, which has one fixed
	// upstream per tenant.
	UpstreamID string `json:"upstream_id"`
	Scheme     string `json:"scheme"` // "bearer" | "basic" | "raw"
	Username   string `json:"username"`
	Secret     string `json:"secret"`
}

// credentialedEcosystems are the ecosystems whose registry.Adapter
// implements registry.CredentialedAdapter — see the architecture doc.
// Terraform is deliberately excluded (see internal/registry/terraform's
// package doc).
var credentialedEcosystems = map[string]bool{
	"npm": true, "pypi": true, "nuget": true, "go": true,
	"cargo": true, "maven": true, "docker": true, "helm": true,
}

type createProjectRequest struct {
	Name string `json:"name"`
	Slug string `json:"slug"`
}

type createTokenRequest struct {
	Name      string `json:"name"`
	ProjectID string `json:"project_id,omitempty"`
	Role      string `json:"role"`
}

// createProjectHandler creates a project under an existing tenant. Tenant
// creation itself isn't exposed over HTTP — see the architecture doc.
func createProjectHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		tenantID := c.Param("tenantID")
		if !sameTenant(c, tenantID) {
			return
		}

		var req createProjectRequest
		if err := c.ShouldBindJSON(&req); err != nil {
			c.String(http.StatusBadRequest, "invalid request body")
			return
		}

		project, err := deps.Tenancy.CreateProject(c.Request.Context(), tenantID, req.Name, req.Slug)
		if err != nil {
			c.String(http.StatusInternalServerError, "create project failed")
			return
		}

		c.JSON(http.StatusCreated, project)
	}
}

func createTokenHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		tenantID := c.Param("tenantID")
		if !sameTenant(c, tenantID) {
			return
		}

		var req createTokenRequest
		if err := c.ShouldBindJSON(&req); err != nil {
			c.String(http.StatusBadRequest, "invalid request body")
			return
		}
		role := tenancy.Role(req.Role)
		if role != tenancy.RoleAdmin && role != tenancy.RoleMember && role != tenancy.RoleReadOnly {
			c.String(http.StatusBadRequest, "role must be admin, member, or read_only")
			return
		}

		principal := principalFrom(c)
		token, err := deps.Tokens.CreateToken(c.Request.Context(), tenantID, req.ProjectID, req.Name, role, principal.UserID)
		if err != nil {
			c.String(http.StatusInternalServerError, "create token failed")
			return
		}

		// token.Plaintext is only ever returned here, once.
		c.JSON(http.StatusCreated, token)
	}
}

func revokeTokenHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		tenantID := c.Param("tenantID")
		if !sameTenant(c, tenantID) {
			return
		}

		if err := deps.Tokens.RevokeToken(c.Request.Context(), tenantID, c.Param("tokenID")); err != nil {
			c.String(http.StatusInternalServerError, "revoke failed")
			return
		}
		c.AbortWithStatus(http.StatusNoContent)
	}
}

func tenantUsageHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		tenantID := c.Param("tenantID")
		if !sameTenant(c, tenantID) {
			return
		}

		counters, err := deps.Usage.TenantUsage(c.Request.Context(), tenantID)
		if err != nil {
			c.String(http.StatusInternalServerError, "usage lookup failed")
			return
		}
		c.JSON(http.StatusOK, counters)
	}
}

// createOrgTenantHandler creates a tenant within an existing organization —
// self-serve, unlike creating an organization itself, which stays
// bootstrap-only (see cmd/cachegate/main.go's bootstrap), same reasoning
// as tenant creation not being self-serve before organizations existed.
func createOrgTenantHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		orgID := c.Param("orgID")
		if !sameOrg(c, orgID) {
			return
		}

		var req createTenantRequest
		if err := c.ShouldBindJSON(&req); err != nil {
			c.String(http.StatusBadRequest, "invalid request body")
			return
		}

		tenant, err := deps.Tenancy.CreateTenant(c.Request.Context(), orgID, req.Name, req.Slug)
		if err != nil {
			c.String(http.StatusInternalServerError, "create tenant failed")
			return
		}
		c.JSON(http.StatusCreated, tenant)
	}
}

func getOrgSettingsHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		orgID := c.Param("orgID")
		if !sameOrg(c, orgID) {
			return
		}

		organization, err := deps.Org.GetOrganization(c.Request.Context(), orgID)
		if err != nil {
			c.String(http.StatusInternalServerError, "organization lookup failed")
			return
		}
		c.JSON(http.StatusOK, organization.Settings)
	}
}

func putOrgSettingsHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		orgID := c.Param("orgID")
		if !sameOrg(c, orgID) {
			return
		}

		var req settingsRequest
		if err := c.ShouldBindJSON(&req); err != nil {
			c.String(http.StatusBadRequest, "invalid request body")
			return
		}
		if err := deps.Org.SetSettings(c.Request.Context(), orgID, req.Settings); err != nil {
			c.String(http.StatusInternalServerError, "set organization settings failed")
			return
		}
		c.AbortWithStatus(http.StatusNoContent)
	}
}

// getTenantSettingsHandler returns the tenant's *effective* settings — its
// own settings with the organization's value winning per key on conflict.
// See tenancy.EffectiveSettings.
func getTenantSettingsHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		tenantID := c.Param("tenantID")
		if !sameTenant(c, tenantID) {
			return
		}

		effective, err := tenancy.EffectiveSettings(c.Request.Context(), deps.Tenancy, deps.Org, tenantID)
		if err != nil {
			c.String(http.StatusInternalServerError, "settings lookup failed")
			return
		}
		c.JSON(http.StatusOK, effective)
	}
}

// putTenantSettingsHandler sets the tenant's own settings — not what
// GET returns, which is the effective (organization-overridden) view.
func putTenantSettingsHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		tenantID := c.Param("tenantID")
		if !sameTenant(c, tenantID) {
			return
		}

		var req settingsRequest
		if err := c.ShouldBindJSON(&req); err != nil {
			c.String(http.StatusBadRequest, "invalid request body")
			return
		}
		if err := deps.Tenancy.SetTenantSettings(c.Request.Context(), tenantID, req.Settings); err != nil {
			c.String(http.StatusInternalServerError, "set tenant settings failed")
			return
		}
		c.AbortWithStatus(http.StatusNoContent)
	}
}

func createUpstreamHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		tenantID := c.Param("tenantID")
		if !sameTenant(c, tenantID) {
			return
		}

		var req createUpstreamRequest
		if err := c.ShouldBindJSON(&req); err != nil {
			c.String(http.StatusBadRequest, "invalid request body")
			return
		}
		if req.Ecosystem != "docker" && req.Ecosystem != "helm" {
			c.String(http.StatusBadRequest, "ecosystem must be docker or helm")
			return
		}
		if !isValidHostname(req.Hostname) {
			c.String(http.StatusBadRequest, "hostname is required and must not contain whitespace or a scheme/path")
			return
		}
		if !hostnameQuotaOK(c, deps, tenantID) {
			return
		}

		up, err := deps.Upstreams.CreateUpstream(c.Request.Context(), tenantID, req.Name, req.Hostname, req.UpstreamHost, req.Ecosystem)
		if errors.Is(err, upstream.ErrHostnameTaken) {
			c.String(http.StatusConflict, "hostname already in use")
			return
		}
		if err != nil {
			c.String(http.StatusInternalServerError, "create upstream failed")
			return
		}
		c.JSON(http.StatusCreated, up)
	}
}

func listUpstreamsHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		tenantID := c.Param("tenantID")
		if !sameTenant(c, tenantID) {
			return
		}

		ups, err := deps.Upstreams.ListUpstreams(c.Request.Context(), tenantID)
		if err != nil {
			c.String(http.StatusInternalServerError, "list upstreams failed")
			return
		}
		c.JSON(http.StatusOK, ups)
	}
}

func deleteUpstreamHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		tenantID := c.Param("tenantID")
		if !sameTenant(c, tenantID) {
			return
		}

		if err := deps.Upstreams.DeleteUpstream(c.Request.Context(), tenantID, c.Param("upstreamID")); err != nil {
			c.String(http.StatusInternalServerError, "delete upstream failed")
			return
		}
		c.AbortWithStatus(http.StatusNoContent)
	}
}

// isValidHostname does a coarse "looks like a hostname" check — not full
// RFC 1035 validation, just enough to catch an obviously wrong value
// early (empty, a full URL, whitespace), same posture as bucket.go's
// isValidRoleARN.
func isValidHostname(host string) bool {
	if host == "" || len(host) > 253 {
		return false
	}
	return !strings.ContainsAny(host, " \t\n/:@")
}

// hostnameQuotaOK reports whether tenantID may claim one more hostname —
// an oci_upstreams mirror or a helm_registries virtual registry — without
// exceeding tenant.MaxUpstreams. The two share one quota because they
// share one hostname-claim ledger (registry_hostname_claims): a tenant
// with a cap of 3 shouldn't be able to get 3 mirrors *and* 3 virtual
// registries by exploiting the fact that they're different tables.
// Writes a 403 and returns false if the tenant is already at its limit.
// deps.Upstreams/deps.HelmRegistries being nil (a caller that hasn't
// wired one in) counts as zero rows from that store rather than erroring
// — see NewHostRouter's own "nil store means unused" convention.
func hostnameQuotaOK(c *gin.Context, deps Deps, tenantID string) bool {
	ctx := c.Request.Context()
	tenant, err := deps.Tenancy.GetTenant(ctx, tenantID)
	if err != nil {
		c.String(http.StatusInternalServerError, "tenant lookup failed")
		return false
	}
	// A zero MaxUpstreams reads as "no cap configured" rather than "may
	// create none" — every real tenant row has a real, positive default
	// (see the organizations migration), so 0 only ever comes from a
	// fake/test Tenant that doesn't care about quotas.
	if tenant.MaxUpstreams <= 0 {
		return true
	}

	count := 0
	if deps.Upstreams != nil {
		ups, err := deps.Upstreams.ListUpstreams(ctx, tenantID)
		if err != nil {
			c.String(http.StatusInternalServerError, "upstream list failed")
			return false
		}
		count += len(ups)
	}
	if deps.HelmRegistries != nil {
		regs, err := deps.HelmRegistries.ListRegistries(ctx, tenantID)
		if err != nil {
			c.String(http.StatusInternalServerError, "helm registry list failed")
			return false
		}
		count += len(regs)
	}

	if count >= tenant.MaxUpstreams {
		c.String(http.StatusForbidden, "tenant has reached its upstream/helm-registry limit (%d)", tenant.MaxUpstreams)
		return false
	}
	return true
}

// createCredentialHandler upserts the tenant's credential for one
// ecosystem (or, for docker/helm, one specific tenant-configured
// upstream) — see internal/credential and the architecture doc. The
// secret is never echoed back; the response is the same metadata-only
// shape ListCredentials returns.
func createCredentialHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		tenantID := c.Param("tenantID")
		if !sameTenant(c, tenantID) {
			return
		}

		var req createCredentialRequest
		if err := c.ShouldBindJSON(&req); err != nil {
			c.String(http.StatusBadRequest, "invalid request body")
			return
		}
		if !credentialedEcosystems[req.Ecosystem] {
			c.String(http.StatusBadRequest, "ecosystem must be one of: npm, pypi, nuget, go, cargo, maven, docker, helm")
			return
		}
		if (req.Ecosystem == "docker" || req.Ecosystem == "helm") == (req.UpstreamID == "") {
			c.String(http.StatusBadRequest, "upstream_id is required for docker/helm and must be empty for every other ecosystem")
			return
		}
		if req.Scheme != "bearer" && req.Scheme != "basic" && req.Scheme != "raw" {
			c.String(http.StatusBadRequest, "scheme must be bearer, basic, or raw")
			return
		}
		if req.Secret == "" {
			c.String(http.StatusBadRequest, "secret is required")
			return
		}

		cred, err := deps.Credentials.SetCredential(c.Request.Context(), tenantID, req.Ecosystem, req.UpstreamID, req.Scheme, req.Username, req.Secret)
		if err != nil {
			c.String(http.StatusInternalServerError, "set credential failed")
			return
		}
		c.JSON(http.StatusCreated, cred)
	}
}

func listCredentialsHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		tenantID := c.Param("tenantID")
		if !sameTenant(c, tenantID) {
			return
		}

		creds, err := deps.Credentials.ListCredentials(c.Request.Context(), tenantID)
		if err != nil {
			c.String(http.StatusInternalServerError, "list credentials failed")
			return
		}
		c.JSON(http.StatusOK, creds)
	}
}

func deleteCredentialHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		tenantID := c.Param("tenantID")
		if !sameTenant(c, tenantID) {
			return
		}

		err := deps.Credentials.DeleteCredential(c.Request.Context(), tenantID, c.Param("credentialID"))
		if errors.Is(err, credential.ErrNotFound) {
			c.String(http.StatusNotFound, "credential not found")
			return
		}
		if err != nil {
			c.String(http.StatusInternalServerError, "delete credential failed")
			return
		}
		c.AbortWithStatus(http.StatusNoContent)
	}
}
