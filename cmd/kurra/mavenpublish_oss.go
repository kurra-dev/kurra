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

// newMavenPublishExtension is nil in the OSS build — deploying a
// tenant's own Maven artifacts is an enterprise-only capability. See the
// enterprise-tagged twin of this file and api.MavenPublishExtension's
// doc. maxDeployBytes is accepted (and ignored) only to keep this twin's
// signature matching the enterprise build's.
func newMavenPublishExtension(database *bun.DB, gateway *cache.Gateway, usageStore usage.Store, entitlementChecker entitlement.Checker, provenanceIngester any, maxDeployBytes int64) (api.MavenPublishExtension, func(engine *gin.Engine, admin *gin.RouterGroup, deps api.Deps)) {
	return nil, nil
}
