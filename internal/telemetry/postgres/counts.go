package postgres

import (
	"context"

	"github.com/uptrace/bun"

	"github.com/kurra-dev/kurra/internal/telemetry"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

// CountsSource resolves the point-in-time organization/tenant/upstream
// counts telemetry.Reporter reports once a day. Deliberately not
// layered through internal/org.Store/internal/upstream.Store — neither
// exposes a deployment-wide count today (org.Store has none at all;
// upstream.Store.CountUpstreams is per-tenant), and adding one to either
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

	// oci_upstreams/apt_upstreams are hard-deleted (ON DELETE CASCADE off
	// their parent tenant, no soft-delete column), so a plain COUNT(*)
	// across both — kurra's two independent multi-upstream tables — is
	// the deployment-wide upstream count with no extra filtering needed.
	var upstreamCount int
	if err := c.db.NewRaw(
		"SELECT (SELECT COUNT(*) FROM oci_upstreams) + (SELECT COUNT(*) FROM apt_upstreams)",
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
