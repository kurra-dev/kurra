//go:build enterprise

package main

import (
	"log/slog"
	"time"

	"github.com/riverqueue/river"
	"github.com/uptrace/bun"

	"github.com/kurra-dev/kurra/enterprise/advisoryblock"
	advisoryblockpg "github.com/kurra-dev/kurra/enterprise/advisoryblock/postgres"
	"github.com/kurra-dev/kurra/internal/advisory"
	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/catalog"
	"github.com/kurra-dev/kurra/internal/entitlement"
	"github.com/kurra-dev/kurra/internal/jobqueue"
	"github.com/kurra-dev/kurra/internal/org"
	"github.com/kurra-dev/kurra/internal/osv"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

// newOSVBlockSweepExtension wires up a recurring walk of every cached
// cargo/go/maven/nuget (name, version) across all tenants, re-evaluating
// each against kurra's OSV.dev sync (advisoryblock.Sweep). It catches
// artifacts cached before their OSV advisory existed.
//
// It builds its own Store and Evaluator rather than sharing
// newAdvisoryBlockExtension's, since main.go carries no build tag and
// can't hold the concrete enterprise types; the Evaluator holds no state
// beyond its fields, so two instances behave identically.
func newOSVBlockSweepExtension(
	reg *jobqueue.Registry,
	database *bun.DB,
	catalogReader catalog.Reader,
	tenancyStore tenancy.Store,
	orgStore org.Store,
	osvStore osv.Store,
	resolver *advisory.Resolver,
	entitlementChecker entitlement.Checker,
	auditLogger *audit.Logger,
	interval time.Duration,
	logger *slog.Logger,
	invalidator cache.BlocklistInvalidator,
) {
	store := advisoryblockpg.New(database)
	settings := tenancy.NewCachedEffectiveSettings(tenancyStore, orgStore)
	evaluator := &advisoryblock.Evaluator{Store: store, Settings: settings, Entitlement: entitlementChecker, AuditLogger: auditLogger, Invalidator: invalidator}

	jobqueue.Register(reg, &advisoryblock.SweepWorker{
		Reader:    catalogReader,
		Tenants:   tenancyStore,
		OSVStore:  osvStore,
		Resolver:  resolver,
		Evaluator: evaluator,
		Logger:    logger,
	})
	reg.AddPeriodic(interval, func() river.JobArgs { return advisoryblock.SweepArgs{} })
}
