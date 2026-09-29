//go:build !enterprise

package main

import (
	"github.com/gin-gonic/gin"
	"github.com/uptrace/bun"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/composerupstream"
	"github.com/kurra-dev/kurra/internal/entitlement"
	"github.com/kurra-dev/kurra/internal/usage"
)

// newComposerPublishExtension is nil in the OSS build — hosting a
// tenant's own published Composer packages is an enterprise-only
// capability. See the enterprise-tagged twin of this file and
// api.ComposerPublishExtension's doc.
func newComposerPublishExtension(database *bun.DB, composerUpstreams composerupstream.Store, gateway *cache.Gateway, usageStore usage.Store, entitlementChecker entitlement.Checker) (api.ComposerPublishExtension, func(engine *gin.Engine, admin *gin.RouterGroup, deps api.Deps)) {
	return nil, nil
}
