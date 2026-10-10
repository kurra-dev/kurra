//go:build enterprise

package main

import (
	"context"
	"encoding/json"
	"log/slog"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/uptrace/bun"

	"github.com/kurra-dev/kurra/enterprise/advisoryblock"
	advisoryblockpg "github.com/kurra-dev/kurra/enterprise/advisoryblock/postgres"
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

// newAdvisoryBlockExtension wires up automatic, advisory-driven block
// verdicts (see the package doc of enterprise/advisoryblock). The license
// gate lives inside Checker.Check and Evaluator.Evaluate.
//
// It builds its own tenancy.CachedEffectiveSettings rather than reusing
// main.go's gateway.Settings, which is built later.
//
// The returned onChange closure is advisory.Resolver.OnChange-shaped and
// must be wired before the advisory sweep's job queue client starts. The
// returned extendRoutes registers the read-only admin view of computed
// verdicts.
//
// resolver and osvStore are main.go's shared instances, so a first-pull
// check reads through the same cache and TTL as every other caller. The
// Evaluator is not returned for reuse: main.go can't name enterprise types,
// so newOSVBlockSweepExtension builds its own identical one.
func newAdvisoryBlockExtension(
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
	invalidator cache.BlocklistInvalidator,
) (cache.BlocklistChecker, func(ctx context.Context, ecosystem string, nv advisory.NameVersion, hadOld bool, oldAdvisories, newAdvisories json.RawMessage), func(engine *gin.Engine, admin *gin.RouterGroup, deps api.Deps)) {
	store := advisoryblockpg.New(database)
	settings := tenancy.NewCachedEffectiveSettings(tenancyStore, orgStore)
	evaluator := &advisoryblock.Evaluator{Store: store, Settings: settings, Entitlement: entitlementChecker, AuditLogger: auditLogger, Invalidator: invalidator}
	checker := &advisoryblock.Checker{
		Store:            store,
		Entitlement:      entitlementChecker,
		Resolver:         resolver,
		OSVStore:         osvStore,
		Releases:         store,
		Sources:          store,
		Evaluator:        evaluator,
		Settings:         settings,
		SyncCheckTimeout: syncCheckTimeout,
		Logger:           logger,
	}

	extendRoutes := func(engine *gin.Engine, admin *gin.RouterGroup, deps api.Deps) {
		advisoryblock.RegisterAdminRoutes(admin, store)
	}

	return checker, newAdvisoryBlockOnChange(catalogReader, tenancyStore, evaluator, logger), extendRoutes
}

// newAdvisoryBlockOnChange builds the fan-out closure that turns one
// advisory.Resolver.OnChange firing (one version's advisories changed, no
// tenant context) into an Evaluator.Evaluate call for every tenant caching
// that version.
//
// A page-list or per-tenant failure is logged and skipped, never aborting
// the fan-out for the remaining tenants.
func newAdvisoryBlockOnChange(
	reader catalog.Reader,
	tenants tenancy.Store,
	evaluator *advisoryblock.Evaluator,
	logger *slog.Logger,
) func(ctx context.Context, ecosystem string, nv advisory.NameVersion, hadOld bool, oldAdvisories, newAdvisories json.RawMessage) {
	return func(ctx context.Context, ecosystem string, nv advisory.NameVersion, hadOld bool, oldAdvisories, newAdvisories json.RawMessage) {
		var cursor string
		for {
			page, err := reader.ListTenantsForVersion(ctx, ecosystem, nv.Name, nv.Version, catalog.DistinctVersionFilter{Cursor: cursor})
			if err != nil {
				logger.ErrorContext(ctx, "advisoryblock: list tenants for changed version",
					"ecosystem", ecosystem, "name", nv.Name, "version", nv.Version, "err", err)
				return
			}

			for _, tenantID := range page.TenantIDs {
				tenant, err := tenants.GetTenant(ctx, tenantID)
				if err != nil {
					logger.ErrorContext(ctx, "advisoryblock: resolve tenant's organization",
						"tenant_id", tenantID, "err", err)
					continue
				}

				if _, err := evaluator.Evaluate(ctx, tenant.OrganizationID, tenantID, ecosystem, nv.Name, nv.Version, newAdvisories); err != nil {
					logger.ErrorContext(ctx, "advisoryblock: evaluate changed version",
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
