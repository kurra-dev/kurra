package postgres

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/uptrace/bun"

	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/terraformpackage"
	"github.com/kurra-dev/kurra/internal/tombstones"
	tombstonespg "github.com/kurra-dev/kurra/internal/tombstones/postgres"
)

// lockPackageByID selects the module row for update inside tx.
func lockPackageByID(ctx context.Context, tx bun.Tx, id string, row *dbPackage) error {
	err := tx.NewSelect().Model(row).Where("id = ?", id).For("UPDATE").Scan(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return terraformpackage.ErrNotFound
	}
	return err
}

// versionRow locks the non-pending row of the module that holds the version
// spelled version. ok is false when version is not a semantic version or the
// module has no such row.
func versionRow(ctx context.Context, tx bun.Tx, packageID, version string) (row dbVersion, ok bool, err error) {
	key, perr := terraformpackage.VersionKey(version)
	if perr != nil {
		return row, false, nil
	}
	err = tx.NewSelect().Model(&row).
		Where("package_id = ?", packageID).
		Where("version_key = ?", key).
		Where("state <> ?", terraformpackage.StatePending).
		For("UPDATE").Scan(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return row, false, nil
	}
	return row, err == nil, err
}

// touchPackage records that the module changed. The caller holds its lock.
func touchPackage(ctx context.Context, tx bun.Tx, pkg *dbPackage) error {
	_, err := tx.NewUpdate().Model(pkg).Set("updated_at = now()").Where("id = ?", pkg.ID).Returning("*").Exec(ctx)
	return err
}

// removeTx removes the ready row v and writes its removed tombstone in the
// same transaction. The caller holds the module lock.
func removeTx(ctx context.Context, tx bun.Tx, pkg dbPackage, v *dbVersion, by, reason string) error {
	if _, err := tx.NewUpdate().Model(v).
		Set("state = ?", terraformpackage.StateRemoved).
		Set("removed_at = now()").
		Set("removed_by = ?", by).
		Where("id = ?", v.ID).
		Returning("*").Exec(ctx); err != nil {
		return err
	}
	_, _, err := tombstonespg.Add(ctx, tx, pkg.TenantID, pkg.RegistryID, registries.Terraform,
		terraformpackage.ModuleName(pkg.Namespace, pkg.Name, pkg.System), v.VersionKey, tombstones.KindRemoved, reason, by)
	return err
}

func (s *Store) RemoveVersion(ctx context.Context, tenantID, registryID, namespace, name, system, version, by, reason string) (terraformpackage.Package, terraformpackage.Version, error) {
	var pkg dbPackage
	var out dbVersion
	err := s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		if err := lockPackage(ctx, tx, tenantID, registryID, namespace, name, system, &pkg); err != nil {
			return err
		}
		row, ok, err := versionRow(ctx, tx, pkg.ID, version)
		if err != nil {
			return err
		}
		if !ok || row.State != terraformpackage.StateReady {
			return terraformpackage.ErrNotFound
		}
		if err := removeTx(ctx, tx, pkg, &row, by, reason); err != nil {
			return err
		}
		out = row
		return touchPackage(ctx, tx, &pkg)
	})
	if err != nil {
		return terraformpackage.Package{}, terraformpackage.Version{}, err
	}
	return pkg.toDomain(), out.toDomain(), nil
}

func (s *Store) RemovePackage(ctx context.Context, tenantID, registryID, namespace, name, system, by, reason string) (terraformpackage.Package, []terraformpackage.Version, error) {
	var pkg dbPackage
	var out []terraformpackage.Version
	err := s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		out = nil
		if err := lockPackage(ctx, tx, tenantID, registryID, namespace, name, system, &pkg); err != nil {
			return err
		}
		var rows []dbVersion
		if err := tx.NewSelect().Model(&rows).
			Where("package_id = ?", pkg.ID).
			Where("state = ?", terraformpackage.StateReady).
			Order("created_at", "id").
			For("UPDATE").Scan(ctx); err != nil {
			return err
		}
		if len(rows) == 0 {
			return terraformpackage.ErrNotFound
		}
		for i := range rows {
			if err := removeTx(ctx, tx, pkg, &rows[i], by, reason); err != nil {
				return err
			}
			out = append(out, rows[i].toDomain())
		}
		return touchPackage(ctx, tx, &pkg)
	})
	if err != nil {
		return terraformpackage.Package{}, nil, err
	}
	return pkg.toDomain(), out, nil
}

