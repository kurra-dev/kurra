//go:build !enterprise

package main

import (
	"github.com/kurra-dev/kurra/internal/config"
	"github.com/kurra-dev/kurra/internal/entitlement"
)

// newEntitlementChecker always returns entitlement.Static{} in the OSS
// build — there is no license to check. See the enterprise-tagged twin
// of this file.
func newEntitlementChecker(cfg config.Config) entitlement.Checker {
	return entitlement.Static{}
}
