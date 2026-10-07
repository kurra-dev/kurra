package helmhosted

import (
	"errors"
	"log/slog"
	"net/http"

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
		if settings, err := gw.Settings.EffectiveSettings(ctx, principal.TenantID); err == nil && cache.IsEcosystemDisabled(settings, reg.Ecosystem) {
			c.String(http.StatusForbidden, "kurra: %s is disabled for this tenant\n", reg.Ecosystem)
			return false
		}
	}
	var blocked *cache.ErrArtifactBlocked
	art := registry.Artifact{Ecosystem: reg.Ecosystem, Name: name, Version: version}
	if err := gw.CheckBlocklist(ctx, principal, art); errors.As(err, &blocked) {
		slog.WarnContext(ctx, "hosted chart blocked by policy", "name", name, "version", version, "decision", blocked.Verdict.Decision)
		c.String(http.StatusUnavailableForLegalReasons, blocked.Error())
		return false
	}
	return true
}
