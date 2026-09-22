//go:build enterprise

package main

import (
	"context"
	"encoding/json"
	"log/slog"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/uptrace/bun"

	"github.com/kurra-dev/kurra/enterprise/advisoryquarantine"
	advisoryquarantinepg "github.com/kurra-dev/kurra/enterprise/advisoryquarantine/postgres"
	"github.com/kurra-dev/kurra/internal/advisory"
	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/catalog"
	"github.com/kurra-dev/kurra/internal/entitlement"
	"github.com/kurra-dev/kurra/internal/org"
	"github.com/kurra-dev/kurra/internal/osv"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

// newAdvisoryQuarantineExtension wires up automatic, npm-advisory-driven
// quarantine/block verdicts — see the OSS-tagged twin of this file and
// enterprise/advisoryquarantine's package doc. Always wired in here, like
// newArtifactGovernanceChecker — the license gate lives inside
// advisoryquarantine.Checker.Check/Evaluator.Evaluate themselves.
//
// Builds its own tenancy.CachedEffectiveSettings instance rather than
// reusing main.go's gateway.Settings (built later in the file, for the
// unrelated purpose of request-time settings resolution) — a second small
// cache is harmless, and avoids a construction-order dependency between
// this and that.
//
// The returned onChange closure is advisory.Resolver.OnChange-shaped —
// see main.go's own comment at the assignment for why it must be wired
// before the advisory sweep's job queue client starts.
//
// The returned extendRoutes registers the read-only admin view onto
// computed verdicts (enterprise/advisoryquarantine.RegisterAdminRoutes) —
// mirrors newArtifactGovernanceChecker's own (checker, extendRoutes)
// shape, just with a third value since this function already returned
// two (checker, onChange) before this route existed.
//
// auditLogger is threaded into the Evaluator so a sweep-driven
// quarantine/block transition is recorded — see
// advisoryquarantine.Evaluator.AuditLogger's doc. Optional; nil (as in
// tests that don't care about audit trails) just means these events go
// unrecorded, same posture as every other optional audit call site.
//
// resolver and syncCheckTimeout thread into checker.Resolver/
// SyncCheckTimeout — see advisoryquarantine.Checker.checkFirstPullNPM's
// doc. resolver is main.go's own advisoryResolver instance (the same one
// passed to newAdvisorySweepExtension), never a second Resolver — a
// first-pull check that happens to already be cached (another tenant's
// audit call, or a sweep tick, beat this one to it) is then a pure cache
// read through the exact same Store/TTL every other caller shares.
//
// osvStore is main.go's own osv/postgres.Store instance (Deps.OSV) —
// threaded into checker.OSVStore for checkFirstPullOSV
// (cargo/go/maven/nuget), never a second Store, same "one shared
// instance" posture as resolver above.
//
// Does NOT return its *advisoryquarantine.Evaluator for
// newOSVQuarantineSweepExtension to reuse, unlike resolver/osvStore
// above: main.go itself carries no build tag and so can never hold a
// concrete enterprise/advisoryquarantine type by name in either build.
// newOSVQuarantineSweepExtension instead builds its own Evaluator over
// the same database/tenancyStore/orgStore/entitlementChecker/
// auditLogger main.go already has — Evaluator carries no state of its
// own beyond those fields (unlike Resolver, which owns a real in-
// process concern — its FetchBatch closure — worth sharing), so two
// independently-built instances behave identically; see that file.
func newAdvisoryQuarantineExtension(
	database *bun.DB,
	entitlementChecker entitlement.Checker,
	catalogReader catalog.Reader,
	tenancyStore tenancy.Store,
	orgStore org.Store,
	auditLogger *audit.Logger,
	resolver *advisory.Resolver,
	osvStore osv.Store,
	syncCheckTimeout time.Duration,
	logger *slog.Logger,
) (cache.BlocklistChecker, func(ctx context.Context, ecosystem string, nv advisory.NameVersion, hadOld bool, oldAdvisories, newAdvisories json.RawMessage), func(engine *gin.Engine, admin *gin.RouterGroup, deps api.Deps)) {
	store := advisoryquarantinepg.New(database)
	settings := tenancy.NewCachedEffectiveSettings(tenancyStore, orgStore)
	evaluator := &advisoryquarantine.Evaluator{Store: store, Settings: settings, Entitlement: entitlementChecker, AuditLogger: auditLogger}
	checker := &advisoryquarantine.Checker{
		Store:            store,
		Entitlement:      entitlementChecker,
		Resolver:         resolver,
		OSVStore:         osvStore,
		Evaluator:        evaluator,
		Settings:         settings,
		SyncCheckTimeout: syncCheckTimeout,
		Logger:           logger,
	}

	extendRoutes := func(engine *gin.Engine, admin *gin.RouterGroup, deps api.Deps) {
		advisoryquarantine.RegisterAdminRoutes(admin, store)
	}

	return checker, newAdvisoryQuarantineOnChange(catalogReader, tenancyStore, evaluator, logger), extendRoutes
}

// newAdvisoryQuarantineOnChange builds the fan-out closure that turns one
// internal/advisory.Resolver.OnChange firing — one (ecosystem, name,
// version)'s advisories genuinely changed, no per-request tenant context
// (the periodic sweep is cross-tenant by nature) — into a
// advisoryquarantine.Evaluator.Evaluate call for every tenant actually
// caching that exact version.
//
// Split out from newAdvisoryQuarantineExtension so it's unit-testable
// against fake catalog.Reader/tenancy.Store and a real *advisoryquarantine.
// Evaluator over fake Store/Settings/Entitlement, without a database.
//
// A page-list or per-tenant failure is logged and skipped, never allowed
// to abort the fan-out — one tenant's Store write failure (or a
// ListTenantsForVersion page erroring partway through) must not stop
// every other affected tenant's re-evaluation.
func newAdvisoryQuarantineOnChange(
	reader catalog.Reader,
	tenants tenancy.Store,
	evaluator *advisoryquarantine.Evaluator,
	logger *slog.Logger,
) func(ctx context.Context, ecosystem string, nv advisory.NameVersion, hadOld bool, oldAdvisories, newAdvisories json.RawMessage) {
	return func(ctx context.Context, ecosystem string, nv advisory.NameVersion, hadOld bool, oldAdvisories, newAdvisories json.RawMessage) {
		var cursor string
		for {
			page, err := reader.ListTenantsForVersion(ctx, ecosystem, nv.Name, nv.Version, catalog.DistinctVersionFilter{Cursor: cursor})
			if err != nil {
				logger.ErrorContext(ctx, "advisoryquarantine: list tenants for changed version",
					"ecosystem", ecosystem, "name", nv.Name, "version", nv.Version, "err", err)
				return
			}

			for _, tenantID := range page.TenantIDs {
				tenant, err := tenants.GetTenant(ctx, tenantID)
				if err != nil {
					logger.ErrorContext(ctx, "advisoryquarantine: resolve tenant's organization",
						"tenant_id", tenantID, "err", err)
					continue
				}

				if _, err := evaluator.Evaluate(ctx, tenant.OrganizationID, tenantID, ecosystem, nv.Name, nv.Version, newAdvisories); err != nil {
					logger.ErrorContext(ctx, "advisoryquarantine: evaluate changed version",
						"tenant_id", tenantID, "organization_id", tenant.OrganizationID,
						"ecosystem", ecosystem, "name", nv.Name, "version", nv.Version, "err", err)
					continue
				}
			}

			if !page.HasMore {
				return
			}
			cursor = page.NextCursor
		}
	}
}
