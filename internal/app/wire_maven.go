package app

import (
	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/mavenhosted"
	"github.com/kurra-dev/kurra/internal/pendingreaper"
	"github.com/kurra-dev/kurra/internal/registries"
	signingkeyspg "github.com/kurra-dev/kurra/internal/signingkeys/postgres"
)

// wireMaven builds the handler for a tenant's own deployed Maven artifacts.
// Deploys check the hosted-registry entitlement per request; the provenance
// ingester is threaded through so a real Maven Central .sigstore.json sibling
// is recognized inline, and the registry's signing keys verify .asc files.
// The admin-API version removal, restore, purge and promotion are registered
// unconditionally.
func wireMaven(e *hostedEnv) hostedWiring {
	h := &mavenhosted.Handler{
		Store:          e.Stores.Maven,
		Gateway:        e.Gateway,
		Usage:          e.Usage,
		Governance:     e.governance(),
		Entitlement:    e.Entitlement,
		SigningKeys:    signingkeyspg.New(e.Database),
		Reservations:   e.Reservations,
		EverHosted:     e.MirrorDenier,
		Guardrail:      e.guardrail,
		Provenance:     e.Ext.MavenProvenance,
		MaxDeployBytes: e.Cfg.PublishLimits.Maven,
	}

	// Removes pending hosted-Maven file claims that crashed deploys left
	// behind. No entitlement check.
	registerPendingReaper(e.Jobs, mavenReaperArgs{}, mavenReaperSpec, []pendingreaper.Source{mavenReaperSource(e.Stores.Maven)},
		e.Gateway.TenantStorage, e.Audit, e.Cfg.MavenPendingGrace, e.Cfg.MavenReaperInterval, e.Meter)

	return hostedWiring{
		Eco:     registries.Maven,
		Handler: h,
		Prober:  &mavenhosted.Prober{Registries: e.Registries, Gateway: e.Gateway, Client: e.UpstreamClient, Cache: e.Catalog},
		Routes: func(_ *gin.Engine, admin *gin.RouterGroup, d api.Deps) {
			h.RegisterRoutes(admin, d.Registries)
		},
		Attach: func(d *api.Deps) { d.MavenHosted = h },
	}
}
