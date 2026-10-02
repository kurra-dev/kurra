//go:build !enterprise

package main

import (
	"github.com/gin-gonic/gin"
	"github.com/uptrace/bun"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/entitlement"
	"github.com/kurra-dev/kurra/internal/usage"
)

// newTerraformModulePublishExtension is nil in the OSS build —
// uploading a tenant's own Terraform modules is an enterprise-only
// capability. See the enterprise-tagged twin of this file and
// api.TerraformModulePublishExtension's doc. maxUploadBytes is accepted
// (and ignored) only to keep this twin's signature matching the
// enterprise build's.
func newTerraformModulePublishExtension(database *bun.DB, gateway *cache.Gateway, usageStore usage.Store, entitlementChecker entitlement.Checker, maxUploadBytes int64) (api.TerraformModulePublishExtension, func(engine *gin.Engine, admin *gin.RouterGroup, deps api.Deps)) {
	return nil, nil
}
