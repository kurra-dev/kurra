package postgres

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/uptrace/bun"

	"github.com/kurra-dev/kurra/internal/nugetpackage"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/tombstones"
	tombstonespg "github.com/kurra-dev/kurra/internal/tombstones/postgres"
)

// lockBlobs takes the registry's content lock for the rest of tx. A push's
// claim takes it shared, so claims never wait for each other; a purge or reap
// takes it exclusive while it decides which objects nothing references and
// deletes them. A claim therefore either committed before that decision, and
// keeps its content, or comes after the delete and writes its content after
// it.
func lockBlobs(ctx context.Context, tx bun.Tx, registryID string, exclusive bool) error {
	fn := "pg_advisory_xact_lock_shared"
	if exclusive {
		fn = "pg_advisory_xact_lock"
	}
	_, err := tx.NewRaw("SELECT "+fn+"(hashtextextended(?, 0))", "nuget-blobs/"+registryID).Exec(ctx)
	return err
}

// unreferencedKeys returns the object keys of versions' content that no
// version row of the registry still references. Purged rows do not count:
// their content is gone or going.
func unreferencedKeys(ctx context.Context, tx bun.Tx, registryID string, versions []dbVersion) ([]string, error) {
	var keys []string
	seen := map[string]bool{}
	for _, v := range versions {
		if v.ContentDigest == "" || seen[v.ContentDigest] {
			continue
		}
		seen[v.ContentDigest] = true
		referenced, err := tx.NewSelect().Model((*dbVersion)(nil)).
			Where("registry_id = ?", registryID).
			Where("state <> ?", nugetpackage.StatePurged).
			Where("content_digest = ?", v.ContentDigest).
			Exists(ctx)
		if err != nil {
			return nil, err
		}
		if !referenced {
			keys = append(keys, nugetpackage.BlobKey(registryID, v.ContentDigest))
		}
	}
	return keys, nil
}

// deleteContent deletes the content of the purged versions that nothing else
// references, under the exclusive content lock.
func (s *Store) deleteContent(ctx context.Context, registryID string, versions []dbVersion, deleteBlobs func(ctx context.Context, keys []string) error) error {
	if len(versions) == 0 || deleteBlobs == nil {
		return nil
	}
	return s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		if err := lockBlobs(ctx, tx, registryID, true); err != nil {
			return err
		}
		keys, err := unreferencedKeys(ctx, tx, registryID, versions)
		if err != nil || len(keys) == 0 {
			return err
		}
		return deleteBlobs(ctx, keys)
	})
}

// lockPackageByID selects the package row for update inside tx.
func lockPackageByID(ctx context.Context, tx bun.Tx, id string, row *dbPackage) error {
	err := tx.NewSelect().Model(row).Where("id = ?", id).For("UPDATE").Scan(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return nugetpackage.ErrNotFound
	}
	return err
}

// versionRow locks the non-pending row of the package that holds the version
// spelled version. ok is false when version is not a NuGet version or the
// package has no such row.
func versionRow(ctx context.Context, tx bun.Tx, packageID, version string) (row dbVersion, ok bool, err error) {
	key, perr := nugetpackage.ParseVersion(version)
	if perr != nil {
		return row, false, nil
	}
	err = tx.NewSelect().Model(&row).
		Where("package_id = ?", packageID).
		Where("version_key = ?", key).
		Where("state <> ?", nugetpackage.StatePending).
		For("UPDATE").Scan(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return row, false, nil
	}
	return row, err == nil, err
}

// removeTx removes the ready row v and writes its removed tombstone in the same
// transaction. The caller holds the package lock and bumps the package
// revision.
func removeTx(ctx context.Context, tx bun.Tx, tenantID, registryID, id string, v *dbVersion, by, reason string) error {
	if _, err := tx.NewUpdate().Model(v).
		Set("state = ?", nugetpackage.StateRemoved).
		Set("removed_at = now()").
		Set("removed_by = ?", by).
		Where("id = ?", v.ID).
		Returning("*").Exec(ctx); err != nil {
		return err
	}
	_, _, err := tombstonespg.Add(ctx, tx, tenantID, registryID, registries.NuGet, id, v.Version, tombstones.KindRemoved, reason, by)
	return err
}

func (s *Store) RemoveVersion(ctx context.Context, tenantID, registryID, id, version, by, reason string) (nugetpackage.Package, nugetpackage.Version, error) {
	var pkg dbPackage
	var out dbVersion
	err := s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		if err := lockPackage(ctx, tx, tenantID, registryID, id, &pkg); err != nil {
			return err
		}
		row, ok, err := versionRow(ctx, tx, pkg.ID, version)
		if err != nil {
			return err
		}
		if !ok || row.State != nugetpackage.StateReady {
			return nugetpackage.ErrNotFound
		}
		if err := removeTx(ctx, tx, tenantID, registryID, pkg.PackageKey, &row, by, reason); err != nil {
			return err
		}
		out = row
		return bumpPackage(ctx, tx, &pkg)
	})
	if err != nil {
		return nugetpackage.Package{}, nugetpackage.Version{}, err
	}
	return pkg.toDomain(), out.toDomain(), nil
}

