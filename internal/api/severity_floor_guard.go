package api

import (
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/tenancy"
)

// validateSeverityFloors rejects a tenant settings write that would set
// one of tenancy's severityFloorKeys below the organization's floor for
// that key — writing a 422 and returning false if so, same shape as
// validateUpstreamOverrideSettings (ssrf_guard.go). Without this, the
// browser's own SeveritySelect can't be the only place this is
// enforced: an API caller writing directly would get a silent no-op
// instead (floorMergeSeverity pulls the value back up to the floor on
// every subsequent read/evaluation anyway) with nothing telling them
// their write didn't stick — see tenancy.ValidateSeverityFloors' own
// doc. Fails open — skips validation, same posture as
// IsDefaultNpmUpstream's settings-lookup error handling — when the
// tenant or its organization can't be resolved, rather than blocking an
// otherwise-valid write over a lookup hiccup unrelated to what the
// caller is trying to do. Tenant-side only: there's no floor above an
// organization's own floor for putOrgSettingsHandler to check against.
func validateSeverityFloors(c *gin.Context, deps Deps, tenantID string, settings map[string]any) bool {
	if deps.Tenancy == nil || deps.Org == nil {
		return true
	}
	tenant, err := deps.Tenancy.GetTenant(c.Request.Context(), tenantID)
	if err != nil {
		return true
	}
	organization, err := deps.Org.GetOrganization(c.Request.Context(), tenant.OrganizationID)
	if err != nil {
		return true
	}

	violations := tenancy.ValidateSeverityFloors(settings, organization.Settings)
	if len(violations) == 0 {
		return true
	}

	details := make([]FieldError, len(violations))
	for i, v := range violations {
		details[i] = FieldError{
			Field:   v.Key,
			Message: "must be at least " + v.Floor + " — your organization requires it",
		}
	}
	WriteError(c, http.StatusUnprocessableEntity, CodeValidationError,
		"one or more values are below your organization's required severity floor", details...)
	return false
}
