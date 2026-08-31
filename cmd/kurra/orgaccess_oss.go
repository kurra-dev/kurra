//go:build !enterprise

package main

import (
	"github.com/gin-gonic/gin"
	"github.com/uptrace/bun"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/entitlement"
)

// newOrgAccessChecker is nil in the OSS build — org-level RBAC is an
// enterprise-only capability. See the enterprise-tagged twin of this
// file and api.OrgAccessChecker's doc.
func newOrgAccessChecker(database *bun.DB, entitlementChecker entitlement.Checker) (api.OrgAccessChecker, func(engine *gin.Engine, admin *gin.RouterGroup, deps api.Deps)) {
	return nil, nil
}