func (s *Store) RestoreVersion(ctx context.Context, tenantID, registryID, namespace, name, system, version string, notBefore time.Time) (terraformpackage.Package, terraformpackage.Version, error) {
	var pkg dbPackage
	var out dbVersion
	err := s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		if err := lockPackage(ctx, tx, tenantID, registryID, namespace, name, system, &pkg); err != nil {
			return err
		}
		row, ok, err := versionRow(ctx, tx, pkg.ID, version)
		if err != nil {
			return err
		}
		if !ok {
			return terraformpackage.ErrNotFound
		}
		switch row.State {
		case terraformpackage.StateReady:
			return terraformpackage.ErrNotRemoved
		case terraformpackage.StatePurged:
			return terraformpackage.ErrPurged
		}
		if row.RemovedAt != nil && !row.RemovedAt.After(notBefore) {
			return terraformpackage.ErrRetentionEnded
		}
		if _, err := tx.NewUpdate().Model((*dbVersion)(nil)).
			Set("state = ?", terraformpackage.StateReady).
			Set("removed_at = NULL").
			Set("removed_by = ''").
			Where("id = ?", row.ID).Exec(ctx); err != nil {
			return err
		}
		if _, err := tombstonespg.ClearRemoved(ctx, tx, tenantID, registryID, registries.Terraform,
			terraformpackage.ModuleName(pkg.Namespace, pkg.Name, pkg.System), row.VersionKey); err != nil {
			return err
		}
		// Read the row back: a NULL does not reset a pointer already set on row.
		if err := tx.NewSelect().Model(&out).Where("id = ?", row.ID).Scan(ctx); err != nil {
			return err
		}
		return touchPackage(ctx, tx, &pkg)
	})
	if err != nil {
		return terraformpackage.Package{}, terraformpackage.Version{}, err
	}
	return pkg.toDomain(), out.toDomain(), nil
}

// purgeTx marks the removed row v purged and upgrades its tombstone, or leaves
// a purged row as it is. The caller holds the module lock.
func purgeTx(ctx context.Context, tx bun.Tx, pkg dbPackage, v *dbVersion, by string) error {
	if v.State == terraformpackage.StatePurged {
		return nil
	}
	if _, err := tx.NewUpdate().Model(v).
		Set("state = ?", terraformpackage.StatePurged).
		Where("id = ?", v.ID).Returning("*").Exec(ctx); err != nil {
		return err
	}
	_, _, err := tombstonespg.Add(ctx, tx, pkg.TenantID, pkg.RegistryID, registries.Terraform,
		terraformpackage.ModuleName(pkg.Namespace, pkg.Name, pkg.System), v.VersionKey, tombstones.KindPurged, "purged", by)
	return err
}

func digestsOf(versions []dbVersion) []string {
	out := make([]string, len(versions))
	for i, v := range versions {
		out[i] = v.ContentDigest
	}
	return out
}

func (s *Store) PurgeVersion(ctx context.Context, tenantID, registryID, namespace, name, system, version, by string, deleteBlobs func(ctx context.Context, keys []string) error) (terraformpackage.Package, terraformpackage.Version, error) {
	var affected dbVersion
	var pkg dbPackage
	err := s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		if err := lockPackage(ctx, tx, tenantID, registryID, namespace, name, system, &pkg); err != nil {
			return err
		}
		row, ok, err := versionRow(ctx, tx, pkg.ID, version)
		if err != nil {
			return err
		}
		if !ok {
			return terraformpackage.ErrNotFound
		}
		if row.State == terraformpackage.StateReady {
			return terraformpackage.ErrNotRemoved
		}
		if err := purgeTx(ctx, tx, pkg, &row, by); err != nil {
			return err
		}
		affected = row
		return nil
	})
	if err != nil {
		return terraformpackage.Package{}, terraformpackage.Version{}, err
	}
	out := affected.toDomain()
	if err := deleteContent(ctx, s.db, registryID, digestsOf([]dbVersion{affected}), deleteBlobs); err != nil {
		return pkg.toDomain(), out, err
	}
	return pkg.toDomain(), out, nil
}

