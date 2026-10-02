package postgres

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/uptrace/bun"
	"golang.org/x/mod/module"

	"github.com/kurra-dev/kurra/internal/gomodpackage"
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
	_, err := tx.NewRaw("SELECT "+fn+"(hashtextextended(?, 0))", "go-blobs/"+registryID).Exec(ctx)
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
			Where("state <> ?", gomodpackage.StatePurged).
			Where("content_digest = ?", v.ContentDigest).
			Exists(ctx)
		if err != nil {
			return nil, err
		}
		if !referenced {
			keys = append(keys, gomodpackage.BlobKey(registryID, v.ContentDigest))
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

// lockPackageByID selects the module row for update inside tx.
func lockPackageByID(ctx context.Context, tx bun.Tx, id string, row *dbPackage) error {
	err := tx.NewSelect().Model(row).Where("id = ?", id).For("UPDATE").Scan(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return gomodpackage.ErrNotFound
	}
	return err
}

// touchPackage records a change to what the module's documents show and
// refreshes pkg.
func touchPackage(ctx context.Context, tx bun.Tx, pkg *dbPackage) error {
	_, err := tx.NewUpdate().Model(pkg).
		Set("updated_at = now()").
		Where("id = ?", pkg.ID).
		Returning("*").
		Exec(ctx)
	return err
}

// modulePath is the module's path as the go command spells it, the name its
// tombstones are written on.
func modulePath(pkg *dbPackage) (string, error) {
	return module.UnescapePath(pkg.EscapedModule)
}

// versionByKey locks the version row of the module whose canonical key is that
// of version, in any state.
func versionByKey(ctx context.Context, tx bun.Tx, moduleID, version string) (dbVersion, error) {
	var row dbVersion
	key, err := gomodpackage.VersionKey(version)
	if err != nil {
		return row, gomodpackage.ErrNotFound
	}
	err = tx.NewSelect().Model(&row).
		Where("module_id = ?", moduleID).
		Where("version_key = ?", key).
		For("UPDATE").Scan(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return row, gomodpackage.ErrNotFound
	}
	return row, err
}

// removeTx removes the ready row v and writes its removed tombstone. The
// caller holds the module lock and touches the module.
func removeTx(ctx context.Context, tx bun.Tx, tenantID, registryID, path string, v *dbVersion, by, reason string) error {
	if _, err := tx.NewUpdate().Model(v).
		Set("state = ?", gomodpackage.StateRemoved).
		Set("removed_at = now()").
		Set("removed_by = ?", by).
		Where("id = ?", v.ID).
		Returning("*").Exec(ctx); err != nil {
		return err
	}
	_, _, err := tombstonespg.Add(ctx, tx, tenantID, registryID, registries.Go, path, v.Version, tombstones.KindRemoved, reason, by)
	return err
}

func (s *Store) RemoveVersion(ctx context.Context, tenantID, registryID, escapedModule, version, by, reason string) (gomodpackage.Package, gomodpackage.Version, error) {
	var pkg dbPackage
	var out dbVersion
	err := s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		if err := lockPackage(ctx, tx, tenantID, registryID, escapedModule, &pkg); err != nil {
			return err
		}
		path, err := modulePath(&pkg)
		if err != nil {
			return err
		}
		row, err := versionByKey(ctx, tx, pkg.ID, version)
		if err != nil {
			return err
		}
		if row.State != gomodpackage.StateReady {
			return gomodpackage.ErrNotFound
		}
		if err := removeTx(ctx, tx, tenantID, registryID, path, &row, by, reason); err != nil {
			return err
		}
		out = row
		return touchPackage(ctx, tx, &pkg)
	})
	if err != nil {
		return gomodpackage.Package{}, gomodpackage.Version{}, err
	}
	return pkg.toDomain(), out.toDomain(), nil
}

func (s *Store) RemovePackage(ctx context.Context, tenantID, registryID, escapedModule, by, reason string) (gomodpackage.Package, []gomodpackage.Version, error) {
	var pkg dbPackage
	var out []gomodpackage.Version
	err := s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		out = nil
		if err := lockPackage(ctx, tx, tenantID, registryID, escapedModule, &pkg); err != nil {
			return err
		}
		path, err := modulePath(&pkg)
		if err != nil {
			return err
		}
		var rows []dbVersion
		if err := tx.NewSelect().Model(&rows).
			Where("module_id = ?", pkg.ID).
			Where("state = ?", gomodpackage.StateReady).
			Order("created_at", "id").
			For("UPDATE").Scan(ctx); err != nil {
			return err
		}
		if len(rows) == 0 {
			return gomodpackage.ErrNotFound
		}
		for i := range rows {
			if err := removeTx(ctx, tx, tenantID, registryID, path, &rows[i], by, reason); err != nil {
				return err
			}
			out = append(out, rows[i].toDomain())
		}
		return touchPackage(ctx, tx, &pkg)
	})
	if err != nil {
		return gomodpackage.Package{}, nil, err
	}
	return pkg.toDomain(), out, nil
}

