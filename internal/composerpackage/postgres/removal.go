package postgres

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/uptrace/bun"

	"github.com/kurra-dev/kurra/internal/composerpackage"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/tombstones"
	tombstonespg "github.com/kurra-dev/kurra/internal/tombstones/postgres"
)

// lockBlobs takes the registry's content lock for the rest of tx. An upload's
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
	_, err := tx.NewRaw("SELECT "+fn+"(hashtextextended(?, 0))", "composer-blobs/"+registryID).Exec(ctx)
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
			Where("state <> ?", composerpackage.StatePurged).
			Where("content_digest = ?", v.ContentDigest).
			Exists(ctx)
		if err != nil {
			return nil, err
		}
		if !referenced {
			keys = append(keys, composerpackage.BlobKey(registryID, v.ContentDigest))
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
		return composerpackage.ErrNotFound
	}
	return err
}

// uploadsOf locks the rows of the package that hold the version spelled
// version, in any state, newest first. A release is one row; a dev version has
// one row per upload. ok is false when version is not a Composer version.
func uploadsOf(ctx context.Context, tx bun.Tx, packageID, version string) (rows []dbVersion, ok bool, err error) {
	key, dev, perr := composerpackage.ParseVersion(version)
	if perr != nil {
		return nil, false, nil
	}
	err = tx.NewSelect().Model(&rows).
		Where("package_id = ?", packageID).
		Where("version_key = ?", key).
		Where("dev = ?", dev).
		Where("state <> ?", composerpackage.StatePending).
		OrderExpr("published_at DESC, created_at DESC, id").
		For("UPDATE").Scan(ctx)
	return rows, true, err
}

// removeTx removes the ready row v. A release gets its removed tombstone in
// the same transaction. A dev version is a branch and is never tombstoned, but
// the uploads it superseded are removed with it. The caller holds the package
// lock and bumps the package revision.
func removeTx(ctx context.Context, tx bun.Tx, tenantID, registryID, name string, v *dbVersion, by, reason string) error {
	if _, err := tx.NewUpdate().Model(v).
		Set("state = ?", composerpackage.StateRemoved).
		Set("removed_at = now()").
		Set("removed_by = ?", by).
		Where("id = ?", v.ID).
		Returning("*").Exec(ctx); err != nil {
		return err
	}
	if v.Dev {
		_, err := tx.NewUpdate().Model((*dbVersion)(nil)).
			Set("state = ?", composerpackage.StateRemoved).
			Set("removed_at = ?", v.RemovedAt).
			Set("removed_by = ?", by).
			Where("package_id = ?", v.PackageID).
			Where("version_key = ?", v.VersionKey).
			Where("dev").
			Where("state = ?", composerpackage.StateSuperseded).
			Exec(ctx)
		return err
	}
	_, _, err := tombstonespg.Add(ctx, tx, tenantID, registryID, registries.Composer, name, v.Version, tombstones.KindRemoved, reason, by)
	return err
}

func (s *Store) RemoveVersion(ctx context.Context, tenantID, registryID, vendor, name, version, by, reason string) (composerpackage.Package, composerpackage.Version, error) {
	var pkg dbPackage
	var out dbVersion
	err := s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		if err := lockPackage(ctx, tx, tenantID, registryID, vendor, name, &pkg); err != nil {
			return err
		}
		rows, ok, err := uploadsOf(ctx, tx, pkg.ID, version)
		if err != nil {
			return err
		}
		if !ok {
			return composerpackage.ErrNotFound
		}
		for i := range rows {
			if rows[i].State != composerpackage.StateReady {
				continue
			}
			if err := removeTx(ctx, tx, tenantID, registryID, vendor+"/"+name, &rows[i], by, reason); err != nil {
				return err
			}
			out = rows[i]
			return bumpRevision(ctx, tx, &pkg)
		}
		return composerpackage.ErrNotFound
	})
	if err != nil {
		return composerpackage.Package{}, composerpackage.Version{}, err
	}
	return pkg.toDomain(), out.toDomain(), nil
}

func (s *Store) RemovePackage(ctx context.Context, tenantID, registryID, vendor, name, by, reason string) (composerpackage.Package, []composerpackage.Version, error) {
	var pkg dbPackage
	var out []composerpackage.Version
	err := s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		out = nil
		if err := lockPackage(ctx, tx, tenantID, registryID, vendor, name, &pkg); err != nil {
			return err
		}
		var rows []dbVersion
		if err := tx.NewSelect().Model(&rows).
			Where("package_id = ?", pkg.ID).
			Where("state = ?", composerpackage.StateReady).
			Order("published_at", "id").
			For("UPDATE").Scan(ctx); err != nil {
			return err
		}
		if len(rows) == 0 {
			return composerpackage.ErrNotFound
		}
		for i := range rows {
			if err := removeTx(ctx, tx, tenantID, registryID, vendor+"/"+name, &rows[i], by, reason); err != nil {
				return err
			}
			out = append(out, rows[i].toDomain())
		}
		return bumpRevision(ctx, tx, &pkg)
	})
	if err != nil {
		return composerpackage.Package{}, nil, err
	}
	return pkg.toDomain(), out, nil
}

