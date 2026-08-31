//go:build !enterprise

package main

import (
	"github.com/gin-gonic/gin"
	"github.com/uptrace/bun"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/entitlement"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

// newSSOExtension is nil in the OSS build — SSO is an enterprise-only
// capability. See the enterprise-tagged twin of this file.
func newSSOExtension(database *bun.DB, tokens auth.TokenStore, tenancyStore tenancy.Store, entitlementChecker entitlement.Checker) func(engine *gin.Engine, admin *gin.RouterGroup, deps api.Deps) {
	return nil
}