// otherRemovedSpelling reports whether another module of the registry, whose
// path differs from path only in letter case, holds a removed row of the same
// version. Tombstones are keyed on the case-folded path, so that removal still
// needs the tombstone a restore would clear.
func otherRemovedSpelling(ctx context.Context, tx bun.Tx, registryID, escapedModule, versionKey string) (bool, error) {
	var exists bool
	err := tx.NewRaw(`SELECT EXISTS (
			SELECT 1 FROM go_module_versions v JOIN go_modules m ON m.id = v.module_id
			WHERE v.registry_id = ? AND v.version_key = ? AND v.state = 'removed'
			  AND m.escaped_module <> ?
			  AND replace(m.escaped_module, '!', '') = replace(?, '!', ''))`,
		registryID, versionKey, escapedModule, escapedModule).Scan(ctx, &exists)
	return exists, err
}

func (s *Store) RestoreVersion(ctx context.Context, tenantID, registryID, escapedModule, version string, notBefore time.Time) (gomodpackage.Package, gomodpackage.Version, error) {
	var pkg dbPackage
	var out dbVersion
	err := s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		if err := lockPackage(ctx, tx, tenantID, registryID, escapedModule, &pkg); err != nil {
			return err
		}
		path, err := modulePath(&pkg)
		if err != nil {
			return err
		}
		row, err := versionByKey(ctx, tx, pkg.ID, version)
		if err != nil {
			return err
		}
		switch row.State {
		case gomodpackage.StatePurged:
			return gomodpackage.ErrPurged
		case gomodpackage.StateRemoved:
			if row.RemovedAt != nil && !row.RemovedAt.After(notBefore) {
				return gomodpackage.ErrRetentionEnded
			}
		case gomodpackage.StateReady:
			return gomodpackage.ErrNotRemoved
		default:
			return gomodpackage.ErrNotFound
		}
		if _, err := tx.NewUpdate().Model((*dbVersion)(nil)).
			Set("state = ?", gomodpackage.StateReady).
			Set("removed_at = NULL").
			Set("removed_by = ''").
			Where("id = ?", row.ID).Exec(ctx); err != nil {
			return err
		}
		keep, err := otherRemovedSpelling(ctx, tx, registryID, pkg.EscapedModule, row.VersionKey)
		if err != nil {
			return err
		}
		if !keep {
			if _, err := tombstonespg.ClearRemoved(ctx, tx, tenantID, registryID, registries.Go, path, row.Version); err != nil {
				return err
			}
		}
		// Read the row back: a NULL does not reset a pointer already set on row.
		if err := tx.NewSelect().Model(&out).Where("id = ?", row.ID).Scan(ctx); err != nil {
			return err
		}
		return touchPackage(ctx, tx, &pkg)
	})
	if err != nil {
		return gomodpackage.Package{}, gomodpackage.Version{}, err
	}
	return pkg.toDomain(), out.toDomain(), nil
}

// purgeTx marks the removed row v purged and upgrades its tombstone, or
// leaves a purged one as it is. A ready row is not removed. The caller holds
// the module lock.
func purgeTx(ctx context.Context, tx bun.Tx, tenantID, registryID, path string, v *dbVersion, by string) error {
	switch v.State {
	case gomodpackage.StatePurged:
		return nil
	case gomodpackage.StateRemoved:
		if _, err := tx.NewUpdate().Model(v).
			Set("state = ?", gomodpackage.StatePurged).
			Where("id = ?", v.ID).Returning("*").Exec(ctx); err != nil {
			return err
		}
		_, _, err := tombstonespg.Add(ctx, tx, tenantID, registryID, registries.Go, path, v.Version, tombstones.KindPurged, "purged", by)
		return err
	case gomodpackage.StateReady:
		return gomodpackage.ErrNotRemoved
	}
	return gomodpackage.ErrNotFound
}

func (s *Store) PurgeVersion(ctx context.Context, tenantID, registryID, escapedModule, version, by string, deleteBlobs func(ctx context.Context, keys []string) error) (gomodpackage.Package, gomodpackage.Version, error) {
	var row dbVersion
	var pkg dbPackage
	err := s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		if err := lockPackage(ctx, tx, tenantID, registryID, escapedModule, &pkg); err != nil {
			return err
		}
		path, err := modulePath(&pkg)
		if err != nil {
			return err
		}
		if row, err = versionByKey(ctx, tx, pkg.ID, version); err != nil {
			return err
		}
		return purgeTx(ctx, tx, tenantID, registryID, path, &row, by)
	})
	if err != nil {
		return gomodpackage.Package{}, gomodpackage.Version{}, err
	}
	if err := s.deleteContent(ctx, registryID, []dbVersion{row}, deleteBlobs); err != nil {
		return pkg.toDomain(), row.toDomain(), err
	}
	return pkg.toDomain(), row.toDomain(), nil
}

