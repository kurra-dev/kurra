package api

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

var errTokenStoreNoExpiry = errors.New("api: token store does not support expiring tokens")

// issueUserToken mints a user API token, applying the tenant's effective
// token_max_lifetime_days policy (org ceiling, tenant may go lower). With
// no policy set the token never expires. Fails closed — never mints a
// non-expiring token — when a policy is set but can't be applied.
func issueUserToken(ctx context.Context, deps Deps, tenantID, name string, role tenancy.Role, createdBy string) (auth.Token, error) {
	if deps.Tenancy == nil || deps.Org == nil {
		return deps.Tokens.CreateToken(ctx, tenantID, name, role, createdBy)
	}
	settings, err := tenancy.EffectiveSettings(ctx, deps.Tenancy, deps.Org, tenantID)
	if err != nil {
		return auth.Token{}, err
	}
	maxLifetime, ok := tenancy.TokenMaxLifetime(settings)
	if !ok {
		return deps.Tokens.CreateToken(ctx, tenantID, name, role, createdBy)
	}
	expirer, ok := deps.Tokens.(auth.TokenExpirer)
	if !ok {
		return auth.Token{}, errTokenStoreNoExpiry
	}
	return expirer.CreateTokenWithExpiry(ctx, tenantID, name, role, createdBy, time.Now().Add(maxLifetime))
}

// validateTokenLifetimeSetting rejects a settings write whose
// token_max_lifetime_days isn't a positive number, and — for a tenant
// write — one above the organization's ceiling. tenantID is empty for an
// organization write. Writes a 422 and returns false on rejection; fails
// open on a lookup error, like validateSeverityFloors.
func validateTokenLifetimeSetting(c *gin.Context, deps Deps, tenantID string, settings map[string]any) bool {
	if !tenancy.ValidateTokenLifetimeSetting(settings) {
		WriteError(c, http.StatusUnprocessableEntity, CodeValidationError, "token_max_lifetime_days must be a positive number",
			FieldError{Field: tenancy.TokenMaxLifetimeDaysKey, Message: "must be a positive number"})
		return false
	}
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
	if ceiling, violated := tenancy.ValidateTokenCeiling(settings, organization.Settings); violated {
		WriteError(c, http.StatusUnprocessableEntity, CodeValidationError,
			"token_max_lifetime_days exceeds your organization's ceiling",
			FieldError{Field: tenancy.TokenMaxLifetimeDaysKey, Message: "must be at most " + formatDays(ceiling) + " — your organization requires it"})
		return false
	}
	return true
}

func formatDays(d float64) string { return strconv.FormatFloat(d, 'f', -1, 64) + " days" }
