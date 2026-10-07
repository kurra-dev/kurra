//go:build !enterprise

package main

import (
	"github.com/uptrace/bun"

	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/entitlement"
	"github.com/kurra-dev/kurra/internal/osv"
)

// newMinAgeChecker is nil in the OSS build: the minimum release age policy
// is an enterprise-only capability (entitlement.FeatureMinimumAge is always
// false under entitlement.Static). See the enterprise-tagged twin.
func newMinAgeChecker(*bun.DB, entitlement.Checker, cache.SettingsResolver, osv.Store) cache.AgeChecker {
	return nil
}
