//go:build enterprise

package main

import (
	"context"
	"log/slog"
	"os"

	"github.com/kurra-dev/kurra/enterprise/license"
	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/config"
	"github.com/kurra-dev/kurra/internal/entitlement"
)

// exitInvalidLicense is a dedicated exit code (EX_CONFIG, the BSD
// sysexits convention kurra's other startup config-validation failures
// already follow in spirit via log.Fatalf) so an orchestrator's restart
// policy can tell "your license is broken, fix your config" apart from a
// generic crash-loop.
const exitInvalidLicense = 78

// newEntitlementChecker loads and verifies a license from
// KURRA_LICENSE_FILE, read directly from the environment rather than
// through config.Config — same posture as KURRA_VALKEY_* (see
// newRateLimitBackends's enterprise twin): an enterprise-only setting has
// no reason to exist in the shared OSS Config struct.
//
// Called as one of the very first things main does (see main.go), before
// observability/db/anything else stands up — see the licensing design's
// "Startup: fail-fast, moved earlier" section for why. Two distinct
// postures, both deliberate:
//
//   - KURRA_LICENSE_FILE unset: a legitimate "not licensed yet" state —
//     starts normally, OSS-equivalent entitlement (entitlement.Static{}'s
//     behavior, via license.Empty()).
//   - KURRA_LICENSE_FILE set but missing/unreadable/malformed/signature-
//     invalid/expired: refuses to start. A configured license is a claim
//     the operator is making about their entitlement, not an operational
//     nicety like KURRA_URL_SIGNING_KEY that's fine to silently fall back
//     from — see license.Verify's doc. This reverses the previous
//     always-degrades-gracefully behavior documented on license.Load,
//     which stays in the package for the (still real) unset-path case
//     and for tests.
func newEntitlementChecker(ctx context.Context, cfg config.Config, auditLogger *audit.Logger) entitlement.Checker {
	path := os.Getenv("KURRA_LICENSE_FILE")
	if path == "" {
		slog.Warn("kurra-enterprise: KURRA_LICENSE_FILE not set — running with OSS-equivalent entitlement")
		return license.Empty()
	}
	checker, err := license.Verify(path)
	if err != nil {
		slog.Error("kurra-enterprise: refusing to start — invalid license",
			"path", path, "err", err)
		auditLogger.Record(ctx, audit.Event{
			Actor: "system", Action: "license.reject",
			Detail: "startup refused: " + err.Error(),
		})
		os.Exit(exitInvalidLicense)
	}
	slog.Info("kurra-enterprise: license verified", "license_id", checker.LicenseID())
	auditLogger.Record(ctx, audit.Event{
		Actor: "system", Action: "license.verify",
		Detail: "license_id=" + checker.LicenseID(),
	})
	return checker
}
