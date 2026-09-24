//go:build enterprise

package main

import (
	"context"
	"log/slog"
	"slices"
	"time"

	"github.com/uptrace/bun"

	"github.com/kurra-dev/kurra/enterprise/license"
	licensepg "github.com/kurra-dev/kurra/enterprise/license/postgres"
	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/entitlement"
	"github.com/kurra-dev/kurra/internal/telemetry"
)

// newTelemetryLicenseHooks builds the two enterprise-only pieces
// internal/telemetry.Reporter needs to also cover what
// enterprise/licensetelemetry (now retired) used to do on its own —
// see the telemetry design's "Relationship to
// enterprise/licensetelemetry" section. Returns (nil, nil), the OSS
// twin's exact behavior, if checker isn't really a *license.Checker
// (never happens in a real enterprise build, but keeps this safe rather
// than panicking on an unexpected entitlement.Checker implementation).
func newTelemetryLicenseHooks(checker entitlement.Checker, database *bun.DB, auditLogger *audit.Logger, logger *slog.Logger) (telemetry.LicenseSource, telemetry.RevocationHandler) {
	lc, ok := checker.(*license.Checker)
	if !ok {
		return nil, nil
	}

	source := &licenseSourceAdapter{checker: lc}
	stateStore := licensepg.New(database)
	onRevocation := func(ctx context.Context, licenseID string, revoked bool) {
		applyRevocation(ctx, lc, stateStore, auditLogger, logger, licenseID, revoked)
	}
	return source, onRevocation
}

// licenseSourceAdapter adapts *license.Checker to telemetry.LicenseSource.
type licenseSourceAdapter struct {
	checker *license.Checker
}

func (a *licenseSourceAdapter) Current(_ context.Context) (licenseID, organizationID, telemetrySecret string, ok bool) {
	id := a.checker.LicenseID()
	if id == "" {
		return "", "", "", false
	}
	return id, a.checker.OrganizationID(), a.checker.TelemetrySecret(), true
}

// applyRevocation is the direct replacement for
// enterprise/licensetelemetry.Client.applyResponse — same logic
// (RevokedLicenseIDs bookkeeping, audit trail, Checker.SetRevoked),
// just invoked from internal/telemetry.Reporter's OnRevocation hook
// instead of that retired package's own response-handling code.
func applyRevocation(ctx context.Context, checker *license.Checker, stateStore license.StateStore, auditLogger *audit.Logger, logger *slog.Logger, licenseID string, revoked bool) {
	state, err := stateStore.Get(ctx)
	if err != nil {
		logger.Warn("telemetry: read deployment state for revocation", "err", err)
		return
	}

	wasRevoked := slices.Contains(state.RevokedLicenseIDs, licenseID)
	switch {
	case revoked && !wasRevoked:
		state.RevokedLicenseIDs = append(state.RevokedLicenseIDs, licenseID)
		logger.Error("telemetry: this license has been revoked", "license_id", licenseID)
		recordLicenseAudit(ctx, auditLogger, logger, "license.revoked", licenseID)
	case !revoked && wasRevoked:
		filtered := state.RevokedLicenseIDs[:0]
		for _, id := range state.RevokedLicenseIDs {
			if id != licenseID {
				filtered = append(filtered, id)
			}
		}
		state.RevokedLicenseIDs = filtered
		logger.Info("telemetry: this license's revocation has been lifted", "license_id", licenseID)
		recordLicenseAudit(ctx, auditLogger, logger, "license.unrevoked", licenseID)
	}
	state.RevocationCheckedAt = time.Now()

	if err := stateStore.Save(ctx, state); err != nil {
		logger.Warn("telemetry: save deployment state", "err", err)
	}
	checker.SetRevoked(revoked)
}

// recordLicenseAudit mirrors enterprise/licensetelemetry.Client's own
// recordAudit — no TenantID/OrganizationID: this is a deployment-wide
// license event, not scoped to one tenant/org.
func recordLicenseAudit(ctx context.Context, auditLogger *audit.Logger, logger *slog.Logger, action, licenseID string) {
	if auditLogger == nil {
		return
	}
	if err := auditLogger.Record(ctx, audit.Event{Actor: "system", Action: action, Detail: "license_id=" + licenseID}); err != nil {
		logger.Warn("audit record failed", "err", err)
	}
}
