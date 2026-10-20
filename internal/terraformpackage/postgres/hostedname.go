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

// likePatterns turns globs into LIKE patterns, and the registry to exclude
// into a value the query can compare with.
func likePatterns(globs []string, excludeRegistryID string) ([]string, string) {
	if excludeRegistryID == "" {
		excludeRegistryID = zeroUUID
	}
	patterns := make([]string, len(globs))
	for i, g := range globs {
		patterns[i] = reservations.LikePattern(g)
	}
	return patterns, excludeRegistryID
}

// FindHostedName implements terraformpackage.Store.
func (s *Store) FindHostedName(ctx context.Context, scope reservations.NameScope, tenantID string, globs []string, excludeRegistryID string) (reservations.HostedName, bool, error) {
	if len(globs) == 0 {
		return reservations.HostedName{}, false, nil
	}
	patterns, exclude := likePatterns(globs, excludeRegistryID)
	var found reservations.HostedName
	var namespace, name, system string
	err := s.db.NewRaw(`SELECT p.tenant_id, p.registry_id, p.namespace, p.name, p.system FROM terraform_module_packages p
			JOIN tenants t ON t.id = p.tenant_id
			WHERE t.organization_id = (SELECT organization_id FROM tenants WHERE id = ?)
			AND (? OR t.id = ?)
			AND p.registry_id <> ? AND lower(p.namespace) LIKE ANY (?)
			AND EXISTS (SELECT 1 FROM terraform_module_package_versions v WHERE v.package_id = p.id AND v.state <> 'purged')
			ORDER BY p.created_at LIMIT 1`, tenantID, scope.OrgWide(), tenantID, exclude, pgdialect.Array(patterns)).
		Scan(ctx, &found.TenantID, &found.RegistryID, &namespace, &name, &system)
	if errors.Is(err, sql.ErrNoRows) {
		return reservations.HostedName{}, false, nil
	}
	if err != nil {
		return reservations.HostedName{}, false, err
	}
	found.Name = namespace + "/" + name + "/" + system
	return found, true, nil
}

// FindHostedName implements terraformpackage.ProviderStore.
func (s *ProviderStore) FindHostedName(ctx context.Context, scope reservations.NameScope, tenantID string, globs []string, excludeRegistryID string) (reservations.HostedName, bool, error) {
	if len(globs) == 0 {
		return reservations.HostedName{}, false, nil
	}
	patterns, exclude := likePatterns(globs, excludeRegistryID)
	var found reservations.HostedName
	var namespace, typ string
	err := s.db.NewRaw(`SELECT p.tenant_id, p.registry_id, p.namespace, p.type FROM terraform_providers p
			JOIN tenants t ON t.id = p.tenant_id
			WHERE t.organization_id = (SELECT organization_id FROM tenants WHERE id = ?)
			AND (? OR t.id = ?)
			AND p.registry_id <> ? AND lower(p.namespace) LIKE ANY (?)
			AND EXISTS (SELECT 1 FROM terraform_provider_versions v WHERE v.provider_id = p.id AND v.state <> 'purged')
			ORDER BY p.created_at LIMIT 1`, tenantID, scope.OrgWide(), tenantID, exclude, pgdialect.Array(patterns)).
		Scan(ctx, &found.TenantID, &found.RegistryID, &namespace, &typ)
	if errors.Is(err, sql.ErrNoRows) {
		return reservations.HostedName{}, false, nil
	}
	if err != nil {
		return reservations.HostedName{}, false, err
	}
	found.Name = namespace + "/" + typ
	return found, true, nil
}
