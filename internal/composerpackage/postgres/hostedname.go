package postgres

import (
	"context"
	"database/sql"
	"errors"

	"github.com/uptrace/bun/dialect/pgdialect"

	"github.com/kurra-dev/kurra/internal/reservations"
)

// zeroUUID stands in for "no registry to exclude".
const zeroUUID = "00000000-0000-0000-0000-000000000000"

// FindHostedName implements composerpackage.Store.
func (s *Store) FindHostedName(ctx context.Context, scope reservations.NameScope, tenantID string, globs []string, excludeRegistryID string) (reservations.HostedName, bool, error) {
	if len(globs) == 0 {
		return reservations.HostedName{}, false, nil
	}
	if excludeRegistryID == "" {
		excludeRegistryID = zeroUUID
	}
	patterns := make([]string, len(globs))
	for i, g := range globs {
		patterns[i] = reservations.LikePattern(g)
	}
	var found reservations.HostedName
	var vendor, name string
	err := s.db.NewRaw(`SELECT p.tenant_id, p.registry_id, p.vendor, p.name FROM composer_packages p
			JOIN tenants t ON t.id = p.tenant_id
			WHERE t.organization_id = (SELECT organization_id FROM tenants WHERE id = ?)
			AND (? OR t.id = ?)
			AND p.registry_id <> ? AND p.vendor LIKE ANY (?)
			AND EXISTS (SELECT 1 FROM composer_package_versions v WHERE v.package_id = p.id AND v.state NOT IN ('purged', 'pending'))
			ORDER BY p.created_at LIMIT 1`, tenantID, scope.OrgWide(), tenantID, excludeRegistryID, pgdialect.Array(patterns)).
		Scan(ctx, &found.TenantID, &found.RegistryID, &vendor, &name)
	if errors.Is(err, sql.ErrNoRows) {
		return reservations.HostedName{}, false, nil
	}
	if err != nil {
		return reservations.HostedName{}, false, err
	}
	found.Name = vendor + "/" + name
	return found, true, nil
}
