//go:build !enterprise

package main

import (
	"github.com/gin-gonic/gin"
	"github.com/uptrace/bun"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/entitlement"
)

// newArtifactGovernanceChecker is nil in the OSS build — manual artifact
// block/quarantine overrides are an enterprise-only capability. See the
// enterprise-tagged twin of this file and cache.BlocklistChecker's doc.
func newArtifactGovernanceChecker(database *bun.DB, entitlementChecker entitlement.Checker) (cache.BlocklistChecker, func(engine *gin.Engine, admin *gin.RouterGroup, deps api.Deps)) {
	return nil, nil
}