func (s *Store) RemovePackage(ctx context.Context, tenantID, registryID, id, by, reason string) (nugetpackage.Package, []nugetpackage.Version, error) {
	var pkg dbPackage
	var out []nugetpackage.Version
	err := s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		out = nil
		if err := lockPackage(ctx, tx, tenantID, registryID, id, &pkg); err != nil {
			return err
		}
		var rows []dbVersion
		if err := tx.NewSelect().Model(&rows).
			Where("package_id = ?", pkg.ID).
			Where("state = ?", nugetpackage.StateReady).
			Order("created_at", "id").
			For("UPDATE").Scan(ctx); err != nil {
			return err
		}
		if len(rows) == 0 {
			return nugetpackage.ErrNotFound
		}
		for i := range rows {
			if err := removeTx(ctx, tx, tenantID, registryID, pkg.PackageKey, &rows[i], by, reason); err != nil {
				return err
			}
			out = append(out, rows[i].toDomain())
		}
		return bumpPackage(ctx, tx, &pkg)
	})
	if err != nil {
		return nugetpackage.Package{}, nil, err
	}
	return pkg.toDomain(), out, nil
}

func (s *Store) RestoreVersion(ctx context.Context, tenantID, registryID, id, version string, notBefore time.Time) (nugetpackage.Package, nugetpackage.Version, error) {
	var pkg dbPackage
	var out dbVersion
	err := s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		if err := lockPackage(ctx, tx, tenantID, registryID, id, &pkg); err != nil {
			return err
		}
		row, ok, err := versionRow(ctx, tx, pkg.ID, version)
		if err != nil {
			return err
		}
		if !ok {
			return nugetpackage.ErrNotFound
		}
		switch row.State {
		case nugetpackage.StateReady:
			return nugetpackage.ErrNotRemoved
		case nugetpackage.StatePurged:
			return nugetpackage.ErrPurged
		}
		if row.RemovedAt != nil && !row.RemovedAt.After(notBefore) {
			return nugetpackage.ErrRetentionEnded
		}
		if _, err := tx.NewUpdate().Model((*dbVersion)(nil)).
			Set("state = ?", nugetpackage.StateReady).
			Set("removed_at = NULL").
			Set("removed_by = ''").
			Where("id = ?", row.ID).Exec(ctx); err != nil {
			return err
		}
		if _, err := tombstonespg.ClearRemoved(ctx, tx, tenantID, registryID, registries.NuGet, pkg.PackageKey, row.Version); err != nil {
			return err
		}
		// Read the row back: a NULL does not reset a pointer already set on row.
		if err := tx.NewSelect().Model(&out).Where("id = ?", row.ID).Scan(ctx); err != nil {
			return err
		}
		return bumpPackage(ctx, tx, &pkg)
	})
	if err != nil {
		return nugetpackage.Package{}, nugetpackage.Version{}, err
	}
	return pkg.toDomain(), out.toDomain(), nil
}

// purgeTx marks the removed row v purged and upgrades its tombstone, or leaves
// a purged row as it is. The caller holds the package lock.
func purgeTx(ctx context.Context, tx bun.Tx, tenantID, registryID, id string, v *dbVersion, by string) error {
	if v.State == nugetpackage.StatePurged {
		return nil
	}
	if _, err := tx.NewUpdate().Model(v).
		Set("state = ?", nugetpackage.StatePurged).
		Where("id = ?", v.ID).Returning("*").Exec(ctx); err != nil {
		return err
	}
	_, _, err := tombstonespg.Add(ctx, tx, tenantID, registryID, registries.NuGet, id, v.Version, tombstones.KindPurged, "purged", by)
	return err
}

func (s *Store) PurgeVersion(ctx context.Context, tenantID, registryID, id, version, by string, deleteBlobs func(ctx context.Context, keys []string) error) (nugetpackage.Package, nugetpackage.Version, error) {
	var affected dbVersion
	var pkg dbPackage
	err := s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		if err := lockPackage(ctx, tx, tenantID, registryID, id, &pkg); err != nil {
			return err
		}
		row, ok, err := versionRow(ctx, tx, pkg.ID, version)
		if err != nil {
			return err
		}
		if !ok {
			return nugetpackage.ErrNotFound
		}
		if row.State == nugetpackage.StateReady {
			return nugetpackage.ErrNotRemoved
		}
		if err := purgeTx(ctx, tx, tenantID, registryID, pkg.PackageKey, &row, by); err != nil {
			return err
		}
		affected = row
		return nil
	})
	if err != nil {
		return nugetpackage.Package{}, nugetpackage.Version{}, err
	}
	out := affected.toDomain()
	if err := s.deleteContent(ctx, registryID, []dbVersion{affected}, deleteBlobs); err != nil {
		return pkg.toDomain(), out, err
	}
	return pkg.toDomain(), out, nil
}

