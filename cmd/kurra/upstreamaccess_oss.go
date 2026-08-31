//go:build !enterprise

package main

import (
	"github.com/gin-gonic/gin"
	"github.com/uptrace/bun"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/entitlement"
)

// newUpstreamAccessChecker is nil in the OSS build — per-upstream RBAC/
// IP allowlisting is an enterprise-only capability. See the
// enterprise-tagged twin of this file and api.UpstreamAccessChecker's
// doc.
func newUpstreamAccessChecker(database *bun.DB, entitlementChecker entitlement.Checker) (api.UpstreamAccessChecker, func(engine *gin.Engine, admin *gin.RouterGroup, deps api.Deps)) {
	return nil, nil
}
