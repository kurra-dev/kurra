package app

import (
	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/pendingreaper"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/reservations"
	signingkeyspg "github.com/kurra-dev/kurra/internal/signingkeys/postgres"
	"github.com/kurra-dev/kurra/internal/terraformhosted"
)

// wireTerraform builds the handler for the modules and providers of hosted
// Terraform registries. Uploads check the hosted-registry entitlement per
// request. The registry protocols have no public write API, so the write side
// is admin-API routes.
func wireTerraform(e *hostedEnv) hostedWiring {
	h := &terraformhosted.Handler{
		Store:                   e.Stores.TerraformModules,
		Providers:               e.Stores.TerraformProviders,
		SigningKeys:             signingkeyspg.New(e.Database),
		Gateway:                 e.Gateway,
		Usage:                   e.Usage,
		Governance:              e.governance(),
		Entitlement:             e.Entitlement,
		Reservations:            e.Reservations,
		EverHosted:              e.MirrorDenier,
		MaxUploadBytes:          e.Cfg.PublishLimits.TerraformModule,
		MaxProviderPackageBytes: e.Cfg.PublishLimits.TerraformProvider,
	}

	// Removes pending hosted-Terraform version rows that crashed uploads left
	// behind. No entitlement check.
	registerPendingReaper(e.Jobs, terraformReaperArgs{}, terraformReaperSpec,
		[]pendingreaper.Source{terraformReaperSource("module", e.Stores.TerraformModules), terraformReaperSource("provider", e.Stores.TerraformProviders)},
		e.Gateway.TenantStorage, e.Audit, e.Cfg.TerraformPendingGrace, e.Cfg.TerraformReaperInterval, e.Meter)

	return hostedWiring{
		Eco:     registries.Terraform,
		Handler: h,
		// A Terraform address carries its registry's host, so there is no name
		// to ask a mirror about; reserving a namespace still warns.
		Prober: reservations.NoProbe{},
		Routes: func(_ *gin.Engine, admin *gin.RouterGroup, d api.Deps) {
			h.RegisterRoutes(admin, d.Registries)
		},
		Attach: func(d *api.Deps) { d.TerraformHosted = h },
	}
}
