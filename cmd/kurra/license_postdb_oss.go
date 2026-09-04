//go:build !enterprise

package main

import (
	"context"

	"github.com/uptrace/bun"

	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/entitlement"
)

// verifyLicensePostDB is a no-op in the OSS build — see the
// enterprise-tagged twin of this file and the licensing design.
func verifyLicensePostDB(ctx context.Context, database *bun.DB, checker entitlement.Checker, auditLogger *audit.Logger) {
}