func (s *Store) PurgePackage(ctx context.Context, tenantID, registryID, id, by string, deleteBlobs func(ctx context.Context, keys []string) error) (nugetpackage.Package, []nugetpackage.Version, error) {
	var affected []dbVersion
	var pkg dbPackage
	err := s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		affected = nil
		if err := lockPackage(ctx, tx, tenantID, registryID, id, &pkg); err != nil {
			return err
		}
		var rows []dbVersion
		if err := tx.NewSelect().Model(&rows).
			Where("package_id = ?", pkg.ID).
			Where("state <> ?", nugetpackage.StatePending).
			Order("created_at", "id").
			For("UPDATE").Scan(ctx); err != nil {
			return err
		}
		for _, r := range rows {
			if r.State == nugetpackage.StateReady {
				return nugetpackage.ErrNotRemoved
			}
		}
		if len(rows) == 0 {
			return nugetpackage.ErrNotFound
		}
		for i := range rows {
			if err := purgeTx(ctx, tx, tenantID, registryID, pkg.PackageKey, &rows[i], by); err != nil {
				return err
			}
		}
		affected = rows
		return nil
	})
	if err != nil {
		return nugetpackage.Package{}, nil, err
	}
	out := make([]nugetpackage.Version, len(affected))
	for i, r := range affected {
		out[i] = r.toDomain()
	}
	if err := s.deleteContent(ctx, registryID, affected, deleteBlobs); err != nil {
		return pkg.toDomain(), out, err
	}
	return pkg.toDomain(), out, nil
}

func (s *Store) ListStalePending(ctx context.Context, cutoff time.Time, limit int) ([]nugetpackage.PendingClaim, error) {
	var rows []struct {
		ID         string    `bun:"id"`
		TenantID   string    `bun:"tenant_id"`
		RegistryID string    `bun:"registry_id"`
		PackageKey string    `bun:"package_key"`
		Version    string    `bun:"version"`
		Digest     string    `bun:"content_digest"`
		Since      time.Time `bun:"pending_since"`
	}
	err := s.db.NewRaw(`SELECT v.id, v.tenant_id, v.registry_id, p.package_key, v.version, v.content_digest, v.pending_since
		FROM nuget_package_versions v JOIN nuget_packages p ON p.id = v.package_id
		WHERE v.state = 'pending' AND v.pending_since < ?
		ORDER BY v.pending_since LIMIT ?`, cutoff, limit).Scan(ctx, &rows)
	if err != nil {
		return nil, err
	}
	out := make([]nugetpackage.PendingClaim, len(rows))
	for i, r := range rows {
		out[i] = nugetpackage.PendingClaim{ID: r.ID, TenantID: r.TenantID, RegistryID: r.RegistryID, PackageID: r.PackageKey,
			Version: r.Version, Digest: r.Digest, Since: r.Since}
	}
	return out, nil
}

func (s *Store) ReapPending(ctx context.Context, claim nugetpackage.PendingClaim, cutoff time.Time, deleteBlobs func(ctx context.Context, keys []string) error) (bool, error) {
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
		// The package is locked like every other write, so a finishing push
		// waits here and then finds its claim gone.
		var pkg dbPackage
		if err := lockPackageByID(ctx, tx, packageID, &pkg); err != nil {
			if errors.Is(err, nugetpackage.ErrNotFound) {
				return nil
			}
			return err
		}
		var row dbVersion
		err = tx.NewSelect().Model(&row).
			Where("id = ?", claim.ID).
			Where("state = ?", nugetpackage.StatePending).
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
		keys, err := unreferencedKeys(ctx, tx, row.RegistryID, []dbVersion{row})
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

func (s *Store) AllVersionsPurged(ctx context.Context, tenantID, id string) (bool, error) {
	var left bool
	err := s.db.NewRaw(`SELECT EXISTS (
			SELECT 1 FROM nuget_package_versions v
			JOIN nuget_packages p ON p.id = v.package_id
			WHERE p.tenant_id = ? AND p.package_key = ? AND v.state <> 'purged')`, tenantID, nugetpackage.IDKey(id)).Scan(ctx, &left)
	return !left, err
}
