//go:build enterprise

package main

import (
	"github.com/uptrace/bun"

	rubygemspackagepg "github.com/kurra-dev/kurra/enterprise/rubygemspackage/postgres"
	"github.com/kurra-dev/kurra/enterprise/rubygemspublish"
	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/entitlement"
	"github.com/kurra-dev/kurra/internal/usage"
)

// newRubyGemsPublishExtension wires up a tenant's own pushed gems — see
// the OSS-tagged twin of this file and api.RubyGemsPublishExtension's
// doc. The extension's own HasFeature check
// (entitlement.FeaturePrivateRegistry, gating push/yank) decides
// per-organization, not this constructor. `gem push` is a real wire
// protocol, so unlike composer/rpm there's no admin-route registration.
func newRubyGemsPublishExtension(database *bun.DB, gateway *cache.Gateway, usageStore usage.Store, entitlementChecker entitlement.Checker) api.RubyGemsPublishExtension {
	return &rubygemspublish.Extension{
		Store:       rubygemspackagepg.New(database),
		Gateway:     gateway,
		Usage:       usageStore,
		Entitlement: entitlementChecker,
	}
}
