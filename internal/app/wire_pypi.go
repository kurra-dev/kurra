package app

import (
	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/pendingreaper"
	"github.com/kurra-dev/kurra/internal/pypihosted"
	"github.com/kurra-dev/kurra/internal/registries"
)

// wirePyPI builds the handler for a tenant's own uploaded PyPI releases.
// Uploads check the hosted-registry entitlement per request; the provenance
// verifier is threaded through so a registry's attestation policy can be
// enforced (nil in the OSS build). The admin-API release delete, yank and
// unyank are registered unconditionally.
func wirePyPI(e *hostedEnv) hostedWiring {
	h := &pypihosted.Handler{
		Store:          e.Stores.PyPI,
		Gateway:        e.Gateway,
		Usage:          e.Usage,
		Entitlement:    e.Entitlement,
		Governance:     e.governance(),
		Reservations:   e.Reservations,
		EverHosted:     e.MirrorDenier,
		Guardrail:      e.guardrail,
		Provenance:     e.Ext.PyPIProvenance,
		MaxUploadBytes: e.Cfg.PublishLimits.PyPI,
		BaseURL:        e.PublicBaseURL,
	}

	// Removes pending hosted-PyPI file rows that crashed uploads left
	// behind. No entitlement check.
	registerPendingReaper(e.Jobs, pypiReaperArgs{}, pypiReaperSpec, []pendingreaper.Source{pypiReaperSource(e.Stores.PyPI)},
		e.Gateway.TenantStorage, e.Audit, e.Cfg.PyPIPendingGrace, e.Cfg.PyPIReaperInterval, e.Meter)

	return hostedWiring{
		Eco:     registries.PyPI,
		Handler: h,
		Prober:  &pypihosted.Prober{Registries: e.Registries, Gateway: e.Gateway, Client: e.UpstreamClient, Cache: e.Catalog},
		Routes: func(_ *gin.Engine, admin *gin.RouterGroup, d api.Deps) {
			h.RegisterRoutes(admin, d.Registries)
		},
		Attach: func(d *api.Deps) { d.PyPIHosted = h },
	}
}
