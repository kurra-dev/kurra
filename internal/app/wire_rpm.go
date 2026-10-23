package app

import (
	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/pendingreaper"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/rpmhosted"
	signingkeyspg "github.com/kurra-dev/kurra/internal/signingkeys/postgres"
)

// wireRPM builds the handler for a tenant's own hosted RPM registries.
// Uploads and signature activation check the hosted-registry entitlement per
// request; reads never do. yum and dnf have no public write protocol, so the
// write side is an admin-API route.
func wireRPM(e *hostedEnv) hostedWiring {
	h := &rpmhosted.Handler{
		Store:          e.Stores.RPM,
		Gateway:        e.Gateway,
		Usage:          e.Usage,
		Keys:           signingkeyspg.New(e.Database),
		Entitlement:    e.Entitlement,
		Governance:     e.governance(),
		Reservations:   e.Reservations,
		EverHosted:     e.MirrorDenier,
		Guardrail:      e.guardrail,
		MaxUploadBytes: e.Cfg.PublishLimits.RPM,
	}

	// Removes pending hosted-RPM package rows that crashed uploads left
	// behind. No entitlement check.
	registerPendingReaper(e.Jobs, rpmReaperArgs{}, rpmReaperSpec, []pendingreaper.Source{rpmReaperSource(e.Stores.RPM)},
		e.Gateway.TenantStorage, e.Audit, e.Cfg.RPMPendingGrace, e.Cfg.RPMReaperInterval, e.Meter)

	return hostedWiring{
		Eco:     registries.RPM,
		Handler: h,
		Prober:  &rpmhosted.Prober{Registries: e.Registries, Gateway: e.Gateway, Client: e.UpstreamClient},
		Routes: func(_ *gin.Engine, admin *gin.RouterGroup, d api.Deps) {
			h.RegisterRoutes(admin, d.Registries)
		},
		Attach: func(d *api.Deps) { d.RPMHosted = h },
	}
}
