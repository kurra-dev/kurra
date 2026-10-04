//go:build enterprise

package main

import (
	"github.com/gin-gonic/gin"
	"github.com/uptrace/bun"

	"github.com/kurra-dev/kurra/enterprise/upstreamaccess"
	upstreamaccesspg "github.com/kurra-dev/kurra/enterprise/upstreamaccess/postgres"
	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/entitlement"
)

// newUpstreamAccessChecker wires up per-upstream RBAC/IP allowlisting —
// see the OSS-tagged twin of this file and api.UpstreamAccessChecker's
// doc. Like newOrgAccessChecker, always wired in here — the license
// gate lives inside upstreamaccess.Checker.Allowed itself.
func newUpstreamAccessChecker(database *bun.DB, entitlementChecker entitlement.Checker) (api.UpstreamAccessChecker, func(engine *gin.Engine, admin *gin.RouterGroup, deps api.Deps)) {
	store := upstreamaccesspg.New(database)
	checker := &upstreamaccess.Checker{Store: store, Entitlement: entitlementChecker}
	extendRoutes := func(engine *gin.Engine, admin *gin.RouterGroup, deps api.Deps) {
		upstreamaccess.RegisterAdminRoutes(admin, store, deps.Registries)
	}
	return checker, extendRoutes
}
