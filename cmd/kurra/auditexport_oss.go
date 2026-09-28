//go:build !enterprise

package main

import (
	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/entitlement"
	"github.com/kurra-dev/kurra/internal/org"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

// newAuditExportExtension is nil in the OSS build — bulk CSV/NDJSON
// audit-trail export/download is an enterprise-only capability. See the
// enterprise-tagged twin of this file; the OSS paginated JSON read paths
// (GET .../audit-events, GET .../activity) are unaffected and stay
// available regardless.
func newAuditExportExtension(auditStore audit.Store, auditLogger *audit.Logger, entitlementChecker entitlement.Checker, orgAccess api.OrgAccessChecker, tenancyStore tenancy.Store, orgStore org.Store, profileResolver api.ProfileResolver) func(engine *gin.Engine, admin *gin.RouterGroup, deps api.Deps) {
	return nil
}
