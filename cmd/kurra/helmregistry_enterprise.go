//go:build enterprise

package main

import (
	"github.com/gin-gonic/gin"
	"github.com/uptrace/bun"

	helmchartpg "github.com/kurra-dev/kurra/enterprise/helmchart/postgres"
	helmregistrypg "github.com/kurra-dev/kurra/enterprise/helmregistry/postgres"
	"github.com/kurra-dev/kurra/enterprise/helmvirtual"
	manifesttagpg "github.com/kurra-dev/kurra/enterprise/manifesttag/postgres"
	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/config"
	"github.com/kurra-dev/kurra/internal/entitlement"
	"github.com/kurra-dev/kurra/internal/tenancy"
	"github.com/kurra-dev/kurra/internal/upstream"
	"github.com/kurra-dev/kurra/internal/usage"
)

// newHelmRegistryExtension wires up tenant-hosted virtual Helm registries
// — see the OSS-tagged twin of this file and api.HelmRegistryExtension's
// doc. The embedded api.Deps carries exactly what TenantRateLimit/
// HostnameQuotaOK need — assembled from the same pieces main.go's own
// api.Deps eventually gets, not that Deps itself (constructing this comes
// first, since api.Deps.HelmRegistries needs the *helmvirtual.Extension
// this returns). entitlementChecker is always wired in regardless of
// license — see entitlement.Checker's own doc — since it's
// enterprise/helmvirtual's own per-request HasFeature check
// (entitlement.FeaturePrivateRegistry, gating only registry create/
// delete/chart-upload/push) that decides per-organization, not this
// constructor.
func newHelmRegistryExtension(
	database *bun.DB, gateway *cache.Gateway, tokens auth.TokenStore, usageStore usage.Store,
	tenancyStore tenancy.Store, upstreamStore upstream.Store, rl rateLimitBackends, cfg config.Config,
	entitlementChecker entitlement.Checker, permissionResolver *api.PermissionResolver,
) (api.HelmRegistryExtension, func(engine *gin.Engine, admin *gin.RouterGroup, deps api.Deps)) {
	base := helmVirtualDeps(database, gateway, tokens, usageStore, tenancyStore, upstreamStore, rl, cfg, entitlementChecker, permissionResolver)
	ext := helmvirtual.NewExtension(base)

	// A second copy whose embedded Deps.HelmRegistries is ext itself, so
	// HostnameQuotaOK (called from inside the admin handlers via
	// deps.Deps) counts this tenant's virtual registries correctly,
	// including the one a concurrent request might be creating right now.
	forRoutes := base
	forRoutes.Deps.HelmRegistries = ext

	extendRoutes := func(engine *gin.Engine, admin *gin.RouterGroup, deps api.Deps) {
		helmvirtual.RegisterAdminRoutes(admin, forRoutes)
	}
	return ext, extendRoutes
}

// helmVirtualDeps assembles the hosted Helm registries' deps. The
// PermissionResolver must be set: the OCI/classic auth middleware resolves
// each token's permissions through it, and a nil resolver denies every push
// (VT-HELM-00).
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
