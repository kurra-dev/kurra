//go:build enterprise

package main

import (
	"github.com/uptrace/bun"

	cargopackagepg "github.com/kurra-dev/kurra/enterprise/cargopackage/postgres"
	"github.com/kurra-dev/kurra/enterprise/cargopublish"
	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/entitlement"
	"github.com/kurra-dev/kurra/internal/usage"
)

// newCargoPublishExtension wires up a tenant's own published Cargo
// crates — see the OSS-tagged twin of this file and
// api.CargoPublishExtension's doc. entitlementChecker is always wired in
// regardless of license — see entitlement.Checker's own doc — since it's
// cargopublish.Extension's own HasFeature check
// (entitlement.FeaturePrivateRegistry, gating only publish/yank/unyank)
// that decides per-organization, not this constructor. Owners endpoints
// are ungated stubs (see cargopublish.Extension.HandleOwnersGet's doc),
// so there's no separate admin-route registration needed here, unlike
// Maven. maxPublishBytes is config.PublishLimits.Cargo.
func newCargoPublishExtension(database *bun.DB, gateway *cache.Gateway, usageStore usage.Store, entitlementChecker entitlement.Checker, maxPublishBytes int64) api.CargoPublishExtension {
	return &cargopublish.Extension{
		Store:           cargopackagepg.New(database),
		Gateway:         gateway,
		Usage:           usageStore,
		Entitlement:     entitlementChecker,
		MaxPublishBytes: maxPublishBytes,
	}
}
