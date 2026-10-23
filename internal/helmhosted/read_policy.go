package helmhosted

import (
	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/registry"
)

// classicReadAllowed applies the tenant's disabled ecosystems and the manual
// governance overrides to a classic chart download, answering a refusal.
func (h *Handler) classicReadAllowed(c *gin.Context, reg registries.Registry, name, version string) bool {
	gw := h.cfg.Gateway
	if gw == nil {
		return true
	}
	ctx := c.Request.Context()
	principal := api.PrincipalFrom(c)
	if gw.Settings != nil {
		if settings, err := gw.Settings.EffectiveSettings(ctx, principal.TenantID); err == nil && cache.IsEcosystemDisabled(settings, string(reg.Ecosystem)) {
			api.WriteEcosystemDisabled(c, registry.Artifact{Ecosystem: string(reg.Ecosystem)})
			return false
		}
	}
	art := registry.Artifact{Ecosystem: string(reg.Ecosystem), Name: name, Version: version}
	return !api.WriteBlocklistRefusal(c, art, gw.CheckBlocklist(ctx, principal, art))
}
