package api

import (
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/tenancy"
)

// validateMinAgeSettings rejects a settings write whose min-age values are
// malformed and, for a tenant write, any looser than the organization's —
// writing a 422 and returning false. tenantID is empty for an organization
// write. Fails open on a lookup error, like validateSeverityFloors.
func validateMinAgeSettings(c *gin.Context, deps Deps, tenantID string, settings map[string]any) bool {
	issues := tenancy.ValidateMinAgeSettings(settings)
	if len(issues) == 0 && tenantID != "" && deps.Tenancy != nil && deps.Org != nil {
		if tenant, err := deps.Tenancy.GetTenant(c.Request.Context(), tenantID); err == nil {
			if organization, err := deps.Org.GetOrganization(c.Request.Context(), tenant.OrganizationID); err == nil {
				issues = tenancy.ValidateMinAgeFloors(settings, organization.Settings)
			}
		}
	}
	if len(issues) == 0 {
		return true
	}
	details := make([]FieldError, len(issues))
	for i, v := range issues {
		details[i] = FieldError{Field: v.Key, Message: v.Message}
	}
	WriteError(c, http.StatusUnprocessableEntity, CodeValidationError,
		"one or more minimum release age settings are not allowed", details...)
	return false
}
