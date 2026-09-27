//go:build !enterprise

package main

import (
	"github.com/gin-gonic/gin"
	"github.com/uptrace/bun"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/entitlement"
)

// newNetAllowlistExtension is nil in the OSS build — an organization
// excepting private-network prefixes from the default SSRF block is an
// enterprise-only capability. See the enterprise-tagged twin of this
// file; internal/netguard's resolver simply stays unregistered, so
// IsSafeHostForOrg/IsSafeHostContext behave exactly like IsSafeHost.
func newNetAllowlistExtension(database *bun.DB, entitlementChecker entitlement.Checker, auditLogger *audit.Logger) func(engine *gin.Engine, admin *gin.RouterGroup, deps api.Deps) {
	return nil
}
