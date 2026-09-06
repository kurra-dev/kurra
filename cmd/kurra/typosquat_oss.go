//go:build !enterprise

package main

import (
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/entitlement"
)

// newTyposquatChecker is nil in the OSS build — typo-squatting/name-abuse
// detection is an enterprise-only capability (entitlement.FeatureTyposquatDetection
// is always false under entitlement.Static regardless). See the
// enterprise-tagged twin of this file and the typosquatting design.
func newTyposquatChecker(entitlementChecker entitlement.Checker) cache.ReputationChecker {
	return nil
}
