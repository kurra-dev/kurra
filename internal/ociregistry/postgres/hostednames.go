package postgres

import (
	"context"
	"database/sql"
	"errors"

	"github.com/uptrace/bun/dialect/pgdialect"

	"github.com/kurra-dev/kurra/internal/ociregistry"
	"github.com/kurra-dev/kurra/internal/reservations"
)

var _ ociregistry.HostedNames = (*Store)(nil)

// zeroUUID stands in for "no registry to exclude".
const zeroUUID = "00000000-0000-0000-0000-000000000000"

// FindHostedRepo implements ociregistry.HostedNames.
func (st *Store) FindHostedRepo(ctx context.Context, scope reservations.NameScope, tenantID string, globs []string, excludeRegistryID string) (reservations.HostedName, bool, error) {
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
	err := st.db.NewRaw(`SELECT r.tenant_id, r.registry_id, r.name FROM oci_repos r
			JOIN tenants t ON t.id = r.tenant_id
			WHERE t.organization_id = (SELECT organization_id FROM tenants WHERE id = ?)
			AND (? OR t.id = ?)
			AND r.registry_id <> ? AND lower(r.name) LIKE ANY (?)
			AND EXISTS (SELECT 1 FROM oci_repo_manifests rm WHERE rm.repo_id = r.id)
			ORDER BY r.created_at LIMIT 1`, tenantID, scope.OrgWide(), tenantID, excludeRegistryID, pgdialect.Array(patterns)).
		Scan(ctx, &found.TenantID, &found.RegistryID, &found.Name)
	if errors.Is(err, sql.ErrNoRows) {
		return reservations.HostedName{}, false, nil
	}
	if err != nil {
		return reservations.HostedName{}, false, err
	}
	return found, true, nil
}

// RepoPurged implements ociregistry.HostedNames.
func (st *Store) RepoPurged(ctx context.Context, tenantID, repo string) (bool, error) {
	var left bool
	err := st.db.NewRaw(`SELECT EXISTS (
			SELECT 1 FROM oci_repo_manifests rm JOIN oci_repos r ON r.id = rm.repo_id
			WHERE r.tenant_id = ? AND r.name = ?)`, tenantID, repo).Scan(ctx, &left)
	return !left, err
}
