//go:build !enterprise

package main

import (
	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/entitlement"
	"github.com/kurra-dev/kurra/internal/rbac"
)

// newCustomRolesExtension is nil in the OSS build — tenant-custom-role
// management is an enterprise-only capability (entitlement.FeatureCustomRoles
// is always false under entitlement.Static regardless). See the
// enterprise-tagged twin of this file.
func newCustomRolesExtension(rbacStore rbac.Store, entitlementChecker entitlement.Checker) func(engine *gin.Engine, admin *gin.RouterGroup, deps api.Deps) {
	return nil
}
