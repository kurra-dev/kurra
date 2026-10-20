package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/planlimit"
)

// effectiveMaxTenants is the organization's tenant ceiling: its own row
// value, replaced by the license's when that is set. 0 is unlimited.
func effectiveMaxTenants(ctx context.Context, deps Deps, organizationID string) (int, error) {
	organization, err := deps.Org.GetOrganization(ctx, organizationID)
	if err != nil {
		return 0, fmt.Errorf("organization lookup: %w", err)
	}
	limit := organization.MaxTenants
	if deps.Entitlement != nil {
		limits, err := deps.Entitlement.LimitsFor(ctx, organizationID)
		if err != nil {
			return 0, fmt.Errorf("entitlement lookup: %w", err)
		}
		if limits.MaxTenants > 0 {
			limit = limits.MaxTenants
		}
	}
	return limit, nil
}

// effectiveMaxMirrors is the tenant's active-mirror ceiling: the lower of
// its own non-zero value and the license's. 0 is unlimited.
func effectiveMaxMirrors(ctx context.Context, deps Deps, organizationID, tenantID string) (int, error) {
	limit := 0
	if deps.Tenancy != nil {
		tenant, err := deps.Tenancy.GetTenant(ctx, tenantID)
		if err != nil {
			return 0, fmt.Errorf("tenant lookup: %w", err)
		}
		limit = tenant.MaxUpstreams
	}
	if deps.Entitlement != nil {
		limits, err := deps.Entitlement.LimitsFor(ctx, organizationID)
		if err != nil {
			return 0, fmt.Errorf("entitlement lookup: %w", err)
		}
		if limits.MaxUpstreams > 0 && (limit <= 0 || limits.MaxUpstreams < limit) {
			limit = limits.MaxUpstreams
		}
	}
	return limit, nil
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
	case planlimit.Tenants:
		return fmt.Sprintf("organization has reached its tenant limit (%d)", le.Limit)
	case planlimit.Upstreams:
		return fmt.Sprintf("tenant has reached its upstream limit (%d)", le.Limit)
	case planlimit.Members:
		return fmt.Sprintf("organization has reached its member limit (%d of %d seats used)", le.Used, le.Limit)
	}
	return fmt.Sprintf("plan limit reached (%d)", le.Limit)
}
