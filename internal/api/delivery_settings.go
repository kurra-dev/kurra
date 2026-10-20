package api

import (
	"net/http"
	"slices"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/tenancy"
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
	value := now
	if !nowSet {
		value = "inherit"
	}
	recordRegistryAudit(c, deps, audit.ActionRegistryDeliveryMode, after, " "+registries.SettingDeliveryMode+"="+value)
}

// settingsAuditDetail names the keys a settings write sets, and the
// delivery_mode it sets, for the settings-update audit event.
func settingsAuditDetail(settings map[string]any) string {
	keys := make([]string, 0, len(settings))
	for k := range settings {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	detail := "keys=" + strings.Join(keys, ",")
	if m, ok := registries.DeliveryMode(settings); ok {
		detail += " " + registries.SettingDeliveryMode + "=" + m
	}
	if v, ok := settings[tenancy.FloorExceptionsKey].(string); ok {
		detail += " " + tenancy.FloorExceptionsKey + "=" + v
	}
	if v, ok := settings[tenancy.MinAgeFirstSeenKey].(string); ok {
		detail += " " + tenancy.MinAgeFirstSeenKey + "=" + v
	}
	return detail
}
