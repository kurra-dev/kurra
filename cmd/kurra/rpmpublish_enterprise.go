//go:build enterprise

package main

import (
	"github.com/gin-gonic/gin"
	"github.com/uptrace/bun"

	rpmpackagepg "github.com/kurra-dev/kurra/enterprise/rpmpackage/postgres"
	"github.com/kurra-dev/kurra/enterprise/rpmpublish"
	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/entitlement"
	"github.com/kurra-dev/kurra/internal/rpmupstream"
	"github.com/kurra-dev/kurra/internal/usage"
)

// newRPMPublishExtension wires up a tenant's own published RPM
// packages — see the OSS-tagged twin of this file and
// api.RPMPublishExtension's doc. entitlementChecker is always wired in
// regardless of license — see entitlement.Checker's own doc — since
// it's the admin upload handler's own HasFeature check
// (entitlement.FeaturePrivateRegistry) that decides per-organization,
// not this constructor.
//
// The returned extendRoutes closure registers the admin-API upload
// endpoint (enterprise/rpmpublish.RegisterRoutes) — yum/dnf has no
// public write protocol at all, so unlike Maven/NuGet/Cargo/PyPI this is
// the *only* write path this extension has; see the package doc.
func newRPMPublishExtension(database *bun.DB, rpmUpstreams rpmupstream.Store, gateway *cache.Gateway, usageStore usage.Store, entitlementChecker entitlement.Checker) (api.RPMPublishExtension, func(engine *gin.Engine, admin *gin.RouterGroup, deps api.Deps)) {
	store := rpmpackagepg.New(database)
	ext := &rpmpublish.Extension{
		Store:        store,
		RPMUpstreams: rpmUpstreams,
		Gateway:      gateway,
		Usage:        usageStore,
		Entitlement:  entitlementChecker,
	}

	extend := func(_ *gin.Engine, admin *gin.RouterGroup, _ api.Deps) {
		rpmpublish.RegisterRoutes(admin, store, rpmUpstreams, gateway, entitlementChecker)
	}

	return ext, extend
}
