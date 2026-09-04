//go:build !enterprise

package main

import (
	"context"
	"log/slog"

	"github.com/uptrace/bun"

	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/config"
	"github.com/kurra-dev/kurra/internal/entitlement"
)

// newLicenseTelemetryRunner is nil in the OSS build — the optional
// check-in described in the licensing design is an enterprise-only
// capability (there's no license to report on in OSS). See the
// enterprise-tagged twin of this file.
func newLicenseTelemetryRunner(cfg config.Config, database *bun.DB, checker entitlement.Checker, logger *slog.Logger, auditLogger *audit.Logger) func(ctx context.Context) {
	return nil
}