func (s *Store) PurgePackage(ctx context.Context, tenantID, registryID, escapedModule, by string, deleteBlobs func(ctx context.Context, keys []string) error) (gomodpackage.Package, []gomodpackage.Version, error) {
	var rows []dbVersion
	var pkg dbPackage
	err := s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		rows = nil
		if err := lockPackage(ctx, tx, tenantID, registryID, escapedModule, &pkg); err != nil {
			return err
		}
		path, err := modulePath(&pkg)
		if err != nil {
			return err
		}
		if err := tx.NewSelect().Model(&rows).
			Where("module_id = ?", pkg.ID).
			Where("state <> ?", gomodpackage.StatePending).
			Order("created_at", "id").
			For("UPDATE").Scan(ctx); err != nil {
			return err
		}
		if len(rows) == 0 {
			return gomodpackage.ErrNotFound
		}
		for _, r := range rows {
			if r.State == gomodpackage.StateReady {
				return gomodpackage.ErrNotRemoved
			}
		}
		for i := range rows {
			if err := purgeTx(ctx, tx, tenantID, registryID, path, &rows[i], by); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return gomodpackage.Package{}, nil, err
	}
	out := make([]gomodpackage.Version, len(rows))
	for i, r := range rows {
		out[i] = r.toDomain()
	}
	if err := s.deleteContent(ctx, registryID, rows, deleteBlobs); err != nil {
		return pkg.toDomain(), out, err
	}
	return pkg.toDomain(), out, nil
}

func (s *Store) ListStalePending(ctx context.Context, cutoff time.Time, limit int) ([]gomodpackage.PendingClaim, error) {
	var rows []struct {
		ID            string    `bun:"id"`
		TenantID      string    `bun:"tenant_id"`
		RegistryID    string    `bun:"registry_id"`
		EscapedModule string    `bun:"escaped_module"`
		Version       string    `bun:"version"`
		Digest        string    `bun:"content_digest"`
		Since         time.Time `bun:"pending_since"`
	}
	err := s.db.NewRaw(`SELECT v.id, v.tenant_id, v.registry_id, m.escaped_module, v.version, v.content_digest, v.pending_since
		FROM go_module_versions v JOIN go_modules m ON m.id = v.module_id
		WHERE v.state = 'pending' AND v.pending_since < ?
		ORDER BY v.pending_since LIMIT ?`, cutoff, limit).Scan(ctx, &rows)
	if err != nil {
		return nil, err
	}
	out := make([]gomodpackage.PendingClaim, len(rows))
	for i, r := range rows {
		out[i] = gomodpackage.PendingClaim{ID: r.ID, TenantID: r.TenantID, RegistryID: r.RegistryID, EscapedModule: r.EscapedModule,
			Version: r.Version, Digest: r.Digest, Since: r.Since}
	}
	return out, nil
}

func (s *Store) ReapPending(ctx context.Context, claim gomodpackage.PendingClaim, cutoff time.Time, deleteBlobs func(ctx context.Context, keys []string) error) (bool, error) {
	reaped := false
	err := s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		reaped = false
		if err := lockBlobs(ctx, tx, claim.RegistryID, true); err != nil {
			return err
		}
		var moduleID string
		err := tx.NewSelect().Model((*dbVersion)(nil)).Column("module_id").
			Where("id = ?", claim.ID).Where("tenant_id = ?", claim.TenantID).Scan(ctx, &moduleID)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		// The module is locked like every other write, so a finishing upload
		// waits here and then finds its claim gone.
		var pkg dbPackage
		if err := lockPackageByID(ctx, tx, moduleID, &pkg); err != nil {
			if errors.Is(err, gomodpackage.ErrNotFound) {
				return nil
			}
			return err
		}
		var row dbVersion
		err = tx.NewSelect().Model(&row).
			Where("id = ?", claim.ID).
			Where("state = ?", gomodpackage.StatePending).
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

func (s *Store) AllVersionsPurged(ctx context.Context, tenantID, modulePath string) (bool, error) {
	key, err := tombstones.CanonicalName(registries.Go, modulePath)
	if err != nil {
		return false, err
	}
	// An escaped path is the lowercase path with "!" before each capital, and a
	// module path holds no "!", so dropping them gives the case-folded path.
	var left bool
	err = s.db.NewRaw(`SELECT EXISTS (
			SELECT 1 FROM go_module_versions v
			JOIN go_modules m ON m.id = v.module_id
			WHERE m.tenant_id = ? AND replace(m.escaped_module, '!', '') = ? AND v.state <> 'purged')`, tenantID, key).Scan(ctx, &left)
	return !left, err
}
