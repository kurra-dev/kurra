package app

import (
	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/pendingreaper"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/rubygemshosted"
)

// wireRubyGems builds the handler for a tenant's own pushed gems. Pushes check
// the hosted-registry entitlement per request. `gem push` is a real client
// protocol, so the admin routes only manage what was pushed.
func wireRubyGems(e *hostedEnv) hostedWiring {
	h := &rubygemshosted.Handler{
		Store:        e.Stores.RubyGems,
		Gateway:      e.Gateway,
		Usage:        e.Usage,
		Entitlement:  e.Entitlement,
		Governance:   e.governance(),
		Reservations: e.Reservations,
		EverHosted:   e.MirrorDenier,
		Guardrail:    e.guardrail,
		MaxPushBytes: e.Cfg.PublishLimits.RubyGems,
	}

	// Removes pending hosted-RubyGems version rows that crashed pushes left
	// behind. No entitlement check.
	registerPendingReaper(e.Jobs, rubygemsReaperArgs{}, rubygemsReaperSpec, []pendingreaper.Source{rubygemsReaperSource(e.Stores.RubyGems)},
		e.Gateway.TenantStorage, e.Audit, e.Cfg.RubyGemsPendingGrace, e.Cfg.RubyGemsReaperInterval, e.Meter)

	return hostedWiring{
		Eco:     registries.RubyGems,
		Handler: h,
		Prober:  &rubygemshosted.Prober{Registries: e.Registries, Gateway: e.Gateway, Client: e.UpstreamClient, Cache: e.Catalog},
		Routes: func(_ *gin.Engine, admin *gin.RouterGroup, d api.Deps) {
			h.RegisterRoutes(admin, d.Registries)
		},
		Attach: func(d *api.Deps) { d.RubyGemsHosted = h },
	}
}
