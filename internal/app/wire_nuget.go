package app

import (
	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/nugethosted"
	"github.com/kurra-dev/kurra/internal/pendingreaper"
	"github.com/kurra-dev/kurra/internal/registries"
)

// wireNuGet builds the handler for a tenant's own pushed NuGet packages.
// Pushes check the hosted-registry entitlement per request; NuGet's wire
// protocol unlists but does not remove; deprecation, removal, restore and
// purge have admin routes.
func wireNuGet(e *hostedEnv) hostedWiring {
	h := &nugethosted.Handler{
		Store:        e.Stores.NuGet,
		Gateway:      e.Gateway,
		Usage:        e.Usage,
		Governance:   e.governance(),
		Entitlement:  e.Entitlement,
		Reservations: e.Reservations,
		EverHosted:   e.MirrorDenier,
		Guardrail:    e.guardrail,
		MaxPushBytes: e.Cfg.PublishLimits.NuGet,
	}

	// Removes pending hosted-NuGet version rows that crashed pushes left
	// behind. No entitlement check.
	registerPendingReaper(e.Jobs, nugetReaperArgs{}, nugetReaperSpec, []pendingreaper.Source{nugetReaperSource(e.Stores.NuGet)},
		e.Gateway.TenantStorage, e.Audit, e.Cfg.NuGetPendingGrace, e.Cfg.NuGetReaperInterval, e.Meter)

	return hostedWiring{
		Eco:     registries.NuGet,
		Handler: h,
		Prober:  &nugethosted.Prober{Registries: e.Registries, Gateway: e.Gateway, Client: e.UpstreamClient, Cache: e.Catalog},
		Routes: func(_ *gin.Engine, admin *gin.RouterGroup, d api.Deps) {
			h.RegisterRoutes(admin, d.Registries)
		},
		Attach: func(d *api.Deps) { d.NuGetHosted = h },
	}
}