func (s *Store) PurgePackage(ctx context.Context, tenantID, registryID, namespace, name, system, by string, deleteBlobs func(ctx context.Context, keys []string) error) (terraformpackage.Package, []terraformpackage.Version, error) {
	var affected []dbVersion
	var pkg dbPackage
	err := s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		affected = nil
		if err := lockPackage(ctx, tx, tenantID, registryID, namespace, name, system, &pkg); err != nil {
			return err
		}
		var rows []dbVersion
		if err := tx.NewSelect().Model(&rows).
			Where("package_id = ?", pkg.ID).
			Where("state <> ?", terraformpackage.StatePending).
			Order("created_at", "id").
			For("UPDATE").Scan(ctx); err != nil {
			return err
		}
		for _, r := range rows {
			if r.State == terraformpackage.StateReady {
				return terraformpackage.ErrNotRemoved
			}
		}
		if len(rows) == 0 {
			return terraformpackage.ErrNotFound
		}
		for i := range rows {
			if err := purgeTx(ctx, tx, pkg, &rows[i], by); err != nil {
				return err
			}
		}
		affected = rows
		return nil
	})
	if err != nil {
		return terraformpackage.Package{}, nil, err
	}
	out := make([]terraformpackage.Version, len(affected))
	for i, r := range affected {
		out[i] = r.toDomain()
	}
	if err := deleteContent(ctx, s.db, registryID, digestsOf(affected), deleteBlobs); err != nil {
		return pkg.toDomain(), out, err
	}
	return pkg.toDomain(), out, nil
}

func (s *Store) ListStalePending(ctx context.Context, cutoff time.Time, limit int) ([]terraformpackage.PendingClaim, error) {
	var rows []struct {
		ID         string    `bun:"id"`
		TenantID   string    `bun:"tenant_id"`
		RegistryID string    `bun:"registry_id"`
		Namespace  string    `bun:"namespace"`
		Name       string    `bun:"name"`
		System     string    `bun:"system"`
		Version    string    `bun:"version"`
		Since      time.Time `bun:"pending_since"`
	}
	err := s.db.NewRaw(`SELECT v.id, v.tenant_id, v.registry_id, p.namespace, p.name, p.system, v.version, v.pending_since
		FROM terraform_module_package_versions v JOIN terraform_module_packages p ON p.id = v.package_id
		WHERE v.state = 'pending' AND v.pending_since < ?
		ORDER BY v.pending_since LIMIT ?`, cutoff, limit).Scan(ctx, &rows)
	if err != nil {
		return nil, err
	}
	out := make([]terraformpackage.PendingClaim, len(rows))
	for i, r := range rows {
		out[i] = terraformpackage.PendingClaim{ID: r.ID, TenantID: r.TenantID, RegistryID: r.RegistryID,
			Name: terraformpackage.ModuleName(r.Namespace, r.Name, r.System), Version: r.Version, Since: r.Since}
	}
	return out, nil
}

func (s *Store) ReapPending(ctx context.Context, claim terraformpackage.PendingClaim, cutoff time.Time, deleteBlobs func(ctx context.Context, keys []string) error) (bool, error) {
	reaped := false
	err := s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		reaped = false
		if err := lockBlobs(ctx, tx, claim.RegistryID, true); err != nil {
			return err
		}
		var packageID string
		err := tx.NewSelect().Model((*dbVersion)(nil)).Column("package_id").
			Where("id = ?", claim.ID).Where("tenant_id = ?", claim.TenantID).Scan(ctx, &packageID)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		// The module is locked like every other write, so a finishing upload
		// waits here and then finds its claim gone.
		var pkg dbPackage
		if err := lockPackageByID(ctx, tx, packageID, &pkg); err != nil {
			if errors.Is(err, terraformpackage.ErrNotFound) {
				return nil
			}
			return err
		}
		var row dbVersion
		err = tx.NewSelect().Model(&row).
			Where("id = ?", claim.ID).
			Where("state = ?", terraformpackage.StatePending).
			Where("pending_since < ?", cutoff).
			For("UPDATE").Scan(ctx)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		if err := deleteClaim(ctx, tx, row); err != nil {
			return err
		}
		keys, err := unreferencedKeys(ctx, tx, row.RegistryID, []string{row.ContentDigest})
		if err != nil {
			return err
		}
		if len(keys) > 0 && deleteBlobs != nil {
			if err := deleteBlobs(ctx, keys); err != nil {
				return err
			}
		}
		reaped = true
		return nil
	})
	if err != nil {
		return false, err
	}
	return reaped, nil
}

func (s *Store) AllVersionsPurged(ctx context.Context, tenantID, namespace, name, system string) (bool, error) {
	var left bool
	err := s.db.NewRaw(`SELECT EXISTS (
			SELECT 1 FROM terraform_module_package_versions v
			JOIN terraform_module_packages p ON p.id = v.package_id
			WHERE p.tenant_id = ? AND p.namespace = ? AND p.name = ? AND p.system = ? AND v.state <> 'purged')`,
		tenantID, namespace, name, system).Scan(ctx, &left)
	return !left, err
}
