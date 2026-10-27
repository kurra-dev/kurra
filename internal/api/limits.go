package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/planlimit"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

// effectiveTenantLimits are the ceilings a tenant create or restore must
// fit. A license that sets a tenant limit replaces the deployment's ceiling
// with an organization one. 0 is unlimited.
func effectiveTenantLimits(ctx context.Context, deps Deps, organizationID string) (tenancy.TenantLimits, error) {
	if deps.Entitlement != nil {
		limits, err := deps.Entitlement.LimitsFor(ctx, organizationID)
		if err != nil {
			return tenancy.TenantLimits{}, fmt.Errorf("entitlement lookup: %w", err)
		}
		if limits.MaxTenants > 0 {
			return tenancy.TenantLimits{Organization: limits.MaxTenants}, nil
		}
	}
	return tenancy.TenantLimits{Deployment: deps.Ceilings.MaxTenants}, nil
}

// effectiveMaxTenants is the number of live tenants the organization may
// hold: the license's limit when it sets one, else the deployment's ceiling.
// 0 is unlimited.
func effectiveMaxTenants(ctx context.Context, deps Deps, organizationID string) (int, error) {
	limits, err := effectiveTenantLimits(ctx, deps, organizationID)
	if err != nil {
		return 0, err
	}
	if limits.Organization > 0 {
		return limits.Organization, nil
	}
	return limits.Deployment, nil
}

// effectiveMaxHosted is the tenant's active hosted-registry ceiling: the
// license's when it sets one, else the deployment's. 0 is unlimited.
func effectiveMaxHosted(ctx context.Context, deps Deps, organizationID string) (int, error) {
	if deps.Entitlement != nil {
		limits, err := deps.Entitlement.LimitsFor(ctx, organizationID)
		if err != nil {
			return 0, fmt.Errorf("entitlement lookup: %w", err)
		}
		if limits.MaxHostedRegistries > 0 {
			return limits.MaxHostedRegistries, nil
		}
	}
	return deps.Ceilings.MaxHostedRegistries, nil
}

// effectiveMaxRegistryHostnames is the number of custom hostnames a registry
// may hold: the license's when it sets one, else the deployment's. 0 is
// unlimited.
func effectiveMaxRegistryHostnames(ctx context.Context, deps Deps, organizationID string) (int, error) {
	if deps.Entitlement != nil {
		limits, err := deps.Entitlement.LimitsFor(ctx, organizationID)
		if err != nil {
			return 0, fmt.Errorf("entitlement lookup: %w", err)
		}
		if limits.MaxRegistryHostnames > 0 {
			return limits.MaxRegistryHostnames, nil
		}
	}
	return deps.Ceilings.MaxRegistryHostnames, nil
}

// effectiveMaxMirrors is the tenant's active-mirror ceiling: the license's
// when it sets one, else the deployment's. 0 is unlimited.
func effectiveMaxMirrors(ctx context.Context, deps Deps, organizationID string) (int, error) {
	if deps.Entitlement != nil {
		limits, err := deps.Entitlement.LimitsFor(ctx, organizationID)
		if err != nil {
			return 0, fmt.Errorf("entitlement lookup: %w", err)
		}
		if limits.MaxMirrors > 0 {
			return limits.MaxMirrors, nil
		}
	}
	return deps.Ceilings.MaxMirrors, nil
}

// WriteLimitError answers a plan-limit failure from the store and reports
// whether err was one: a full limit is 403 quota_exceeded, a contended lock
// is 503. message, when given, replaces the default text of a full limit.
// Every handler that writes through a planlimit-guarded store maps its error
// here rather than writing quota_exceeded itself.
func WriteLimitError(c *gin.Context, err error, message ...string) bool {
	if errors.Is(err, planlimit.ErrBusy) {
		c.Header("Retry-After", "1")
		WriteError(c, http.StatusServiceUnavailable, CodeInternalError, "the request could not be completed right now, retry shortly")
		return true
	}
	var le *planlimit.Error
	if !errors.As(err, &le) {
		return false
	}
	text := limitText(le)
	if len(message) > 0 && message[0] != "" {
		text = message[0]
	}
	WriteError(c, http.StatusForbidden, CodeQuotaExceeded, text)
	return true
}

func limitText(le *planlimit.Error) string {
	switch le.Resource {
	case planlimit.DeploymentTenants:
		return fmt.Sprintf("this deployment has reached its tenant limit (%d); more tenants need an enterprise license", le.Limit)
	case planlimit.Tenants:
		return fmt.Sprintf("organization has reached its tenant limit (%d)", le.Limit)
	case planlimit.Mirrors:
		return fmt.Sprintf("tenant has reached its mirror limit (%d); more mirrors need an enterprise license", le.Limit)
	case planlimit.HostedRegistries:
		return fmt.Sprintf("tenant has reached its hosted registry limit (%d); more hosted registries need an enterprise license", le.Limit)
	case planlimit.RegistryHostnames:
		return fmt.Sprintf("registry has reached its custom hostname limit (%d); more hostnames need an enterprise license", le.Limit)
	case planlimit.Members:
		return fmt.Sprintf("organization has reached its member limit (%d of %d seats used)", le.Used, le.Limit)
	}
	return fmt.Sprintf("plan limit reached (%d)", le.Limit)
}
