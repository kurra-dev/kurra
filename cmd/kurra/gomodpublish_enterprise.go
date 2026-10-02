//go:build enterprise

package main

import (
	"github.com/gin-gonic/gin"
	"github.com/uptrace/bun"

	gomodpackagepg "github.com/kurra-dev/kurra/enterprise/gomodpackage/postgres"
	"github.com/kurra-dev/kurra/enterprise/gomodpublish"
	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/entitlement"
	"github.com/kurra-dev/kurra/internal/usage"
)

// newGoModulePublishExtension wires up a tenant's own uploaded Go
// modules — see the OSS-tagged twin of this file and
// api.GoModulePublishExtension's doc. entitlementChecker is always wired
// in regardless of license — see entitlement.Checker's own doc — since
// it's the admin upload handler's own HasFeature check
// (entitlement.FeaturePrivateRegistry) that decides per-organization,
// not this constructor.
//
// The returned extendRoutes closure registers the admin-API upload
// endpoint (enterprise/gomodpublish.RegisterRoutes) — GOPROXY has no
// public write protocol at all, so unlike Maven/NuGet/Cargo/PyPI this is
// the *only* write path this extension has; see the package doc.
// maxUploadBytes is config.PublishLimits.Go.
func newGoModulePublishExtension(database *bun.DB, gateway *cache.Gateway, usageStore usage.Store, entitlementChecker entitlement.Checker, maxUploadBytes int64) (api.GoModulePublishExtension, func(engine *gin.Engine, admin *gin.RouterGroup, deps api.Deps)) {
	store := gomodpackagepg.New(database)
	ext := &gomodpublish.Extension{
		Store:       store,
		Gateway:     gateway,
		Usage:       usageStore,
		Entitlement: entitlementChecker,
	}

	extend := func(_ *gin.Engine, admin *gin.RouterGroup, _ api.Deps) {
		gomodpublish.RegisterRoutes(admin, store, gateway, entitlementChecker, maxUploadBytes)
	}

	return ext, extend
}
