package app

import (
	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/npmhosted"
	"github.com/kurra-dev/kurra/internal/pendingreaper"
	"github.com/kurra-dev/kurra/internal/registries"
)

// wireNPM builds the handler for hosted npm registries. Writes check the
// hosted-registry entitlement per request; provenance recognition is skipped
// when no ingester is wired. npm has no admin routes of its own.
func wireNPM(e *hostedEnv) hostedWiring {
	h := &npmhosted.Handler{
		BaseURL:         e.PublicBaseURL,
		Store:           e.Stores.NPM,
		Gateway:         e.Gateway,
		Usage:           e.Usage,
		Entitlement:     e.Entitlement,
		Governance:      e.governance(),
		Reservations:    e.Reservations,
		EverHosted:      e.MirrorDenier,
		Guardrail:       e.guardrail,
		Provenance:      e.Ext.NPMProvenance,
		MaxPublishBytes: e.Cfg.PublishLimits.Npm,
	}

	// Removes pending hosted-npm versions that crashed publishes left
	// behind. No entitlement check.
	registerPendingReaper(e.Jobs, npmReaperArgs{}, npmReaperSpec, []pendingreaper.Source{npmReaperSource(e.Stores.NPM)},
		e.Gateway.TenantStorage, e.Audit, e.Cfg.NpmPendingGrace, e.Cfg.NpmReaperInterval, e.Meter)

	return hostedWiring{
		Eco:     registries.NPM,
		Handler: h,
		Prober:  &npmhosted.Prober{Registries: e.Registries, Gateway: e.Gateway, Client: e.UpstreamClient, Cache: e.Catalog},
		Attach:  func(d *api.Deps) { d.NpmHosted = h },
	}
}
