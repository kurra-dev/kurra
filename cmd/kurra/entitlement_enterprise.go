//go:build enterprise

package main

import (
	"os"

	"github.com/kurra-dev/kurra/enterprise/license"
	"github.com/kurra-dev/kurra/internal/config"
	"github.com/kurra-dev/kurra/internal/entitlement"
)

// newEntitlementChecker loads a license from KURRA_LICENSE_FILE, read
// directly from the environment rather than through config.Config — same
// posture as KURRA_VALKEY_* (see newRateLimitBackends's enterprise twin):
// an enterprise-only setting has no reason to exist in the shared OSS
// Config struct. An empty/missing/invalid/expired license degrades
// gracefully — see license.Load's doc.
func newEntitlementChecker(cfg config.Config) entitlement.Checker {
	return license.Load(os.Getenv("KURRA_LICENSE_FILE"))
}
