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
// autos is accepted (and ignored) only to keep this twin's signature
// matching the enterprise build's; same for the two-phase
// invalidate-then-ExtendRoutes return shape — see the enterprise twin's
// doc for why it's two-phase there. cache.BlocklistInvalidator (not an
// enterprise/artifactgovernance type) is what makes this signature
// referenceable from an OSS-only build at all — enterprise/ is a private
// submodule, absent entirely on a plain clone.
func newArtifactGovernanceChecker(database *bun.DB, entitlementChecker entitlement.Checker, autos ...cache.BlocklistChecker) (cache.BlocklistChecker, func(invalidate cache.BlocklistInvalidator) func(engine *gin.Engine, admin *gin.RouterGroup, deps api.Deps)) {
	return nil, nil
}
