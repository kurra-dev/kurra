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

// FindHostedName implements gomodpackage.Store.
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
	// An escaped path is the lowercase path with "!" before each capital, and
	// a module path holds no "!", so dropping them gives the case-folded path.
	var found reservations.HostedName
	err := s.db.NewRaw(`SELECT m.tenant_id, m.registry_id, replace(m.escaped_module, '!', '') FROM go_modules m
			JOIN tenants t ON t.id = m.tenant_id
			WHERE t.organization_id = (SELECT organization_id FROM tenants WHERE id = ?)
			AND (? OR t.id = ?)
			AND m.registry_id <> ? AND replace(m.escaped_module, '!', '') LIKE ANY (?)
			AND EXISTS (SELECT 1 FROM go_module_versions v WHERE v.module_id = m.id AND v.state <> 'purged')
			ORDER BY m.created_at LIMIT 1`, tenantID, scope.OrgWide(), tenantID, excludeRegistryID, pgdialect.Array(patterns)).
		Scan(ctx, &found.TenantID, &found.RegistryID, &found.Name)
	if errors.Is(err, sql.ErrNoRows) {
		return reservations.HostedName{}, false, nil
	}
	if err != nil {
		return reservations.HostedName{}, false, err
	}
	return found, true, nil
}
