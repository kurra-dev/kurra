package app

import (
	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/gomodhosted"
	"github.com/kurra-dev/kurra/internal/pendingreaper"
	"github.com/kurra-dev/kurra/internal/registries"
)

// wireGoModule builds the handler for a tenant's own uploaded Go modules.
// Uploads check the hosted-registry entitlement per request. GOPROXY has no
// public write protocol, so the write side is an admin-API route.
func wireGoModule(e *hostedEnv) hostedWiring {
	h := &gomodhosted.Handler{
		Store:          e.Stores.Go,
		Gateway:        e.Gateway,
		Usage:          e.Usage,
		Governance:     e.governance(),
		Entitlement:    e.Entitlement,
		Reservations:   e.Reservations,
		EverHosted:     e.MirrorDenier,
		Guardrail:      e.guardrail,
		MaxUploadBytes: e.Cfg.PublishLimits.Go,
	}

	// Removes pending hosted-Go version rows that crashed uploads left behind.
	// No entitlement check.
	registerPendingReaper(e.Jobs, goReaperArgs{}, goReaperSpec, []pendingreaper.Source{goReaperSource(e.Stores.Go)},
		e.Gateway.TenantStorage, e.Audit, e.Cfg.GoPendingGrace, e.Cfg.GoReaperInterval, e.Meter)

	return hostedWiring{
		Eco:     registries.Go,
		Handler: h,
		Prober:  &gomodhosted.Prober{Registries: e.Registries, Gateway: e.Gateway, Client: e.UpstreamClient, Cache: e.Catalog},
		Routes: func(_ *gin.Engine, admin *gin.RouterGroup, d api.Deps) {
			h.RegisterRoutes(admin, d.Registries)
		},
		Attach: func(d *api.Deps) { d.GoModuleHosted = h },
	}
}
