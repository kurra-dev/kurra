//go:build !enterprise

package main

import (
	"context"

	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/config"
	"github.com/kurra-dev/kurra/internal/entitlement"
)

// newEntitlementChecker always returns entitlement.Static{} in the OSS
// build — there is no license to check, and unlike the enterprise twin
// this never refuses to start. See the enterprise-tagged twin of this
// file and the licensing design.
func newEntitlementChecker(ctx context.Context, cfg config.Config, auditLogger *audit.Logger) entitlement.Checker {
	return entitlement.Static{}
}
