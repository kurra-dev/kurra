//go:build !enterprise

package main

import (
	"github.com/uptrace/bun"

	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/catalog"
	"github.com/kurra-dev/kurra/internal/entitlement"
	"github.com/kurra-dev/kurra/internal/signature"
)

// newAttestationChecker is nil in the OSS build: the build attestation policy
// is an enterprise-only capability (entitlement.FeatureRegistrySignatures is
// always false under entitlement.Static). The OSS build still verifies and
// records each file's attestation. See the enterprise-tagged twin.
func newAttestationChecker(*bun.DB, entitlement.Checker, cache.SettingsResolver, catalog.Reader, *signature.Verifier) cache.AttestationChecker {
	return nil
}
