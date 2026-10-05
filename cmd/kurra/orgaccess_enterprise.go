//go:build enterprise

package main

import (
	"github.com/gin-gonic/gin"
	"github.com/uptrace/bun"

	"github.com/kurra-dev/kurra/enterprise/orgrbac"
	orgrbacpg "github.com/kurra-dev/kurra/enterprise/orgrbac/postgres"
	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/entitlement"
)

// newOrgAccessChecker wires up org-level RBAC — see the OSS-tagged twin
// of this file and api.OrgAccessChecker's doc. The returned checker
// degrades gracefully to OSS-equivalent behavior on its own (see
// orgrbac.Checker.CanActOnOrg) whenever entitlementChecker doesn't
// report FeatureAdvancedRBAC, so it's always wired in here rather than
// conditioned on a license check at this level.
func newOrgAccessChecker(database *bun.DB, entitlementChecker entitlement.Checker) (api.OrgAccessChecker, func(engine *gin.Engine, admin *gin.RouterGroup, deps api.Deps)) {
	checker := &orgrbac.Checker{Store: orgrbacpg.New(database), Entitlement: entitlementChecker}
	extendRoutes := func(engine *gin.Engine, admin *gin.RouterGroup, deps api.Deps) {
		orgrbac.RegisterAdminRoutes(admin, checker, deps.Tenancy)
	}
	return checker, extendRoutes
}
