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

// FindHostedName implements mavenpackage.Store.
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
	var groupID, artifactID string
	err := s.db.NewRaw(`SELECT p.tenant_id, p.registry_id, p.group_id, p.artifact_id FROM maven_packages p
			JOIN tenants t ON t.id = p.tenant_id
			WHERE t.organization_id = (SELECT organization_id FROM tenants WHERE id = ?)
			AND (? OR t.id = ?)
			AND p.registry_id <> ? AND lower(p.group_id) LIKE ANY (?)
			AND EXISTS (SELECT 1 FROM maven_package_versions v WHERE v.package_id = p.id AND v.state <> 'purged')
			ORDER BY p.created_at LIMIT 1`, tenantID, scope.OrgWide(), tenantID, excludeRegistryID, pgdialect.Array(patterns)).
		Scan(ctx, &found.TenantID, &found.RegistryID, &groupID, &artifactID)
	if errors.Is(err, sql.ErrNoRows) {
		return reservations.HostedName{}, false, nil
	}
	if err != nil {
		return reservations.HostedName{}, false, err
	}
	found.Name = groupID + ":" + artifactID
	return found, true, nil
}
