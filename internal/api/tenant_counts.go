package api

import (
	"context"
	"errors"
	"log/slog"
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/rbac"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/tenancy"
	"github.com/kurra-dev/kurra/internal/upstreamcred"
)

// tenantCountsResponse is how many of each thing the tenant has, for the console's
// menu. A field is left out when the caller may not read that list, or when its
// count is unavailable.
type tenantCountsResponse struct {
	// Mirrors is the active mirror registries.
	Mirrors *int `json:"mirrors,omitempty"`
	// Hosted is the active hosted registries.
	Hosted *int `json:"hosted,omitempty"`
	// Credentials is the upstream credentials.
	Credentials *int `json:"credentials,omitempty"`
	// Members is the tenant's members.
	Members *int `json:"members,omitempty"`
	// Tokens is the live API tokens.
	Tokens *int `json:"tokens,omitempty"`
} //@name TenantCounts

// getTenantCountsHandler answers the counts the console's menu shows.
//
// @Summary		Count a tenant's registries, credentials, members and tokens
// @Description	Requires the `tenants:read` permission on `tenant_id`, held by every system role. Each count is
// @Description	returned only to a caller who holds the permission to list it (`registries:read`,
// @Description	`credentials:read`, `users:read`, `service_principals:read` for the token count), so the endpoint reveals nothing the lists would
// @Description	not. A count that cannot be read is left out rather than failing the request. The counts are exact
// @Description	and cost one query each, which is why the console asks here instead of listing.
// @Tags			tenants
// @Produce		json
// @Security		BearerAuth
// @Param			tenant_id	path	string	true	"Tenant ID"
// @Success		200	{object}	tenantCountsResponse
// @Failure		403	{object}	ErrorEnvelope	"forbidden: tenant mismatch, or insufficient permission"
// @Router			/api/v1/tenants/{tenant_id}/counts [get]
func getTenantCountsHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		tenantID := c.Param("tenant_id")
		if !SameAdminTenant(c, tenantID) {
			return
		}
		ctx := c.Request.Context()
		principal := PrincipalFrom(c)
		can := func(perm rbac.Permission) bool { return HasPermission(principal, perm) }

		var resp tenantCountsResponse
		if can(rbac.PermissionRegistriesRead) && deps.Registries != nil {
			resp.Mirrors = countOf(ctx, "mirrors", func() (int, error) {
				return deps.Registries.CountActive(ctx, tenantID, registries.KindMirror)
			})
			resp.Hosted = countOf(ctx, "hosted registries", func() (int, error) {
				return deps.Registries.CountActive(ctx, tenantID, registries.KindHosted)
			})
		}
		if can(rbac.PermissionCredentialsRead) && deps.UpstreamCredentials != nil {
			resp.Credentials = countOf(ctx, "credentials", func() (int, error) {
				page, err := deps.UpstreamCredentials.List(ctx, tenantID, upstreamcred.ListFilter{Limit: 1})
				return page.Total, err
			})
		}
		if counter, ok := deps.Tenancy.(tenancy.MemberCounter); ok && can(rbac.PermissionUsersRead) {
			resp.Members = countOf(ctx, "members", func() (int, error) {
				return counter.CountMembers(ctx, tenantID)
			})
		}
		if counter, ok := deps.Tokens.(auth.TokenCounter); ok && can(rbac.PermissionServicePrincipalsRead) {
			resp.Tokens = countOf(ctx, "tokens", func() (int, error) {
				return counter.CountTokens(ctx, tenantID)
			})
		}
		c.JSON(http.StatusOK, resp)
	}
}

// countOf runs one count. A failure is logged and the field is left out: the counts
// are decoration, and one failing source must not take the others down.
func countOf(ctx context.Context, what string, count func() (int, error)) *int {
	n, err := count()
	if err != nil {
		if !errors.Is(err, auth.ErrCountUnsupported) {
			slog.WarnContext(ctx, "tenant count unavailable", "what", what, "err", err)
		}
		return nil
	}
	return &n
}
