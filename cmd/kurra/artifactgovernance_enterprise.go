//go:build enterprise

package main

import (
	"github.com/gin-gonic/gin"
	"github.com/uptrace/bun"

	"github.com/kurra-dev/kurra/enterprise/artifactgovernance"
	artifactgovernancepg "github.com/kurra-dev/kurra/enterprise/artifactgovernance/postgres"
	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/entitlement"
)

// newArtifactGovernanceChecker wires up manual artifact block/quarantine
// overrides — see the OSS-tagged twin of this file and
// cache.BlocklistChecker's doc. Like newUpstreamAccessChecker, always
// wired in here — the license gate lives inside
// artifactgovernance.Checker.Check itself.
func newArtifactGovernanceChecker(database *bun.DB, entitlementChecker entitlement.Checker) (cache.BlocklistChecker, func(engine *gin.Engine, admin *gin.RouterGroup, deps api.Deps)) {
	store := artifactgovernancepg.New(database)
	checker := &artifactgovernance.Checker{Store: store, Entitlement: entitlementChecker}
	extendRoutes := func(engine *gin.Engine, admin *gin.RouterGroup, deps api.Deps) {
		artifactgovernance.RegisterAdminRoutes(admin, store, deps.Audit)
	}
	return checker, extendRoutes
}
