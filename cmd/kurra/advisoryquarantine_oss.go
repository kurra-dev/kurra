//go:build !enterprise

package main

import (
	"context"
	"encoding/json"
	"log/slog"

	"github.com/uptrace/bun"

	"github.com/kurra-dev/kurra/internal/advisory"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/catalog"
	"github.com/kurra-dev/kurra/internal/entitlement"
	"github.com/kurra-dev/kurra/internal/org"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

// newAdvisoryQuarantineExtension is nil/no-op in the OSS build —
// automatic npm-advisory-driven quarantine/block verdicts are an
// enterprise-only capability. See the enterprise-tagged twin of this
// file and enterprise/advisoryquarantine's package doc.
func newAdvisoryQuarantineExtension(
	database *bun.DB,
	entitlementChecker entitlement.Checker,
	catalogReader catalog.Reader,
	tenancyStore tenancy.Store,
	orgStore org.Store,
	logger *slog.Logger,
) (cache.BlocklistChecker, func(ctx context.Context, ecosystem string, nv advisory.NameVersion, hadOld bool, oldAdvisories, newAdvisories json.RawMessage)) {
	return nil, nil
}
