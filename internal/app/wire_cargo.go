package app

import (
	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/cargohosted"
	"github.com/kurra-dev/kurra/internal/pendingreaper"
	"github.com/kurra-dev/kurra/internal/registries"
)

// wireCargo builds the handler for a tenant's own published Cargo crates.
// Publishing checks the hosted-registry entitlement per request.
func wireCargo(e *hostedEnv) hostedWiring {
	h := &cargohosted.Handler{
		Store:           e.Stores.Cargo,
		Gateway:         e.Gateway,
		Usage:           e.Usage,
		Entitlement:     e.Entitlement,
		Governance:      e.governance(),
		Reservations:    e.Reservations,
		EverHosted:      e.MirrorDenier,
		MirrorDenier:    e.MirrorDenier,
		Guardrail:       e.guardrail,
		MaxPublishBytes: e.Cfg.PublishLimits.Cargo,
	}

	// Removes pending hosted-Cargo version rows that crashed publishes left
	// behind. No entitlement check.
	registerPendingReaper(e.Jobs, cargoReaperArgs{}, cargoReaperSpec, []pendingreaper.Source{cargoReaperSource(e.Stores.Cargo)},
		e.Gateway.TenantStorage, e.Audit, e.Cfg.CargoPendingGrace, e.Cfg.CargoReaperInterval, e.Meter)

	return hostedWiring{
		Eco:     registries.Cargo,
		Handler: h,
		Prober:  &cargohosted.Prober{Registries: e.Registries, Gateway: e.Gateway, Client: e.UpstreamClient, Cache: e.Catalog},
		Routes: func(_ *gin.Engine, admin *gin.RouterGroup, d api.Deps) {
			h.RegisterRoutes(admin, d.Registries)
		},
		Attach: func(d *api.Deps) { d.CargoHosted = h },
	}
}
