//go:build enterprise

package main

import (
	"github.com/uptrace/bun"

	"github.com/kurra-dev/kurra/enterprise/minage"
	minagepg "github.com/kurra-dev/kurra/enterprise/minage/postgres"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/entitlement"
	"github.com/kurra-dev/kurra/internal/osv"
)

// newMinAgeChecker wires the minimum release age policy (enterprise/minage).
// Always constructed, regardless of license: one process serves many
// organizations, and entitlement.FeatureMinimumAge is checked per
// organization inside the checker, so an unlicensed one is simply never
// gated — same shape as newTyposquatChecker. An ecosystem is covered when
// its adapter implements registry.ReleaseTimeAdapter.
//
// osvStore answers the security-fix bypass: a version OSV names as the fix for
// an advisory skips the age check when a tenant turns the bypass on.
func newMinAgeChecker(database *bun.DB, entitlementChecker entitlement.Checker, settings cache.SettingsResolver, osvStore osv.Store) cache.AgeChecker {
	c := minage.NewChecker(entitlementChecker, settings, minagepg.New(database))
	c.Fixes = &minage.OSVFixes{Store: osvStore}
	return c
}
