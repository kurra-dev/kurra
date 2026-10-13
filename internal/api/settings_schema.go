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