func (s *Store) RestoreVersion(ctx context.Context, tenantID, registryID, vendor, name, version string, notBefore time.Time) (composerpackage.Package, composerpackage.Version, error) {
	var pkg dbPackage
	var out dbVersion
	err := s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		if err := lockPackage(ctx, tx, tenantID, registryID, vendor, name, &pkg); err != nil {
			return err
		}
		rows, ok, err := uploadsOf(ctx, tx, pkg.ID, version)
		if err != nil {
			return err
		}
		if !ok || len(rows) == 0 {
			return composerpackage.ErrNotFound
		}
		var target *dbVersion
		purged := false
		for i := range rows {
			switch rows[i].State {
			case composerpackage.StateReady:
				if rows[i].Dev {
					return composerpackage.ErrVersionExists
				}
				return composerpackage.ErrNotRemoved
			case composerpackage.StateRemoved:
				if target == nil {
					target = &rows[i]
				}
			case composerpackage.StatePurged:
				purged = true
			}
		}
		if target == nil {
			if purged {
				return composerpackage.ErrPurged
			}
			return composerpackage.ErrNotFound
		}
		if target.Dev {
			pending, err := tx.NewSelect().Model((*dbVersion)(nil)).
				Where("package_id = ?", pkg.ID).Where("version_key = ?", target.VersionKey).
				Where("dev").Where("state = ?", composerpackage.StatePending).Exists(ctx)
			if err != nil {
				return err
			}
			if pending {
				return composerpackage.ErrVersionPending
			}
		}
		if target.RemovedAt != nil && !target.RemovedAt.After(notBefore) {
			return composerpackage.ErrRetentionEnded
		}
		if target.Dev && target.RemovedAt != nil {
			// The uploads removed together with it were superseded; they are
			// again, with a retention window counted from now.
			if _, err := tx.NewUpdate().Model((*dbVersion)(nil)).
				Set("state = ?", composerpackage.StateSuperseded).
				Set("removed_at = now()").
				Set("removed_by = ''").
				Where("package_id = ?", pkg.ID).
				Where("version_key = ?", target.VersionKey).
				Where("dev").
				Where("state = ?", composerpackage.StateRemoved).
				Where("removed_at = ?", target.RemovedAt).
				Where("id <> ?", target.ID).
				Exec(ctx); err != nil {
				return err
			}
		}
		if _, err := tx.NewUpdate().Model((*dbVersion)(nil)).
			Set("state = ?", composerpackage.StateReady).
			Set("removed_at = NULL").
			Set("removed_by = ''").
			Where("id = ?", target.ID).Exec(ctx); err != nil {
			return err
		}
		if !target.Dev {
			if _, err := tombstonespg.ClearRemoved(ctx, tx, tenantID, registryID, registries.Composer, vendor+"/"+name, target.Version); err != nil {
				return err
			}
		}
		// Read the row back: a NULL does not reset a pointer already set on target.
		if err := tx.NewSelect().Model(&out).Where("id = ?", target.ID).Scan(ctx); err != nil {
			return err
		}
		return bumpRevision(ctx, tx, &pkg)
	})
	if err != nil {
		return composerpackage.Package{}, composerpackage.Version{}, err
	}
	return pkg.toDomain(), out.toDomain(), nil
}

// purgeTx marks the removed row v purged and upgrades a release's tombstone, or
// leaves a purged one as it is. The caller holds the package lock.
func purgeTx(ctx context.Context, tx bun.Tx, tenantID, registryID, name string, v *dbVersion, by string) error {
	if v.State == composerpackage.StatePurged {
		return nil
	}
	if _, err := tx.NewUpdate().Model(v).
		Set("state = ?", composerpackage.StatePurged).
		Where("id = ?", v.ID).Returning("*").Exec(ctx); err != nil {
		return err
	}
	if v.Dev {
		return nil
	}
	_, _, err := tombstonespg.Add(ctx, tx, tenantID, registryID, registries.Composer, name, v.Version, tombstones.KindPurged, "purged", by)
	return err
}

// purgeable splits rows into the ones a purge acts on (removed or purged) and
// reports the error for a set it must refuse: a published or superseded row
// means the content is not removed.
func purgeable(rows []dbVersion) (affected []dbVersion, err error) {
	live := false
	for _, r := range rows {
		switch r.State {
		case composerpackage.StateRemoved, composerpackage.StatePurged:
			affected = append(affected, r)
		case composerpackage.StateReady, composerpackage.StateSuperseded:
			live = true
		}
	}
	switch {
	case len(affected) > 0:
		return affected, nil
	case live:
		return nil, composerpackage.ErrNotRemoved
	}
	return nil, composerpackage.ErrNotFound
}

