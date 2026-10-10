package api

import (
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/tenancy"
)

// validateSignatureSettings rejects a settings write whose registry
// signature values are malformed and, for a tenant write, any looser than
// the organization's — writing a 422 and returning false. tenantID is empty
// for an organization write. Fails open on a lookup error, like
// validateMinAgeSettings.
func validateSignatureSettings(c *gin.Context, deps Deps, tenantID string, settings map[string]any) bool {
	issues := append(tenancy.ValidateSignatureSettings(settings), tenancy.ValidateAttestationSettings(settings)...)
	if len(issues) == 0 && tenantID != "" && deps.Tenancy != nil && deps.Org != nil {
		if tenant, err := deps.Tenancy.GetTenant(c.Request.Context(), tenantID); err == nil {
			if organization, err := deps.Org.GetOrganization(c.Request.Context(), tenant.OrganizationID); err == nil {
				issues = append(tenancy.ValidateSignatureFloors(settings, organization.Settings), tenancy.ValidateAttestationFloors(settings, organization.Settings)...)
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
		"one or more registry signature settings are not allowed", details...)
	return false
}
