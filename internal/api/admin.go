package api

import (
	"errors"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"

	_ "github.com/kurra-dev/kurra/internal/auth" // for swag's @Success auth.Token annotation only
	"github.com/kurra-dev/kurra/internal/credential"
	"github.com/kurra-dev/kurra/internal/tenancy"
	"github.com/kurra-dev/kurra/internal/upstream"
	_ "github.com/kurra-dev/kurra/internal/usage" // for swag's @Success usage.Counters annotation only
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
	// UserID optionally attributes the minted token to a tenancy.User
	// created via POST .../users, instead of the calling principal (the
	// default when empty, unchanged from before this field existed).
	// Must belong to tenantID. This is how a multi-admin tenant issues an
	// accountable token to a specific person — and, in the enterprise
	// build, the only way (short of enterprise/sso) an organization ever
	// gets a real, UserID-bearing token to grant its first org-level
	// role to. See enterprise/orgrbac's package doc.
	UserID string `json:"user_id,omitempty"`
}

type createTenantUserRequest struct {
	Email string `json:"email"`
}

// createProjectHandler creates a project under an existing tenant. Tenant
// creation itself isn't exposed over HTTP — see the architecture doc.
//
// @Summary		Create a project
// @Description	Requires RoleAdmin on tenantID.
// @Tags			admin
// @Security		BearerAuth
// @Param			tenantID	path	string				true	"Tenant ID"
// @Param			body		body	createProjectRequest	true	"Project name/slug"
// @Success		201	{object}	tenancy.Project
// @Failure		400	{string}	string	"invalid request body"
// @Failure		500	{string}	string	"create project failed"
// @Router			/api/v1/tenants/{tenantID}/projects [post]
func createProjectHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		tenantID := c.Param("tenantID")
		if !SameTenant(c, tenantID) {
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

// createTokenHandler mints a new API token for a tenant/project.
//
// @Summary		Create an API token
// @Description	Requires RoleAdmin on tenantID. The plaintext token is returned exactly
// @Description	once, in this response — it is never retrievable again afterward. Attributed
// @Description	to the calling principal by default, or to user_id (see POST .../users) when set.
// @Tags			admin
// @Security		BearerAuth
// @Param			tenantID	path	string				true	"Tenant ID"
// @Param			body		body	createTokenRequest	true	"Token name/project/role/user_id"
// @Success		201	{object}	auth.Token
// @Failure		400	{string}	string	"invalid request body, bad role, or user_id not found / not in this tenant"
// @Failure		500	{string}	string	"create token failed"
// @Router			/api/v1/tenants/{tenantID}/tokens [post]
func createTokenHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		tenantID := c.Param("tenantID")
		if !SameTenant(c, tenantID) {
			return
		}

		var req createTokenRequest
		if err := c.ShouldBindJSON(&req); err != nil {
			c.String(http.StatusBadRequest, "invalid request body")
			return
		}
		role := tenancy.Role(req.Role)
		if role != tenancy.RoleAdmin && role != tenancy.RoleSecurityManager && role != tenancy.RoleMember && role != tenancy.RoleReadOnly {
			c.String(http.StatusBadRequest, "role must be admin, security_manager, member, or read_only")
			return
		}

		ctx := c.Request.Context()
		createdBy := PrincipalFrom(c).UserID
		if req.UserID != "" {
			user, err := deps.Tenancy.GetUser(ctx, req.UserID)
			if errors.Is(err, tenancy.ErrNotFound) {
				c.String(http.StatusBadRequest, "user_id not found")
				return
			}
			if err != nil {
				c.String(http.StatusInternalServerError, "user lookup failed")
				return
			}
			if user.TenantID != tenantID {
				c.String(http.StatusBadRequest, "user_id does not belong to this tenant")
				return
			}
			createdBy = user.ID
		}

		token, err := deps.Tokens.CreateToken(ctx, tenantID, req.ProjectID, req.Name, role, createdBy)
		if err != nil {
			c.String(http.StatusInternalServerError, "create token failed")
			return
		}

		// token.Plaintext is only ever returned here, once.
		c.JSON(http.StatusCreated, token)
	}
}

