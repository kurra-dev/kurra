//go:build !enterprise

package main

import (
	"github.com/uptrace/bun"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/entitlement"
	"github.com/kurra-dev/kurra/internal/usage"
)

// newCargoPublishExtension is nil in the OSS build — publishing a
// tenant's own Cargo crates is an enterprise-only capability. See the
// enterprise-tagged twin of this file and api.CargoPublishExtension's
// doc.
func newCargoPublishExtension(database *bun.DB, gateway *cache.Gateway, usageStore usage.Store, entitlementChecker entitlement.Checker) api.CargoPublishExtension {
	return nil
}
