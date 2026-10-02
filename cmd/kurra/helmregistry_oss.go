//go:build !enterprise

package main

import (
	"github.com/gin-gonic/gin"
	"github.com/uptrace/bun"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/config"
	"github.com/kurra-dev/kurra/internal/entitlement"
	"github.com/kurra-dev/kurra/internal/tenancy"
	"github.com/kurra-dev/kurra/internal/upstream"
	"github.com/kurra-dev/kurra/internal/usage"
)

// newHelmRegistryExtension is nil in the OSS build — tenant-hosted
// virtual Helm registries are an enterprise-only capability. See the
// enterprise-tagged twin of this file and api.HelmRegistryExtension's doc.
func newHelmRegistryExtension(
	database *bun.DB, gateway *cache.Gateway, tokens auth.TokenStore, usageStore usage.Store,
	tenancyStore tenancy.Store, upstreamStore upstream.Store, rl rateLimitBackends, cfg config.Config,
	entitlementChecker entitlement.Checker, permissionResolver *api.PermissionResolver,
) (api.HelmRegistryExtension, func(engine *gin.Engine, admin *gin.RouterGroup, deps api.Deps)) {
	return nil, nil
}