func (s *Store) PurgeVersion(ctx context.Context, tenantID, registryID, vendor, name, version, by string, deleteBlobs func(ctx context.Context, keys []string) error) (composerpackage.Package, composerpackage.Version, error) {
	var affected []dbVersion
	var pkg dbPackage
	err := s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		if err := lockPackage(ctx, tx, tenantID, registryID, vendor, name, &pkg); err != nil {
			return err
		}
		rows, ok, err := uploadsOf(ctx, tx, pkg.ID, version)
		if err != nil {
			return err
		}
		if !ok {
			return composerpackage.ErrNotFound
		}
		if affected, err = purgeable(rows); err != nil {
			return err
		}
		for i := range affected {
			if err := purgeTx(ctx, tx, tenantID, registryID, vendor+"/"+name, &affected[i], by); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return composerpackage.Package{}, composerpackage.Version{}, err
	}
	out := affected[0].toDomain()
	if err := s.deleteContent(ctx, registryID, affected, deleteBlobs); err != nil {
		return pkg.toDomain(), out, err
	}
	return pkg.toDomain(), out, nil
}

func (s *Store) PurgePackage(ctx context.Context, tenantID, registryID, vendor, name, by string, deleteBlobs func(ctx context.Context, keys []string) error) (composerpackage.Package, []composerpackage.Version, error) {
	var affected []dbVersion
	var pkg dbPackage
	err := s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		if err := lockPackage(ctx, tx, tenantID, registryID, vendor, name, &pkg); err != nil {
			return err
		}
		var rows []dbVersion
		if err := tx.NewSelect().Model(&rows).
			Where("package_id = ?", pkg.ID).
			Where("state <> ?", composerpackage.StatePending).
			Order("published_at", "id").
			For("UPDATE").Scan(ctx); err != nil {
			return err
		}
		for _, r := range rows {
			if r.State == composerpackage.StateReady || r.State == composerpackage.StateSuperseded {
				return composerpackage.ErrNotRemoved
			}
		}
		var err error
		if affected, err = purgeable(rows); err != nil {
			return err
		}
		for i := range affected {
			if err := purgeTx(ctx, tx, tenantID, registryID, vendor+"/"+name, &affected[i], by); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return composerpackage.Package{}, nil, err
	}
	out := make([]composerpackage.Version, len(affected))
	for i, r := range affected {
		out[i] = r.toDomain()
	}
	if err := s.deleteContent(ctx, registryID, affected, deleteBlobs); err != nil {
		return pkg.toDomain(), out, err
	}
	return pkg.toDomain(), out, nil
}

func (s *Store) ListStalePending(ctx context.Context, cutoff time.Time, limit int) ([]composerpackage.PendingClaim, error) {
	var rows []struct {
		ID         string    `bun:"id"`
		TenantID   string    `bun:"tenant_id"`
		RegistryID string    `bun:"registry_id"`
		Vendor     string    `bun:"vendor"`
		Name       string    `bun:"name"`
		Version    string    `bun:"version"`
		Digest     string    `bun:"content_digest"`
		Since      time.Time `bun:"pending_since"`
	}
	err := s.db.NewRaw(`SELECT v.id, v.tenant_id, v.registry_id, p.vendor, p.name, v.version, v.content_digest, v.pending_since
		FROM composer_package_versions v JOIN composer_packages p ON p.id = v.package_id
		WHERE v.state = 'pending' AND v.pending_since < ?
		ORDER BY v.pending_since LIMIT ?`, cutoff, limit).Scan(ctx, &rows)
	if err != nil {
		return nil, err
	}
	out := make([]composerpackage.PendingClaim, len(rows))
	for i, r := range rows {
		out[i] = composerpackage.PendingClaim{ID: r.ID, TenantID: r.TenantID, RegistryID: r.RegistryID, Vendor: r.Vendor, Name: r.Name,
			Version: r.Version, Digest: r.Digest, Since: r.Since}
	}
	return out, nil
}

func (s *Store) ReapPending(ctx context.Context, claim composerpackage.PendingClaim, cutoff time.Time, deleteBlobs func(ctx context.Context, keys []string) error) (bool, error) {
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
		// The package is locked like every other write, so a finishing upload
		// waits here and then finds its claim gone.
		var pkg dbPackage
		if err := lockPackageByID(ctx, tx, packageID, &pkg); err != nil {
			if errors.Is(err, composerpackage.ErrNotFound) {
				return nil
			}
			return err
		}
		var row dbVersion
		err = tx.NewSelect().Model(&row).
			Where("id = ?", claim.ID).
			Where("state = ?", composerpackage.StatePending).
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

func (s *Store) AllVersionsPurged(ctx context.Context, tenantID, name string) (bool, error) {
	key, err := tombstones.CanonicalName(registries.Composer, name)
	if err != nil {
		return false, err
	}
	var left bool
	err = s.db.NewRaw(`SELECT EXISTS (
			SELECT 1 FROM composer_package_versions v
			JOIN composer_packages p ON p.id = v.package_id
			WHERE p.tenant_id = ? AND lower(p.vendor || '/' || p.name) = ? AND v.state <> 'purged')`, tenantID, key).Scan(ctx, &left)
	return !left, err
}
