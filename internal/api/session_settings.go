package api

import (
	"math"
	"net/http"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/session"
)

// validateSessionLifetimeSettings rejects a tenant or organization settings
// write whose session lifetimes are not a number of minutes between one and
// the deployment's own limit (KURRA_SESSION_MAX_LIFETIME and
// KURRA_SESSION_IDLE_TIMEOUT): a tenant or organization may shorten the
// sessions of its members, not lengthen them. A null value unsets the key.
// It returns false after writing the response.
func validateSessionLifetimeSettings(c *gin.Context, deps Deps, settings map[string]any) bool {
	for _, k := range []struct {
		key     string
		ceiling time.Duration
	}{
		{session.SettingMaxLifetimeMinutesKey, deps.SessionMaxLifetime},
		{session.SettingIdleTimeoutMinutesKey, deps.SessionIdleTimeout},
	} {
		v, present := settings[k.key]
		if !present || v == nil {
			continue
		}
		minutes, ok := v.(float64)
		if !ok || math.IsNaN(minutes) || minutes < 1 {
			WriteError(c, http.StatusUnprocessableEntity, CodeValidationError, k.key+" must be a number of minutes, at least 1",
				FieldError{Field: k.key, Message: "must be a number of minutes, at least 1"})
			return false
		}
		if k.ceiling > 0 && minutes*float64(time.Minute) > float64(k.ceiling) {
			limit := strconv.FormatFloat(k.ceiling.Minutes(), 'f', -1, 64)
			WriteError(c, http.StatusUnprocessableEntity, CodeValidationError, k.key+" exceeds this deployment's limit",
				FieldError{Field: k.key, Message: "must be at most " + limit + " minutes, the limit this deployment sets"})
			return false
		}
	}
	return true
}