// createTenantUserHandler creates a tenancy.User under tenantID — the
// piece that was missing for admin-minted tokens to ever be attributed
// to a real person: without this, every token minted via
// createTokenHandler above (and, transitively, everyone bootstrapped
// from the original bootstrap-admin token) has always carried an empty
// UserID, since createTokenHandler's default is to attribute to the
// calling principal. Pair with POST .../tokens' user_id field to mint
// that person an actual token afterward.
//
// @Summary		Create a tenant user
// @Description	Requires RoleAdmin on tenantID. Does not itself create a token or send
// @Description	an invitation — pair with POST .../tokens' user_id to mint one for them.
// @Tags			admin
// @Security		BearerAuth
// @Param			tenantID	path	string						true	"Tenant ID"
// @Param			body		body	createTenantUserRequest	true	"User email"
// @Success		201	{object}	tenancy.User
// @Failure		400	{string}	string	"invalid request body"
// @Failure		500	{string}	string	"create user failed"
// @Router			/api/v1/tenants/{tenantID}/users [post]
func createTenantUserHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		tenantID := c.Param("tenantID")
		if !SameTenant(c, tenantID) {
			return
		}

		var req createTenantUserRequest
		if err := c.ShouldBindJSON(&req); err != nil {
			c.String(http.StatusBadRequest, "invalid request body")
			return
		}
		if req.Email == "" {
			c.String(http.StatusBadRequest, "email is required")
			return
		}

		user, err := deps.Tenancy.CreateUser(c.Request.Context(), tenantID, req.Email)
		if err != nil {
			c.String(http.StatusInternalServerError, "create user failed")
			return
		}
		c.JSON(http.StatusCreated, user)
	}
}

// revokeTokenHandler revokes an existing API token.
//
// @Summary		Revoke an API token
// @Description	Requires RoleAdmin on tenantID.
// @Tags			admin
// @Security		BearerAuth
// @Param			tenantID	path	string	true	"Tenant ID"
// @Param			tokenID		path	string	true	"Token ID"
// @Success		204	"no body"
// @Failure		500	{string}	string	"revoke failed"
// @Router			/api/v1/tenants/{tenantID}/tokens/{tokenID} [delete]
func revokeTokenHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		tenantID := c.Param("tenantID")
		if !SameTenant(c, tenantID) {
			return
		}

		if err := deps.Tokens.RevokeToken(c.Request.Context(), tenantID, c.Param("tokenID")); err != nil {
			c.String(http.StatusInternalServerError, "revoke failed")
			return
		}
		c.AbortWithStatus(http.StatusNoContent)
	}
}

