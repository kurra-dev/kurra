package app

import (
	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/apthosted"
	"github.com/kurra-dev/kurra/internal/registries"
	signingkeyspg "github.com/kurra-dev/kurra/internal/signingkeys/postgres"
)

// wireApt builds the handler for a tenant's own hosted apt registries.
// Uploads and signature activation check the hosted-registry entitlement per
// request; reads never do. apt has no push protocol, so the write side is an
// admin-API route.
func wireApt(e *hostedEnv) hostedWiring {
	h := &apthosted.Handler{
		Store:          e.Stores.Apt,
		Gateway:        e.Gateway,
		Usage:          e.Usage,
		Keys:           signingkeyspg.New(e.Database),
		Entitlement:    e.Entitlement,
		Governance:     e.governance(),
		Reservations:   e.Reservations,
		EverHosted:     e.MirrorDenier,
		Guardrail:      e.guardrail,
		MaxUploadBytes: e.Cfg.PublishLimits.Apt,
	}

	// Deletes the .deb files of hosted apt registries that no package
	// references. No entitlement check.
	newAptReaperExtension(e.Jobs, e.Stores.Apt, e.Gateway.TenantStorage, e.Audit, e.Cfg.AptPoolGrace, e.Cfg.AptReaperInterval, e.Meter)

	return hostedWiring{
		Eco:     registries.Apt,
		Handler: h,
		Prober:  &apthosted.Prober{Registries: e.Registries, Gateway: e.Gateway, Client: e.UpstreamClient},
		Routes: func(_ *gin.Engine, admin *gin.RouterGroup, d api.Deps) {
			h.RegisterRoutes(admin, d.Registries)
		},
		Attach: func(d *api.Deps) { d.AptHosted = h },
	}
}
