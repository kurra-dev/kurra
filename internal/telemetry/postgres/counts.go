package postgres

import (
	"context"

	"github.com/uptrace/bun"

	"github.com/kurra-dev/kurra/internal/telemetry"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

// CountsSource resolves the point-in-time organization/tenant/upstream
// counts telemetry.Reporter reports once a day. Deliberately not
// layered through internal/org.Store or internal/registries.Store —
// neither exposes a deployment-wide count today, and adding one to either
// stable, widely-used interface for a single once-daily aggregate read
// would be a bigger change than this number is worth. tenancy.Store
// already has a deployment-wide CountTenants, reused directly; the
// other two counts are a plain read against their own tables — never on
// a request path, so the raw query has no measurable cost.
type CountsSource struct {
	db      *bun.DB
	tenancy tenancy.Store
}

// NewCountsSource wraps an already-connected, already-migrated database
// and an existing tenancy.Store (so tenant counting logic isn't
// duplicated).
func NewCountsSource(database *bun.DB, tenancyStore tenancy.Store) *CountsSource {
	return &CountsSource{db: database, tenancy: tenancyStore}
}

func (c *CountsSource) Counts(ctx context.Context) (telemetry.Counts, error) {
	tenantCount, err := c.tenancy.CountTenants(ctx)
	if err != nil {
		return telemetry.Counts{}, err
	}

	var orgCount int
	if err := c.db.NewSelect().
		Table("organizations").
		Where("deleted_at IS NULL").
		ColumnExpr("COUNT(*)").
		Scan(ctx, &orgCount); err != nil {
		return telemetry.Counts{}, err
	}

	// A mirror registry is an upstream; a removed one no longer counts.
	var upstreamCount int
	if err := c.db.NewRaw(
		"SELECT COUNT(*) FROM registries WHERE kind = 'mirror' AND state = 'active'",
	).Scan(ctx, &upstreamCount); err != nil {
		return telemetry.Counts{}, err
	}

	return telemetry.Counts{
		OrganizationCount: orgCount,
		TenantCount:       tenantCount,
		UpstreamCount:     upstreamCount,
	}, nil
}

var _ telemetry.CountsSource = (*CountsSource)(nil)
