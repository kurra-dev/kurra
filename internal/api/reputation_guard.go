package api

import (
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/tenancy"
)

// validateReputationFloor rejects a tenant settings write whose reputation
// action is looser than the organization's, writing a 422 and returning
// false. Fails open on a lookup error, like validateMinAgeSettings.
func validateReputationFloor(c *gin.Context, deps Deps, tenantID string, settings map[string]any) bool {
	if tenantID == "" || deps.Tenancy == nil || deps.Org == nil {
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
	key, message, ok := tenancy.ValidateReputationFloor(settings, organization.Settings)
	if ok {
		return true
	}
	WriteError(c, http.StatusUnprocessableEntity, CodeValidationError,
		"the reputation action is looser than your organization allows", FieldError{Field: key, Message: message})
	return false
}
