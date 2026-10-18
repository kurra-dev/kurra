package api

import (
	"log/slog"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/settings"
)

// unknownSettingsHeader lists the keys of a write that kurra does not define.
const unknownSettingsHeader = "X-Kurra-Unknown-Settings"

// validateTenantOrgOnlySettings refuses a tenant settings write that carries a
// key only an organization may set (settings.IsOrgOnly). Such a key decides
// whether an organization-level floor is met, so a tenant writing it would
// defeat the floor; EffectiveSettings also strips it from the tenant layer, but
// this gives the tenant admin a clear 422 instead of a silently-ignored write.
// Runs only in the tenant settings handler — the org handler accepts these.
// See the 2026-10-18 security audit Finding 2.
func validateTenantOrgOnlySettings(c *gin.Context, set map[string]any) bool {
	var details []FieldError
	for k := range set {
		if settings.IsOrgOnly(k) {
			details = append(details, FieldError{Field: k, Message: "can be set only at the organization level"})
		}
	}
	if len(details) > 0 {
		WriteError(c, http.StatusUnprocessableEntity, CodeValidationError, "these settings can be set only at the organization level", details...)
		return false
	}
	return true
}

// validateSettingsSchema refuses a settings write whose values have the wrong
// type or fall outside a setting's allowed values, and whose keys look like
// misspellings of known ones: each would be stored and never read. A key that is
// nowhere near a known one is accepted, logged and reported in a response
// header, so keys a deployment stores for itself keep working. It writes a 422
// and returns false on refusal.
//
// It runs after the validators for individual settings, which keep their own
// messages and rules (floors, bounds, entitlements); this covers what is left.
// It also reports, without refusing, an override for an ecosystem its control
// does not cover (see warnUncoveredSettings).
func validateSettingsSchema(c *gin.Context, set map[string]any) bool {
	problems, unknown := settings.Check(set)
	if len(problems) > 0 {
		details := make([]FieldError, len(problems))
		for i, p := range problems {
			details[i] = FieldError{Field: p.Key, Message: p.Message}
		}
		WriteError(c, http.StatusUnprocessableEntity, CodeValidationError, problems[0].Key+" "+problems[0].Message, details...)
		return false
	}
	if len(unknown) > 0 {
		slog.WarnContext(c.Request.Context(), "settings write stored keys kurra does not define", "keys", unknown)
		c.Header(unknownSettingsHeader, strings.Join(unknown, ","))
	}
	warnUncoveredSettings(c, set)
	return true
}
