//go:build !enterprise

package main

import (
	"context"

	"github.com/gin-gonic/gin"
	"github.com/uptrace/bun"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/entitlement"
	"github.com/kurra-dev/kurra/internal/org"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

// newWorkloadIdentityExtension is nil in the OSS build — CI
// workload-identity token exchange is an enterprise-only capability, no
// OSS-tier provider. See the enterprise-tagged twin of this file and
// the workload identity design's "Product decision" section.
func newWorkloadIdentityExtension(ctx context.Context, database *bun.DB, tokenStore auth.TokenStore, orgStore org.Store, tenancyStore tenancy.Store, entitlementChecker entitlement.Checker, auditLogger *audit.Logger, baseURL, gitlabIssuer string) func(engine *gin.Engine, admin *gin.RouterGroup, deps api.Deps) {
	return nil
}
