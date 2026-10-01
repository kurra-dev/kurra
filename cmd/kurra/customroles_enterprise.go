//go:build enterprise

package main

import (
	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/enterprise/customroles"
	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/entitlement"
	"github.com/kurra-dev/kurra/internal/rbac"
)

// newCustomRolesExtension wires Phase 4's tenant-custom-role admin API
// (the RBAC model review) — no store of its own, it CRUDs
// directly against rbacStore (the same permissions/roles/role_permissions
// schema Phase 1 built), gated per-route by entitlement.FeatureCustomRoles.
// See the OSS-tagged twin of this file.
func newCustomRolesExtension(rbacStore rbac.Store, entitlementChecker entitlement.Checker) func(engine *gin.Engine, admin *gin.RouterGroup, deps api.Deps) {
	return func(engine *gin.Engine, admin *gin.RouterGroup, deps api.Deps) {
		customroles.RegisterAdminRoutes(admin, rbacStore, entitlementChecker, deps.Audit)
	}
}
