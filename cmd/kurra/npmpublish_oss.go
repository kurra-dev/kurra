//go:build !enterprise

package main

import (
	"github.com/uptrace/bun"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/entitlement"
	"github.com/kurra-dev/kurra/internal/usage"
)

// newNpmPublishExtension is nil in the OSS build — publishing a tenant's
// own npm packages is an enterprise-only capability. See the
// enterprise-tagged twin of this file and api.NpmPublishExtension's doc.
// provenanceIngester and maxPublishBytes are accepted (and ignored) only
// to keep this twin's signature matching the enterprise build's.
func newNpmPublishExtension(database *bun.DB, gateway *cache.Gateway, usageStore usage.Store, entitlementChecker entitlement.Checker, provenanceIngester any, maxPublishBytes int64) api.NpmPublishExtension {
	return nil
}
