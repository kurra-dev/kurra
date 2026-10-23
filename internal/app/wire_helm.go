package app

import (
	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/helmhosted"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/reservations"
	signingkeyspg "github.com/kurra-dev/kurra/internal/signingkeys/postgres"
	tombstonespg "github.com/kurra-dev/kurra/internal/tombstones/postgres"
)

// wireHelm builds the handler for the Helm registries of kind hosted: charts
// as OCI artifacts in the same engine, listed by a classic chart repository
// under /helm/<slug>/. Pushes and uploads check the hosted-registry
// entitlement per request; reads, removals, restores and purges never do. It
// records the handler's Purged as env.helmPurged for OCI garbage collection.
func wireHelm(e *hostedEnv) hostedWiring {
	h := helmhosted.New(helmhosted.Config{
		Meta:          e.Stores.OCIMeta,
		Charts:        e.Stores.HelmCharts,
		Tombstones:    tombstonespg.New(e.Database),
		Storage:       e.Gateway.TenantStorage,
		Governance:    e.governance(),
		Entitlement:   e.Entitlement,
		Reservations:  e.Reservations,
		EverHosted:    e.MirrorDenier,
		Registries:    e.Registries,
		MaxChartBytes: e.Cfg.PublishLimits.HelmChart,
		Gateway:       e.Gateway,
		Published:     e.Ext.HostedOCIPublished,
		SigningKeys:   signingkeyspg.New(e.Database),
	})
	e.helmPurged = h.Purged

	return hostedWiring{
		Eco:     registries.Helm,
		Handler: h,
		// A chart's OCI reference carries its registry's host, and a classic
		// repository is addressed by its repository URL, so there is no name
		// to ask a mirror about either.
		Prober: reservations.NoProbe{},
		Routes: func(_ *gin.Engine, admin *gin.RouterGroup, _ api.Deps) {
			h.RegisterRoutes(admin)
		},
		Attach: func(d *api.Deps) { d.HelmHosted = h },
	}
}
