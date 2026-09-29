//go:build enterprise

package main

import (
	"github.com/gin-gonic/gin"
	"github.com/uptrace/bun"

	composerpackagepg "github.com/kurra-dev/kurra/enterprise/composerpackage/postgres"
	"github.com/kurra-dev/kurra/enterprise/composerpublish"
	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/composerupstream"
	"github.com/kurra-dev/kurra/internal/entitlement"
	"github.com/kurra-dev/kurra/internal/usage"
)

// newComposerPublishExtension wires up a tenant's own published
// Composer packages — see the OSS-tagged twin of this file and
// api.ComposerPublishExtension's doc. entitlementChecker is always wired
// in regardless of license — see entitlement.Checker's own doc — since
// it's the admin upload handler's own HasFeature check
// (entitlement.FeaturePrivateRegistry) that decides per-organization,
// not this constructor.
//
// The returned extendRoutes closure registers the admin-API upload
// endpoint (enterprise/composerpublish.RegisterRoutes) — Composer has no
// public write protocol at all, so unlike Maven/NuGet/Cargo/PyPI this is
// the *only* write path this extension has; see the package doc.
func newComposerPublishExtension(database *bun.DB, composerUpstreams composerupstream.Store, gateway *cache.Gateway, usageStore usage.Store, entitlementChecker entitlement.Checker) (api.ComposerPublishExtension, func(engine *gin.Engine, admin *gin.RouterGroup, deps api.Deps)) {
	store := composerpackagepg.New(database)
	ext := &composerpublish.Extension{
		Store:             store,
		ComposerUpstreams: composerUpstreams,
		Gateway:           gateway,
		Usage:             usageStore,
		Entitlement:       entitlementChecker,
	}

	extend := func(_ *gin.Engine, admin *gin.RouterGroup, _ api.Deps) {
		composerpublish.RegisterRoutes(admin, store, composerUpstreams, gateway, entitlementChecker)
	}

	return ext, extend
}
