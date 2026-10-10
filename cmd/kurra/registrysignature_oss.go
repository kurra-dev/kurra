//go:build !enterprise

package main

import (
	"github.com/uptrace/bun"

	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/catalog"
	"github.com/kurra-dev/kurra/internal/entitlement"
	"github.com/kurra-dev/kurra/internal/signature"
)

// newSignatureChecker is nil in the OSS build: the registry signature policy
// is an enterprise-only capability (entitlement.FeatureRegistrySignatures is
// always false under entitlement.Static). The OSS build still verifies and
// records each file's signature. See the enterprise-tagged twin.
func newSignatureChecker(*bun.DB, entitlement.Checker, cache.SettingsResolver, catalog.Reader, *signature.Verifier) cache.SignatureChecker {
	return nil
}
