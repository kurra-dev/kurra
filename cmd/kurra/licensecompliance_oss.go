//go:build !enterprise

package main

import (
	"time"

	"github.com/gin-gonic/gin"
	"github.com/uptrace/bun"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/entitlement"
	"github.com/kurra-dev/kurra/internal/registry/npm"
)

// newLicenseComplianceExtension is nil/no-op in the OSS build —
// per-tenant SPDX license allow/deny enforcement is an enterprise-only
// capability. See the enterprise-tagged twin of this file and
// enterprise/licensecompliance's package doc. gateway, adapter, and
// cacheTTL are accepted (and ignored) only to keep this twin's signature
// matching the enterprise build's.
func newLicenseComplianceExtension(
	database *bun.DB,
	entitlementChecker entitlement.Checker,
	gateway *cache.Gateway,
	adapter *npm.Adapter,
	cacheTTL time.Duration,
) (cache.BlocklistChecker, func(engine *gin.Engine, admin *gin.RouterGroup, deps api.Deps)) {
	return nil, nil
}
