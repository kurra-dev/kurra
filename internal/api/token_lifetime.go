package api

import (
	"context"
	"errors"
	"math"
	"net/http"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

var errTokenStoreNoExpiry = errors.New("api: token store does not support expiring tokens")

var errTokenStoreNoScopes = errors.New("api: token store does not support scoped tokens")

// errTokenLifetimeAboveCeiling is returned by issueUserTokenWithLifetime
// when the requested lifetime exceeds the effective maximum.
type errTokenLifetimeAboveCeiling struct{ ceilingDays float64 }

func (e errTokenLifetimeAboveCeiling) Error() string {
	return "api: requested token lifetime exceeds the ceiling of " + formatDays(e.ceilingDays)
}

// errTokenNeverAboveCeiling is returned when a token that never expires is
// requested while a ceiling is set.
type errTokenNeverAboveCeiling struct{ ceilingDays float64 }

func (e errTokenNeverAboveCeiling) Error() string {
	return "api: a token that never expires is not allowed under the ceiling of " + formatDays(e.ceilingDays)
}

// defaultTokenLifetimeDays is how long a token lives when its creator names
// no lifetime, unless a tenant or organization ceiling is lower.
const defaultTokenLifetimeDays = 90

// tokenLifetime is what a creator asks of a token's life. The zero value asks
// for the default.
type tokenLifetime struct {
	// Days is a whole number of days, at least 1.
	Days int
	// Never asks for a token that does not expire. Only allowed while no
	// ceiling is set.
	Never bool
}

// tokenLifetimeDefaults is the lifetime policy of a tenant's effective
// settings: the default, which is the smaller of defaultTokenLifetimeDays and
// the ceiling, and the ceiling itself when one is set.
func tokenLifetimeDefaults(settings map[string]any) (defaultDays, ceilingDays float64, capped bool) {
	ceilingDays, capped = tenancy.TokenMaxLifetimeDays(settings)
	defaultDays = defaultTokenLifetimeDays
	if capped && ceilingDays < defaultDays {
		defaultDays = ceilingDays
	}
	return defaultDays, ceilingDays, capped
}

// resolveTokenLifetime turns a requested lifetime into how long the token
// lives, zero meaning it never expires, or the error that refuses it. It is
// what issueUserTokenWithLifetime applies, exposed so a flow that mints the
// token later can refuse a bad request up front.
func resolveTokenLifetime(ctx context.Context, deps Deps, tenantID string, life tokenLifetime) (time.Duration, error) {
	defaultDays, ceiling, capped := float64(defaultTokenLifetimeDays), 0.0, false
	if deps.Tenancy != nil && deps.Org != nil {
		settings, err := tenancy.EffectiveSettings(ctx, deps.Tenancy, deps.Org, tenantID)
		if err != nil {
			return 0, err
		}
		defaultDays, ceiling, capped = tokenLifetimeDefaults(settings)
	}
	switch {
	case life.Never:
		if capped {
			return 0, errTokenNeverAboveCeiling{ceilingDays: ceiling}
		}
		return 0, nil
	case life.Days > 0:
		if capped && float64(life.Days) > ceiling {
			return 0, errTokenLifetimeAboveCeiling{ceilingDays: ceiling}
		}
		return time.Duration(life.Days) * 24 * time.Hour, nil
	}
	return time.Duration(defaultDays * float64(24*time.Hour)), nil
}

// issueUserToken mints a user API token that lives for the default lifetime:
// 90 days, or the tenant's effective token_max_lifetime_days (organization
// ceiling, tenant may go lower) when that is shorter.
func issueUserToken(ctx context.Context, deps Deps, tenantID, name string, role tenancy.Role, createdBy string, scope *auth.TokenScope) (auth.Token, error) {
	return issueUserTokenWithLifetime(ctx, deps, tenantID, name, role, createdBy, tokenLifetime{}, scope)
}

// issueUserTokenWithLifetime is issueUserToken with a requested lifetime. A
// request may shorten the default and may lengthen it up to the effective
// ceiling (errTokenLifetimeAboveCeiling beyond it). With no ceiling set any
// number of days is allowed, and so is a token that never expires; with one,
// asking for that is errTokenNeverAboveCeiling.
func issueUserTokenWithLifetime(ctx context.Context, deps Deps, tenantID, name string, role tenancy.Role, createdBy string, life tokenLifetime, scope *auth.TokenScope) (auth.Token, error) {
	lifetime, err := resolveTokenLifetime(ctx, deps, tenantID, life)
	if err != nil {
		return auth.Token{}, err
	}
	if scope != nil {
		creator, ok := deps.Tokens.(auth.ScopedTokenCreator)
		if !ok {
			return auth.Token{}, errTokenStoreNoScopes
		}
		var expiresAt *time.Time
		if lifetime != 0 {
			t := time.Now().Add(lifetime)
			expiresAt = &t
		}
		return creator.CreateScopedToken(ctx, tenantID, name, role, createdBy, expiresAt, *scope)
	}
	if lifetime == 0 {
		return deps.Tokens.CreateToken(ctx, tenantID, name, role, createdBy)
	}
	expirer, ok := deps.Tokens.(auth.TokenExpirer)
	if !ok {
		return auth.Token{}, errTokenStoreNoExpiry
	}
	return expirer.CreateTokenWithExpiry(ctx, tenantID, name, role, createdBy, time.Now().Add(lifetime))
}

// lifetimeFromRequest validates the lifetime fields of a create-token request
// and returns what they ask for, or writes a 422 and reports false. Both are
// optional; neither means the default lifetime.
func lifetimeFromRequest(c *gin.Context, expiresInDays *float64, never bool) (tokenLifetime, bool) {
	if never {
		if expiresInDays != nil {
			WriteError(c, http.StatusUnprocessableEntity, CodeValidationError, "never_expires cannot be combined with expires_in_days",
				FieldError{Field: "never_expires", Message: "cannot be combined with expires_in_days"})
			return tokenLifetime{}, false
		}
		return tokenLifetime{Never: true}, true
	}
	if expiresInDays == nil {
		return tokenLifetime{}, true
	}
	d := *expiresInDays
	if d < 1 || d != math.Trunc(d) || d > math.MaxInt32 {
		WriteError(c, http.StatusUnprocessableEntity, CodeValidationError, "expires_in_days must be a whole number of days, at least 1",
			FieldError{Field: "expires_in_days", Message: "must be a whole number of days, at least 1"})
		return tokenLifetime{}, false
	}
	return tokenLifetime{Days: int(d)}, true
}

// writeLifetimeError answers an issue error caused by the requested lifetime
// with a 422 and reports true; any other error is left to the caller.
func writeLifetimeError(c *gin.Context, err error) bool {
	var above errTokenLifetimeAboveCeiling
	if errors.As(err, &above) {
		WriteError(c, http.StatusUnprocessableEntity, CodeValidationError,
			"expires_in_days exceeds the maximum token lifetime",
			FieldError{Field: "expires_in_days", Message: "must be at most " + formatDays(above.ceilingDays)})
		return true
	}
	var never errTokenNeverAboveCeiling
	if errors.As(err, &never) {
		WriteError(c, http.StatusUnprocessableEntity, CodeValidationError,
			"tokens must expire: your organization or tenant sets a maximum lifetime",
			FieldError{Field: "never_expires", Message: "not allowed: tokens must expire within " + formatDays(never.ceilingDays)})
		return true
	}
	return false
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
