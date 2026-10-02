//go:build !enterprise

package main

import (
	"github.com/uptrace/bun"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/entitlement"
	"github.com/kurra-dev/kurra/internal/usage"
)

// newNuGetPublishExtension is nil in the OSS build — pushing a tenant's
// own NuGet packages is an enterprise-only capability. See the
// enterprise-tagged twin of this file and api.NuGetPublishExtension's
// doc. maxPushBytes is accepted (and ignored) only to keep this twin's
// signature matching the enterprise build's.
func newNuGetPublishExtension(database *bun.DB, gateway *cache.Gateway, usageStore usage.Store, entitlementChecker entitlement.Checker, maxPushBytes int64) api.NuGetPublishExtension {
	return nil
}
