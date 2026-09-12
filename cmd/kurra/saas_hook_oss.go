//go:build !saas

package main

import (
	"github.com/gin-gonic/gin"
	"github.com/uptrace/bun"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/entitlement"
)

// registerSaaSMigrations is a no-op outside the saas build — see the
// saas-tagged twin of this file.
func registerSaaSMigrations() {}

// newSaaSBillingExtension is a no-op outside the saas build — see the
// saas-tagged twin of this file.
func newSaaSBillingExtension(database *bun.DB, entitlementChecker entitlement.Checker, auditLogger *audit.Logger) func(engine *gin.Engine, admin *gin.RouterGroup, deps api.Deps) {
	return nil
}
