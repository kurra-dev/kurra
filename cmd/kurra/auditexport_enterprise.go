//go:build enterprise

package main

import (
	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/enterprise/auditexport"
	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/entitlement"
	"github.com/kurra-dev/kurra/internal/org"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

// newAuditExportExtension wires up the enterprise-only audit-trail
// bulk export/download capability — see the OSS-tagged twin of this
// file and enterprise/auditexport's own doc. Always wired in here, same
// "always registered, license gate lives inside the handler itself"
// posture as newNetAllowlistExtension/newCustomRolesExtension: the
// entitlement.FeatureAuditExport check happens per-request inside
// enterprise/auditexport's handlers, not by conditionally registering
// the route at all. tenancyStore/orgStore/profileResolver back each
// exported row's own human-readable enrichment (see
// auditexport.rowEnricher) as well as the org-wide activity export's
// tenant_id validation/enumeration (auditexport.resolveExportActivityScope).
func newAuditExportExtension(auditStore audit.Store, auditLogger *audit.Logger, entitlementChecker entitlement.Checker, orgAccess api.OrgAccessChecker, tenancyStore tenancy.Store, orgStore org.Store, profileResolver api.ProfileResolver) func(engine *gin.Engine, admin *gin.RouterGroup, deps api.Deps) {
	return func(engine *gin.Engine, admin *gin.RouterGroup, deps api.Deps) {
		auditexport.RegisterRoutes(admin, auditStore, auditLogger, entitlementChecker, orgAccess, tenancyStore, orgStore, profileResolver)
	}
}
