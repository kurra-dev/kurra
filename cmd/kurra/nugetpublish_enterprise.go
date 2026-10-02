//go:build enterprise

package main

import (
	"github.com/uptrace/bun"

	nugetpackagepg "github.com/kurra-dev/kurra/enterprise/nugetpackage/postgres"
	"github.com/kurra-dev/kurra/enterprise/nugetpublish"
	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/entitlement"
	"github.com/kurra-dev/kurra/internal/usage"
)

// newNuGetPublishExtension wires up a tenant's own pushed NuGet
// packages — see the OSS-tagged twin of this file and
// api.NuGetPublishExtension's doc. entitlementChecker is always wired in
// regardless of license — see entitlement.Checker's own doc — since it's
// nugetpublish.Extension's own HasFeature check
// (entitlement.FeaturePrivateRegistry, gating only the push/delete write
// path) that decides per-organization, not this constructor. Unlike
// Maven, NuGet's own wire protocol has a real delete, so there's no
// separate admin-route registration needed here. maxPushBytes is
// config.PublishLimits.NuGet.
func newNuGetPublishExtension(database *bun.DB, gateway *cache.Gateway, usageStore usage.Store, entitlementChecker entitlement.Checker, maxPushBytes int64) api.NuGetPublishExtension {
	return &nugetpublish.Extension{
		Store:        nugetpackagepg.New(database),
		Gateway:      gateway,
		Usage:        usageStore,
		Entitlement:  entitlementChecker,
		MaxPushBytes: maxPushBytes,
	}
}
