package api

import (
	"errors"
	"log/slog"
	"math"
	"net/http"
	"slices"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/org"
	"github.com/kurra-dev/kurra/internal/rbac"
	"github.com/kurra-dev/kurra/internal/settings"
)

// Bounds of the workload identity exchange-token lifetime, in seconds. The
// exchange itself falls back to 900 on an unset or out-of-range value.
const (
	workloadIdentityTTLKey    = settings.KeyWorkloadIdentityTTLSeconds
	workloadIdentityTTLMinSec = 60
	workloadIdentityTTLMaxSec = 3600
)

// validateWorkloadIdentityTTLSetting rejects a workload_identity_token_ttl_seconds
// that is not a whole number of seconds from 60 to 3600. Writes a 422 naming
// the field and returns false on rejection.
func validateWorkloadIdentityTTLSetting(c *gin.Context, settings map[string]any) bool {
	v, set := settings[workloadIdentityTTLKey]
	if !set || v == nil {
		return true
	}
	var seconds float64
	switch n := v.(type) {
	case float64:
		seconds = n
	case int:
		seconds = float64(n)
	case int64:
		seconds = float64(n)
	default:
		seconds = math.NaN()
	}
	if math.IsNaN(seconds) || seconds != math.Trunc(seconds) ||
		seconds < workloadIdentityTTLMinSec || seconds > workloadIdentityTTLMaxSec {
		message := "must be a whole number of seconds from 60 to 3600"
		WriteError(c, http.StatusUnprocessableEntity, CodeValidationError, workloadIdentityTTLKey+" "+message,
			FieldError{Field: workloadIdentityTTLKey, Message: message})
		return false
	}
	return true
}

// splitSettingsPatch separates a patch into the keys to set and the keys to
// remove (those with a null value).
func splitSettingsPatch(patch map[string]any) (set map[string]any, remove []string) {
	set = make(map[string]any, len(patch))
	for k, v := range patch {
		if v == nil {
			remove = append(remove, k)
			continue
		}
		set[k] = v
	}
	slices.Sort(remove)
	return set, remove
}

// patchOrgSettingsHandler merges a partial settings map into the
// organization's settings.
//
// @Summary		Patch organization settings
// @Description	Requires the `org_settings:write` permission on `org_id`, held by the owner organization role.
// @Description	Merges `settings` into the organization's settings: a key present is set, a key with a null value is
// @Description	removed, a key absent is left untouched. Unlike PUT, writers of different keys cannot overwrite each other.
// @Description	Known keys are validated like PUT; `workload_identity_token_ttl_seconds` must be a whole number from 60 to 3600.
// @Description	Responds with the settings as stored. Changes are audited with the keys set and removed.
// @Tags			organizations
// @Accept			json
// @Produce		json
// @Security		BearerAuth
// @Param			org_id	path	string				true	"Organization ID"
// @Param			body	body	settingsRequest	true	"Settings to merge; null removes a key"
// @Success		200	{object}	map[string]interface{}
// @Failure		400	{object}	ErrorEnvelope	"bad_request: malformed body"
// @Failure		403	{object}	ErrorEnvelope	"forbidden"
// @Failure		404	{object}	ErrorEnvelope	"not_found"
// @Failure		422	{object}	ErrorEnvelope	"validation_error: an invalid setting value"
// @Failure		500	{object}	ErrorEnvelope	"internal_error"
// @Router			/api/v1/organizations/{org_id}/settings [patch]
func patchOrgSettingsHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		orgID := c.Param("org_id")
		if !RequireOrgPermission(c, orgID, rbac.PermissionOrgSettingsWrite) {
			return
		}

		var req settingsRequest
		if !BindJSON(c, &req) {
			return
		}
		if req.Settings == nil {
			WriteError(c, http.StatusBadRequest, CodeBadRequest, "invalid request body")
			return
		}
		set, remove := splitSettingsPatch(req.Settings)
		if !validateTokenLifetimeSetting(c, deps, "", set) || !validateDeliveryModeSetting(c, set) ||
			!validateAdvisorySeveritySetting(c, set) ||
			!validateMinAgeSettings(c, deps, "", set) || !validateSignatureSettings(c, deps, "", set) ||
			!validateWorkloadIdentityTTLSetting(c, set) ||
			!validateSessionLifetimeSettings(c, deps, set) ||
			!validateSettingsSchema(c, set) {
			return
		}

		ctx := c.Request.Context()
		previous, err := deps.Org.GetOrganization(ctx, orgID)
		if errors.Is(err, org.ErrNotFound) {
			WriteError(c, http.StatusNotFound, CodeNotFound, "organization not found")
			return
		}
		if err != nil {
			WriteInternalError(c, err, "organization lookup")
			return
		}
		merged, err := patchOrgSettings(c, deps, orgID, set, remove)
		if errors.Is(err, org.ErrNotFound) {
			WriteError(c, http.StatusNotFound, CodeNotFound, "organization not found")
			return
		}
		if err != nil {
			WriteInternalError(c, err, "patch organization settings")
			return
		}
		if deps.SettingsInvalidator != nil {
			deps.SettingsInvalidator.InvalidateAll()
		}

		if deps.Audit != nil {
			event := newAuditEvent(c, audit.ActionOrganizationSettingsUpdate)
			event.Metadata = settingsAuditMetadata(event.Metadata, previous.Settings, merged, set, remove)
			event.TenantID = ""
			event.OrganizationID = orgID
			if err := deps.Audit.Record(ctx, event); err != nil {
				slog.WarnContext(ctx, "audit record failed", "err", err)
			}
		}
		if merged == nil {
			merged = map[string]any{}
		}
		c.JSON(http.StatusOK, merged)
	}
}

// patchOrgSettings applies the merge atomically when the store can, and
// read-modify-write otherwise.
func patchOrgSettings(c *gin.Context, deps Deps, orgID string, set map[string]any, remove []string) (map[string]any, error) {
	ctx := c.Request.Context()
	if p, ok := deps.Org.(org.SettingsPatcher); ok {
		return p.PatchSettings(ctx, orgID, set, remove)
	}
	organization, err := deps.Org.GetOrganization(ctx, orgID)
	if err != nil {
		return nil, err
	}
	merged := make(map[string]any, len(organization.Settings)+len(set))
	for k, v := range organization.Settings {
		merged[k] = v
	}
	for _, k := range remove {
		delete(merged, k)
	}
	for k, v := range set {
		merged[k] = v
	}
	if err := deps.Org.SetSettings(ctx, orgID, merged); err != nil {
		return nil, err
	}
	return merged, nil
}