// tenantUsageHandler returns the tenant's usage counters.
//
// @Summary		Get tenant usage
// @Description	Requires RoleReadOnly on tenantID.
// @Tags			admin
// @Security		BearerAuth
// @Param			tenantID	path	string	true	"Tenant ID"
// @Success		200	{object}	usage.Counters
// @Failure		500	{string}	string	"usage lookup failed"
// @Router			/api/v1/tenants/{tenantID}/usage [get]
func tenantUsageHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		tenantID := c.Param("tenantID")
		if !SameTenant(c, tenantID) {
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
// bootstrap-only (see cmd/kurra/main.go's bootstrap), same reasoning
// as tenant creation not being self-serve before organizations existed.
//
// @Summary		Create a tenant
// @Description	Requires RoleAdmin on orgID. Creating an organization itself isn't
// @Description	self-serve — see the architecture doc's bootstrap section.
// @Tags			admin
// @Security		BearerAuth
// @Param			orgID	path	string					true	"Organization ID"
// @Param			body	body	createTenantRequest	true	"Tenant name/slug"
// @Success		201	{object}	tenancy.Tenant
// @Failure		400	{string}	string	"invalid request body"
// @Failure		500	{string}	string	"create tenant failed"
// @Router			/api/v1/organizations/{orgID}/tenants [post]
func createOrgTenantHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		orgID := c.Param("orgID")
		if !sameOrg(c, deps, orgID, tenancy.OrgRoleOwner) {
			return
		}

		var req createTenantRequest
		if err := c.ShouldBindJSON(&req); err != nil {
			c.String(http.StatusBadRequest, "invalid request body")
			return
		}

		ctx := c.Request.Context()
		organization, err := deps.Org.GetOrganization(ctx, orgID)
		if err != nil {
			c.String(http.StatusInternalServerError, "organization lookup failed")
			return
		}
		limit := organization.MaxTenants
		if deps.Entitlement != nil {
			limits, err := deps.Entitlement.LimitsFor(ctx, orgID)
			if err != nil {
				c.String(http.StatusInternalServerError, "entitlement lookup failed")
				return
			}
			if limits.MaxTenants > 0 {
				limit = limits.MaxTenants
			}
		}
		if limit > 0 {
			count, err := deps.Tenancy.CountTenantsForOrg(ctx, orgID)
			if err != nil {
				c.String(http.StatusInternalServerError, "tenant count failed")
				return
			}
			if count >= limit {
				c.String(http.StatusForbidden, "organization has reached its tenant limit (%d)", limit)
				return
			}
		}

		tenant, err := deps.Tenancy.CreateTenant(ctx, orgID, req.Name, req.Slug)
		if err != nil {
			c.String(http.StatusInternalServerError, "create tenant failed")
			return
		}
		c.JSON(http.StatusCreated, tenant)
	}
}

