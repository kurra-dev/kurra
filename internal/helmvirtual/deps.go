// Package helmvirtual is a tenant-hosted "virtual" Helm registry's HTTP
// layer — the admin CRUD (create/list/get/delete a registry, upload a
// classic chart), the OCI (helm push/pull oci://...) and classic
// (index.yaml) protocols, GC, and cross-catalog sync. See
// internal/helmregistry's package doc for what a "virtual" registry is, as
// opposed to internal/upstream's pull-through mirrors. Hosted is the
// api.HelmHosted implementation that serves a registry's hostname.
package helmvirtual

import (
	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/helmchart"
	"github.com/kurra-dev/kurra/internal/helmregistry"
	"github.com/kurra-dev/kurra/internal/manifesttag"
)

// Deps embeds api.Deps for everything shared with the rest of kurra
// (Gateway, Tokens, Usage, PresignTTL, RateLimit*) plus the three stores
// only hosted Helm registries need. Passing just the shared part to an
// api.-exported function that takes api.Deps (e.g. api.TenantRateLimit) is
// `deps.Deps`.
type Deps struct {
	api.Deps
	HelmRegistries helmregistry.Store
	HelmCharts     helmchart.Store
	ManifestTags   manifesttag.Store
}
