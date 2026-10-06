//go:build enterprise

package main

import (
	"github.com/uptrace/bun"

	"github.com/kurra-dev/kurra/enterprise/minage"
	minagepg "github.com/kurra-dev/kurra/enterprise/minage/postgres"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/entitlement"
)

// newMinAgeChecker wires the minimum release age policy (enterprise/minage).
// Always constructed, regardless of license: one process serves many
// organizations, and entitlement.FeatureMinimumAge is checked per
// organization inside the checker, so an unlicensed one is simply never
// gated — same shape as newTyposquatChecker. An ecosystem is covered when
// its adapter implements registry.ReleaseTimeAdapter.
func newMinAgeChecker(database *bun.DB, entitlementChecker entitlement.Checker, settings cache.SettingsResolver) cache.AgeChecker {
	return minage.NewChecker(entitlementChecker, settings, minagepg.New(database))
}