// getOrgSettingsHandler returns the organization's own settings.
//
// @Summary		Get organization settings
// @Description	Requires RoleReadOnly on orgID.
// @Tags			admin
// @Security		BearerAuth
// @Param			orgID	path	string	true	"Organization ID"
// @Success		200	{object}	map[string]interface{}
// @Failure		500	{string}	string	"organization lookup failed"
// @Router			/api/v1/organizations/{orgID}/settings [get]
func getOrgSettingsHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		orgID := c.Param("orgID")
		if !sameOrg(c, deps, orgID, tenancy.OrgRoleMember) {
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

// putOrgSettingsHandler sets the organization's own settings.
//
// @Summary		Set organization settings
// @Description	Requires RoleAdmin on orgID.
// @Tags			admin
// @Security		BearerAuth
// @Param			orgID	path	string				true	"Organization ID"
// @Param			body	body	settingsRequest	true	"Settings map"
// @Success		204	"no body"
// @Failure		400	{string}	string	"invalid request body"
// @Failure		500	{string}	string	"set organization settings failed"
// @Router			/api/v1/organizations/{orgID}/settings [put]
func putOrgSettingsHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		orgID := c.Param("orgID")
		if !sameOrg(c, deps, orgID, tenancy.OrgRoleOwner) {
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

// getTenantSettingsHandler returns the tenant's effective settings.
//
// @Summary		Get tenant settings
// @Description	Requires RoleReadOnly on tenantID. Returns the *effective* settings —
// @Description	the tenant's own settings with the organization's value winning per key
// @Description	on conflict; see tenancy.EffectiveSettings.
// @Tags			admin
// @Security		BearerAuth
// @Param			tenantID	path	string	true	"Tenant ID"
// @Success		200	{object}	map[string]interface{}
// @Failure		500	{string}	string	"settings lookup failed"
// @Router			/api/v1/tenants/{tenantID}/settings [get]
func getTenantSettingsHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		tenantID := c.Param("tenantID")
		if !SameTenant(c, tenantID) {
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

// putTenantSettingsHandler sets the tenant's own settings.
//
// @Summary		Set tenant settings
// @Description	Requires RoleAdmin on tenantID. Sets the tenant's own settings, not the
// @Description	organization-merged view GET returns.
// @Tags			admin
// @Security		BearerAuth
// @Param			tenantID	path	string				true	"Tenant ID"
// @Param			body		body	settingsRequest	true	"Settings map"
// @Success		204	"no body"
// @Failure		400	{string}	string	"invalid request body"
// @Failure		500	{string}	string	"set tenant settings failed"
// @Router			/api/v1/tenants/{tenantID}/settings [put]
func putTenantSettingsHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		tenantID := c.Param("tenantID")
		if !SameTenant(c, tenantID) {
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

// createUpstreamHandler configures a tenant's OCI (Docker/Helm) mirror upstream.
//
// @Summary		Create an upstream mirror
// @Description	Requires RoleAdmin on tenantID. ecosystem must be "docker" or "helm" — the
// @Description	only ecosystems dispatched by hostname (see internal/api/oci.go); every
// @Description	other ecosystem has one fixed upstream per tenant, configured only via
// @Description	credentials, not this endpoint. Counts against the tenant's shared
// @Description	upstream/helm-registry hostname quota (tenant.MaxUpstreams).
// @Tags			admin
// @Security		BearerAuth
// @Param			tenantID	path	string					true	"Tenant ID"
// @Param			body		body	createUpstreamRequest	true	"Upstream config"
// @Success		201	{object}	upstream.Upstream
// @Failure		400	{string}	string	"invalid request body, bad ecosystem, or bad hostname"
// @Failure		403	{string}	string	"tenant has reached its upstream/helm-registry limit"
// @Failure		409	{string}	string	"hostname already in use"
// @Failure		500	{string}	string	"create upstream failed"
// @Router			/api/v1/tenants/{tenantID}/upstreams [post]
func createUpstreamHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		tenantID := c.Param("tenantID")
		if !SameTenant(c, tenantID) {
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
		if !IsValidHostname(req.Hostname) {
			c.String(http.StatusBadRequest, "hostname is required and must not contain whitespace or a scheme/path")
			return
		}
		if !HostnameQuotaOK(c, deps, tenantID) {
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

// listUpstreamsHandler lists a tenant's configured OCI mirror upstreams.
//
// @Summary		List upstream mirrors
// @Description	Requires RoleReadOnly on tenantID.
// @Tags			admin
// @Security		BearerAuth
// @Param			tenantID	path	string	true	"Tenant ID"
// @Success		200	{array}		upstream.Upstream
// @Failure		500	{string}	string	"list upstreams failed"
// @Router			/api/v1/tenants/{tenantID}/upstreams [get]
func listUpstreamsHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		tenantID := c.Param("tenantID")
		if !SameTenant(c, tenantID) {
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

// deleteUpstreamHandler removes a tenant's configured OCI mirror upstream.
//
// @Summary		Delete an upstream mirror
// @Description	Requires RoleAdmin on tenantID.
// @Tags			admin
// @Security		BearerAuth
// @Param			tenantID	path	string	true	"Tenant ID"
// @Param			upstreamID	path	string	true	"Upstream ID"
// @Success		204	"no body"
// @Failure		500	{string}	string	"delete upstream failed"
// @Router			/api/v1/tenants/{tenantID}/upstreams/{upstreamID} [delete]
func deleteUpstreamHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		tenantID := c.Param("tenantID")
		if !SameTenant(c, tenantID) {
			return
		}

		if err := deps.Upstreams.DeleteUpstream(c.Request.Context(), tenantID, c.Param("upstreamID")); err != nil {
			c.String(http.StatusInternalServerError, "delete upstream failed")
			return
		}
		c.AbortWithStatus(http.StatusNoContent)
	}
}

// IsValidHostname does a coarse "looks like a hostname" check — not full
// RFC 1035 validation, just enough to catch an obviously wrong value
// early (empty, a full URL, whitespace), same posture as bucket.go's
// isValidRoleARN.
func IsValidHostname(host string) bool {
	if host == "" || len(host) > 253 {
		return false
	}
	return !strings.ContainsAny(host, " \t\n/:@")
}

// HostnameQuotaOK reports whether tenantID may claim one more hostname —
// an oci_upstreams mirror or a helm_registries virtual registry — without
// exceeding tenant.MaxUpstreams. The two share one quota because they
// share one hostname-claim ledger (registry_hostname_claims): a tenant
// with a cap of 3 shouldn't be able to get 3 mirrors *and* 3 virtual
// registries by exploiting the fact that they're different tables.
// Writes a 403 and returns false if the tenant is already at its limit.
// deps.Upstreams/deps.HelmRegistries being nil (a caller that hasn't
// wired one in) counts as zero rows from that store rather than erroring
// — see NewHostRouter's own "nil store means unused" convention.
func HostnameQuotaOK(c *gin.Context, deps Deps, tenantID string) bool {
	ctx := c.Request.Context()
	tenant, err := deps.Tenancy.GetTenant(ctx, tenantID)
	if err != nil {
		c.String(http.StatusInternalServerError, "tenant lookup failed")
		return false
	}
	// A zero MaxUpstreams reads as "no cap configured" rather than "may
	// create none" — every real tenant row has a real, positive default
	// (see the organizations migration), so 0 only ever comes from a
	// fake/test Tenant that doesn't care about quotas. A license's own
	// limit (see internal/entitlement), when offered, overrides the row's
	// configured value the same way — this is what makes MaxUpstreams
	// licensable rather than just a fixed per-tenant setting.
	limit := tenant.MaxUpstreams
	if deps.Entitlement != nil {
		limits, err := deps.Entitlement.LimitsFor(ctx, tenant.OrganizationID)
		if err != nil {
			c.String(http.StatusInternalServerError, "entitlement lookup failed")
			return false
		}
		if limits.MaxUpstreams > 0 {
			limit = limits.MaxUpstreams
		}
	}
	if limit <= 0 {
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
		n, err := deps.HelmRegistries.CountRegistries(ctx, tenantID)
		if err != nil {
			c.String(http.StatusInternalServerError, "helm registry count failed")
			return false
		}
		count += n
	}

	if count >= limit {
		c.String(http.StatusForbidden, "tenant has reached its upstream/helm-registry limit (%d)", limit)
		return false
	}
	return true
}

// createCredentialHandler upserts the tenant's credential for one
// ecosystem (or, for docker/helm, one specific tenant-configured
// upstream) — see internal/credential and the architecture doc.
//
// @Summary		Set an upstream credential
// @Description	Requires RoleAdmin on tenantID. The secret is write-only — never echoed
// @Description	back, here or by GET; the response is metadata only.
// @Tags			admin
// @Security		BearerAuth
// @Param			tenantID	path	string						true	"Tenant ID"
// @Param			body		body	createCredentialRequest	true	"Credential"
// @Success		201	{object}	credential.Credential
// @Failure		400	{string}	string	"invalid request body, bad ecosystem/scheme, or missing secret/upstream_id"
// @Failure		500	{string}	string	"set credential failed"
// @Router			/api/v1/tenants/{tenantID}/credentials [post]
func createCredentialHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		tenantID := c.Param("tenantID")
		if !SameTenant(c, tenantID) {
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

// listCredentialsHandler lists a tenant's configured upstream credentials.
//
// @Summary		List upstream credentials
// @Description	Requires RoleReadOnly on tenantID. Secrets are never included.
// @Tags			admin
// @Security		BearerAuth
// @Param			tenantID	path	string	true	"Tenant ID"
// @Success		200	{array}		credential.Credential
// @Failure		500	{string}	string	"list credentials failed"
// @Router			/api/v1/tenants/{tenantID}/credentials [get]
func listCredentialsHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		tenantID := c.Param("tenantID")
		if !SameTenant(c, tenantID) {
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

// deleteCredentialHandler removes a tenant's upstream credential.
//
// @Summary		Delete an upstream credential
// @Description	Requires RoleAdmin on tenantID.
// @Tags			admin
// @Security		BearerAuth
// @Param			tenantID		path	string	true	"Tenant ID"
// @Param			credentialID	path	string	true	"Credential ID"
// @Success		204	"no body"
// @Failure		404	{string}	string	"credential not found"
// @Failure		500	{string}	string	"delete credential failed"
// @Router			/api/v1/tenants/{tenantID}/credentials/{credentialID} [delete]
func deleteCredentialHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		tenantID := c.Param("tenantID")
		if !SameTenant(c, tenantID) {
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
