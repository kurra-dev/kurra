package api

import (
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/tenancy"
)

// validateAdvisorySeveritySetting rejects a tenant or organization settings
// write whose advisory_block_severity is not a severity that can be a block
// threshold. An unrecognised value would otherwise be stored silently and
// left to whatever the evaluator does with a threshold it can't rank. Writes
// a 422 and returns false on rejection.
func validateAdvisorySeveritySetting(c *gin.Context, settings map[string]any) bool {
	v, set := settings[tenancy.AdvisoryBlockSeverityKey]
	if !set {
		return true
	}
	if s, ok := v.(string); ok && tenancy.ValidSeverity(s) {
		return true
	}
	message := "must be one of " + strings.Join(tenancy.SeverityLevels(), ", ")
	WriteError(c, http.StatusUnprocessableEntity, CodeValidationError, tenancy.AdvisoryBlockSeverityKey+" "+message,
		FieldError{Field: tenancy.AdvisoryBlockSeverityKey, Message: message})
	return false
}

// validateSeverityFloors rejects a tenant settings write that would set
// one of tenancy's severityFloorKeys below the organization's floor for
// that key — writing a 422 and returning false if so. Without this, the
// browser's own SeveritySelect can't be the only place this is
// enforced: an API caller writing directly would get a silent no-op
// instead (floorMergeSeverity pulls the value back up to the floor on
// every subsequent read/evaluation anyway) with nothing telling them
// their write didn't stick — see tenancy.ValidateSeverityFloors' own
// doc. Fails open — skips validation — when the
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
