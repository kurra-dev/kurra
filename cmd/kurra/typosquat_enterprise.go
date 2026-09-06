//go:build enterprise

package main

import (
	"github.com/kurra-dev/kurra/enterprise/typosquat"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/entitlement"
)

// newTyposquatChecker wires up fast-path typo-squatting/name-abuse
// detection (enterprise/typosquat) — see the OSS-tagged twin of this
// file and the typosquatting design.
//
// Always constructed here, regardless of license — like
// newUpstreamAccessChecker/newOrgAccessChecker, not like
// newCustomRolesExtension's route-registration gate. One kurra process
// serves many organizations, and licensing is decided per-organization
// (Principal.OrganizationID), not per-process: entitlement.FeatureTyposquatDetection
// is checked inside enterprise/typosquat.Checker.Check on every request,
// so an unlicensed organization simply always gets policy.Allow back
// from it, same effective behavior as this being nil in the OSS build.
func newTyposquatChecker(entitlementChecker entitlement.Checker) cache.ReputationChecker {
	idx := typosquat.NewPopularityIndex(typosquat.LoadEmbeddedSeed())
	return typosquat.NewChecker(typosquat.NewDetector(idx), entitlementChecker)
}
