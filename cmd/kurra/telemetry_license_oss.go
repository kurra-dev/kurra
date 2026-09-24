//go:build !enterprise

package main

import (
	"log/slog"

	"github.com/uptrace/bun"

	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/entitlement"
	"github.com/kurra-dev/kurra/internal/telemetry"
)

// newTelemetryLicenseHooks is a no-op in the OSS build — there's no
// license to correlate telemetry against, and no revocation to
// propagate. See the enterprise-tagged twin of this file.
func newTelemetryLicenseHooks(checker entitlement.Checker, database *bun.DB, auditLogger *audit.Logger, logger *slog.Logger) (telemetry.LicenseSource, telemetry.RevocationHandler) {
	return nil, nil
}
