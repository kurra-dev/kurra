//go:build enterprise

package main

import (
	"github.com/uptrace/bun"

	enterprisenpmpkgpg "github.com/kurra-dev/kurra/enterprise/npmpackage/postgres"
	"github.com/kurra-dev/kurra/enterprise/npmpublish"
	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/entitlement"
	"github.com/kurra-dev/kurra/internal/usage"
)

// newNpmPublishExtension wires up a tenant's own published npm packages —
// see the OSS-tagged twin of this file and api.NpmPublishExtension's doc.
// entitlementChecker is always wired in regardless of license — see
// entitlement.Checker's own doc — since it's npmpublish.Extension's own
// HasFeature check (entitlement.FeaturePrivateRegistry, gating only the
// publish/unpublish write path) that decides per-organization, not this
// constructor.
func newNpmPublishExtension(database *bun.DB, gateway *cache.Gateway, usageStore usage.Store, entitlementChecker entitlement.Checker) api.NpmPublishExtension {
	return &npmpublish.Extension{
		Store:       enterprisenpmpkgpg.New(database),
		Gateway:     gateway,
		Usage:       usageStore,
		Entitlement: entitlementChecker,
	}
}
