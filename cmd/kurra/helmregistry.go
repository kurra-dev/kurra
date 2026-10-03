package main

import (
	"github.com/gin-gonic/gin"
	"github.com/uptrace/bun"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/config"
	"github.com/kurra-dev/kurra/internal/entitlement"
	helmchartpg "github.com/kurra-dev/kurra/internal/helmchart/postgres"
	helmregistrypg "github.com/kurra-dev/kurra/internal/helmregistry/postgres"
	"github.com/kurra-dev/kurra/internal/helmvirtual"
	manifesttagpg "github.com/kurra-dev/kurra/internal/manifesttag/postgres"
	"github.com/kurra-dev/kurra/internal/tenancy"
	"github.com/kurra-dev/kurra/internal/upstream"
	"github.com/kurra-dev/kurra/internal/usage"
)

// newHelmHosted wires up tenant-hosted virtual Helm registries. The
// embedded api.Deps carries exactly what TenantRateLimit/HostnameQuotaOK
// need, assembled from the same pieces main.go's own api.Deps eventually
// gets, not that Deps itself (constructing this comes first, since
// api.Deps.HelmHosted needs the *helmvirtual.Hosted this returns). The
// entitlement checker is always wired in: helmvirtual's own per-request
// check (entitlement.FeatureHostedRegistry, gating only registry creation,
// chart upload and push) decides per organization.
func newHelmHosted(
	database *bun.DB, gateway *cache.Gateway, tokens auth.TokenStore, usageStore usage.Store,
	tenancyStore tenancy.Store, upstreamStore upstream.Store, rl rateLimitBackends, cfg config.Config,
	entitlementChecker entitlement.Checker, permissionResolver *api.PermissionResolver,
) (api.HelmHosted, func(engine *gin.Engine, admin *gin.RouterGroup, deps api.Deps)) {
	base := helmVirtualDeps(database, gateway, tokens, usageStore, tenancyStore, upstreamStore, rl, cfg, entitlementChecker, permissionResolver)
	hosted := helmvirtual.NewHosted(base)

	// A second copy whose embedded Deps.HelmHosted is hosted itself, so
	// HostnameQuotaOK (called from inside the admin handlers via
	// deps.Deps) counts this tenant's virtual registries correctly,
	// including the one a concurrent request might be creating right now.
	forRoutes := base
	forRoutes.HelmHosted = hosted

	extendRoutes := func(engine *gin.Engine, admin *gin.RouterGroup, deps api.Deps) {
		helmvirtual.RegisterAdminRoutes(admin, forRoutes)
	}
	return hosted, extendRoutes
}

// helmVirtualDeps assembles the hosted Helm registries' deps. The
// PermissionResolver must be set: the OCI/classic auth middleware resolves
// each token's permissions through it, and a nil resolver denies every push.
func helmVirtualDeps(
	database *bun.DB, gateway *cache.Gateway, tokens auth.TokenStore, usageStore usage.Store,
	tenancyStore tenancy.Store, upstreamStore upstream.Store, rl rateLimitBackends, cfg config.Config,
	entitlementChecker entitlement.Checker, permissionResolver *api.PermissionResolver,
) helmvirtual.Deps {
	return helmvirtual.Deps{
		Deps: api.Deps{
			Gateway:                     gateway,
			Tokens:                      tokens,
			PermissionResolver:          permissionResolver,
			Usage:                       usageStore,
			Tenancy:                     tenancyStore,
			Upstreams:                   upstreamStore,
			PresignTTL:                  cfg.TenantBucketPresignTTL,
			RateLimitTokens:             rl.TenantTokens,
			RateLimitConcurrency:        rl.TenantConcurrency,
			RateLimitDefaultRPS:         cfg.TenantRateLimit,
			RateLimitDefaultBurst:       cfg.TenantRateBurst,
			RateLimitDefaultConcurrency: cfg.TenantConcurrencyLimit,
			Entitlement:                 entitlementChecker,
		},
		HelmRegistries: helmregistrypg.New(database),
		HelmCharts:     helmchartpg.New(database),
		ManifestTags:   manifesttagpg.New(database),
	}
}
