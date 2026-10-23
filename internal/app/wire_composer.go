package app

import (
	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/composerhosted"
	"github.com/kurra-dev/kurra/internal/pendingreaper"
	"github.com/kurra-dev/kurra/internal/registries"
)

// wireComposer builds the handler for a tenant's own published Composer
// packages. The admin upload checks the hosted-registry entitlement per
// request. Composer has no public write protocol, so the write side is an
// admin-API route.
func wireComposer(e *hostedEnv) hostedWiring {
	h := &composerhosted.Handler{
		Store:          e.Stores.Composer,
		Gateway:        e.Gateway,
		Usage:          e.Usage,
		Governance:     e.governance(),
		Entitlement:    e.Entitlement,
		Reservations:   e.Reservations,
		EverHosted:     e.MirrorDenier,
		Guardrail:      e.guardrail,
		MaxUploadBytes: e.Cfg.PublishLimits.Composer,
		BaseURL:        e.PublicBaseURL,
	}

	// Removes pending hosted-Composer version rows that crashed uploads left
	// behind. No entitlement check.
	registerPendingReaper(e.Jobs, composerReaperArgs{}, composerReaperSpec, []pendingreaper.Source{composerReaperSource(e.Stores.Composer)},
		e.Gateway.TenantStorage, e.Audit, e.Cfg.ComposerPendingGrace, e.Cfg.ComposerReaperInterval, e.Meter)

	return hostedWiring{
		Eco:     registries.Composer,
		Handler: h,
		Prober:  &composerhosted.Prober{Registries: e.Registries, Gateway: e.Gateway, Client: e.UpstreamClient, Cache: e.Catalog},
		Routes: func(_ *gin.Engine, admin *gin.RouterGroup, d api.Deps) {
			h.RegisterRoutes(admin, d.Registries)
		},
		Attach: func(d *api.Deps) { d.ComposerHosted = h },
	}
}
