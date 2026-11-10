package api

import (
	"net/http"
	"slices"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/registries"
)

// validateDeliveryModeSetting rejects a tenant or organization settings write
// whose delivery_mode isn't one of the delivery modes. Registries that set no
// delivery_mode of their own inherit it. Writes a 422 and returns false on
// rejection.
func validateDeliveryModeSetting(c *gin.Context, settings map[string]any) bool {
	v, set := settings[registries.SettingDeliveryMode]
	if !set {
		return true
	}
	if m, ok := v.(string); ok && registries.ValidDeliveryMode(m) {
		return true
	}
	message := "must be one of " + registries.DeliveryProxy + ", " + registries.DeliveryRedirect
	WriteError(c, http.StatusUnprocessableEntity, CodeValidationError, registries.SettingDeliveryMode+" "+message,
		FieldError{Field: registries.SettingDeliveryMode, Message: message})
	return false
}

// deliveryCapabilitiesHandler lists what the redirect delivery mode can do
// for every ecosystem and kind of registry.
//
// @Summary		List delivery capabilities
// @Description	Any authenticated principal. For every ecosystem, kind and addressing (helm has a classic, path-addressed
// @Description	form and an OCI, hostname-addressed one): whether a registry can use delivery_mode "redirect", which
// @Description	routes redirect, what always streams through kurra, and the warnings to read before choosing redirect.
// @Tags			registries
// @Produce		json
// @Security		BearerAuth
// @Success		200	{object}	deliveryCapabilitiesResponse
// @Router			/api/v1/delivery-capabilities [get]
func deliveryCapabilitiesHandler() gin.HandlerFunc {
	resp := deliveryCapabilitiesResponse{Data: registries.DeliveryCapabilities()}
	return func(c *gin.Context) {
		c.JSON(http.StatusOK, resp)
	}
}

type deliveryCapabilitiesResponse struct {
	Data []registries.DeliveryCapabilityEntry `json:"data"`
} //@name DeliveryCapabilities

// auditDeliveryMode records a registry's own delivery_mode changing. before
// is the zero Registry for a new registry, which is recorded only when it
// sets a mode other than the proxy default; an update is recorded only when
// the value actually changes, including to or from unset (inherit).
func auditDeliveryMode(c *gin.Context, deps Deps, before, after registries.Registry) {
	was, wasSet := registries.DeliveryMode(before.Settings)
	now, nowSet := registries.DeliveryMode(after.Settings)
	if before.ID == "" && (!nowSet || now == registries.DeliveryProxy) {
		return
	}
	if was == now && wasSet == nowSet {
		return
	}
	ch := audit.Changes{}
	ch.Set(registries.SettingDeliveryMode, deliveryModeValue(was, wasSet), deliveryModeValue(now, nowSet))
	recordRegistryAudit(c, deps, audit.ActionRegistryDeliveryMode, after, ch.Apply(nil))
}

// deliveryModeValue is a registry's own delivery_mode for an audit value:
// null when it sets none and inherits.
func deliveryModeValue(mode string, set bool) any {
	if !set {
		return nil
	}
	return mode
}

// settingsAuditMetadata adds a settings write's audit context to m: the keys
// it sets and removes, and each value that changed from before to after.
func settingsAuditMetadata(m, before, after, set map[string]any, removed []string) map[string]any {
	keys := make([]string, 0, len(set))
	for k := range set {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	if m == nil {
		m = map[string]any{}
	}
	m["keys"] = keys
	if len(removed) > 0 {
		m["removed"] = removed
	}
	ch := audit.Changes{}
	settingsChanges(ch, "", before, after)
	return ch.Apply(m)
}
