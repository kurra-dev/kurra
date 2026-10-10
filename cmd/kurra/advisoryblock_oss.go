//go:build !enterprise

package main

import (
	"context"
	"encoding/json"
	"log/slog"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/uptrace/bun"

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

// newAdvisoryBlockExtension is a no-op in the OSS build — automatic
// advisory-driven blocking is an enterprise-only capability. Every
// parameter is accepted (matching the enterprise twin) and ignored.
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
	return nil, nil, nil
}
