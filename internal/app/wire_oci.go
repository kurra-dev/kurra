package app

import (
	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/ocihosted"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/reservations"
)

// wireOCI builds the handler for the Docker registries of kind hosted. Pushes
// check the hosted-registry entitlement per request; reads never do. Its
// garbage collection job is registered by wireEcosystems, which can hand it
// the Helm handler's purge hook.
func wireOCI(e *hostedEnv) hostedWiring {
	h := ocihosted.New(ocihosted.Handler{
		Meta:         e.Stores.OCIMeta,
		Storage:      e.Gateway.TenantStorage,
		Governance:   e.governance(),
		Entitlement:  e.Entitlement,
		Reservations: e.Reservations,
		EverHosted:   e.MirrorDenier,
		Names:        e.Stores.OCIMeta,
		MaxBlobBytes: e.Cfg.PublishLimits.OCIBlob,
		Gateway:      e.Gateway,
		Published:    e.Ext.HostedOCIPublished,
	})

	return hostedWiring{
		Eco:     registries.Docker,
		Handler: h,
		// An image reference carries its registry's host, so there is no name
		// to ask a mirror about.
		Prober: reservations.NoProbe{},
		Routes: func(_ *gin.Engine, admin *gin.RouterGroup, d api.Deps) {
			h.RegisterRoutes(admin, d.Registries)
		},
		Attach: func(d *api.Deps) { d.OCIHosted = h },
	}
}
