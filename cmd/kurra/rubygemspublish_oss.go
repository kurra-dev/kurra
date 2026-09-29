//go:build !enterprise

package main

import (
	"github.com/uptrace/bun"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/entitlement"
	"github.com/kurra-dev/kurra/internal/usage"
)

// newRubyGemsPublishExtension is nil in the OSS build — pushing a
// tenant's own gems is an enterprise-only capability. See the
// enterprise-tagged twin of this file and api.RubyGemsPublishExtension's
// doc.
func newRubyGemsPublishExtension(database *bun.DB, gateway *cache.Gateway, usageStore usage.Store, entitlementChecker entitlement.Checker) api.RubyGemsPublishExtension {
	return nil
}
