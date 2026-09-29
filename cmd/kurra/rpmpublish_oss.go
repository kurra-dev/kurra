//go:build !enterprise

package main

import (
	"github.com/gin-gonic/gin"
	"github.com/uptrace/bun"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/entitlement"
	"github.com/kurra-dev/kurra/internal/rpmupstream"
	"github.com/kurra-dev/kurra/internal/usage"
)

// newRPMPublishExtension is nil in the OSS build — hosting a tenant's
// own published RPM packages is an enterprise-only capability. See the
// enterprise-tagged twin of this file and api.RPMPublishExtension's
// doc.
func newRPMPublishExtension(database *bun.DB, rpmUpstreams rpmupstream.Store, gateway *cache.Gateway, usageStore usage.Store, entitlementChecker entitlement.Checker) (api.RPMPublishExtension, func(engine *gin.Engine, admin *gin.RouterGroup, deps api.Deps)) {
	return nil, nil
}
