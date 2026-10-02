package postgres

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/uptrace/bun"

	"github.com/kurra-dev/kurra/internal/pypipackage"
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
	_, err := tx.NewRaw("SELECT "+fn+"(hashtextextended(?, 0))", "pypi-blobs/"+registryID).Exec(ctx)
	return err
}

// unreferencedKeys returns the object keys of files' content (file,
// metadata and provenance objects) that no file row of the registry still
// references. Purged rows do not count: their content is gone or going.
func unreferencedKeys(ctx context.Context, tx bun.Tx, registryID string, files []dbFile) ([]string, error) {
	var keys []string
	seen := map[string]bool{}
	for _, f := range files {
		for _, digest := range []string{f.SHA256, f.MetadataSHA256, f.ProvenanceSHA256} {
			if digest == "" || seen[digest] {
				continue
			}
			seen[digest] = true
			referenced, err := tx.NewSelect().Model((*dbFile)(nil)).
				Where("registry_id = ?", registryID).
				Where("state <> ?", pypipackage.StatePurged).
				WhereGroup(" AND ", func(q *bun.SelectQuery) *bun.SelectQuery {
					return q.Where("sha256 = ?", digest).WhereOr("metadata_sha256 = ?", digest).WhereOr("provenance_sha256 = ?", digest)
				}).
				Exists(ctx)
			if err != nil {
				return nil, err
			}
			if !referenced {
				keys = append(keys, pypipackage.BlobKey(registryID, digest))
			}
		}
	}
	return keys, nil
}

// deleteContent deletes the content of the purged files that nothing else
// references, under the exclusive content lock.
func (s *Store) deleteContent(ctx context.Context, registryID string, files []dbFile, deleteBlobs func(ctx context.Context, keys []string) error) error {
	if len(files) == 0 || deleteBlobs == nil {
		return nil
	}
	return s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		if err := lockBlobs(ctx, tx, registryID, true); err != nil {
			return err
		}
		keys, err := unreferencedKeys(ctx, tx, registryID, files)
		if err != nil || len(keys) == 0 {
			return err
		}
		return deleteBlobs(ctx, keys)
	})
}

// releaseByVersion locks the release of the project whose canonical version
// is that of version, in any state.
func releaseByVersion(ctx context.Context, tx bun.Tx, packageID, version string) (dbRelease, error) {
	var rel dbRelease
	key, err := tombstones.CanonicalVersion(registries.PyPI, version)
	if err != nil {
		return rel, pypipackage.ErrNotFound
	}
	err = tx.NewSelect().Model(&rel).
		Where("package_id = ?", packageID).
		Where("canonical_version = ?", key).
		For("UPDATE").Scan(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return rel, pypipackage.ErrNotFound
	}
	return rel, err
}

// fileByName locks the file row of the project with that filename, in any
// state.
func fileByName(ctx context.Context, tx bun.Tx, packageID, filename string) (dbFile, error) {
	var f dbFile
	err := tx.NewSelect().Model(&f).
		Where("package_id = ?", packageID).
		Where("filename = ?", filename).
		For("UPDATE").Scan(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return f, pypipackage.ErrNotFound
	}
	return f, err
}

// fileDomain converts a file row, which carries no canonical version of its
// own.
func fileDomain(ctx context.Context, tx bun.Tx, f dbFile) (pypipackage.File, error) {
	var canonical string
	err := tx.NewSelect().Model((*dbRelease)(nil)).Column("canonical_version").Where("id = ?", f.ReleaseID).Scan(ctx, &canonical)
	if err != nil {
		return pypipackage.File{}, err
	}
	return f.toDomain(canonical), nil
}

// removeReleaseTx removes rel and its ready files and writes the removal
// tombstone. The caller holds the project lock and bumps the revision.
func removeReleaseTx(ctx context.Context, tx bun.Tx, tenantID, registryID, normalizedName string, rel *dbRelease, by, reason string) (int, error) {
	if _, err := tx.NewUpdate().Model(rel).
		Set("state = ?", pypipackage.ReleaseRemoved).
		Set("removed_at = now()").
		Set("removed_by = ?", by).
		Set("updated_at = now()").
		Where("id = ?", rel.ID).Exec(ctx); err != nil {
		return 0, err
	}
	res, err := tx.NewUpdate().Model((*dbFile)(nil)).
		Set("state = ?", pypipackage.StateRemoved).
		Set("removed_at = now()").
		Set("removed_by = ?", by).
		Where("release_id = ?", rel.ID).
		Where("state = ?", pypipackage.StateReady).
		Exec(ctx)
	if err != nil {
		return 0, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return 0, err
	}
	rel.State = pypipackage.ReleaseRemoved
	_, _, err = tombstonespg.Add(ctx, tx, tenantID, registryID, registries.PyPI, normalizedName, rel.Version, tombstones.KindRemoved, reason, by)
	return int(n), err
}

func (s *Store) RemovePackage(ctx context.Context, tenantID, registryID, normalizedName, by, reason string) ([]pypipackage.Release, int, error) {
	var out []pypipackage.Release
	total := 0
	err := s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		out, total = nil, 0
		pkg, err := lockPackageByName(ctx, tx, tenantID, registryID, normalizedName)
		if err != nil {
			return err
		}
		var rels []dbRelease
		if err := tx.NewSelect().Model(&rels).
			Where("package_id = ?", pkg.ID).
			Where("state = ?", pypipackage.ReleaseActive).
			Order("created_at", "canonical_version").
			For("UPDATE").Scan(ctx); err != nil {
			return err
		}
		if len(rels) == 0 {
			return pypipackage.ErrNotFound
		}
		for i := range rels {
			n, err := removeReleaseTx(ctx, tx, tenantID, registryID, normalizedName, &rels[i], by, reason)
			if err != nil {
				return err
			}
			total += n
			out = append(out, rels[i].toDomain())
		}
		return bumpRevision(ctx, tx, pkg.ID)
	})
	if err != nil {
		return nil, 0, err
	}
	return out, total, nil
}

func (s *Store) RemoveFile(ctx context.Context, tenantID, registryID, normalizedName, filename, by string) (pypipackage.File, error) {
	var out pypipackage.File
	err := s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		pkg, err := lockPackageByName(ctx, tx, tenantID, registryID, normalizedName)
		if err != nil {
			return err
		}
		f, err := fileByName(ctx, tx, pkg.ID, filename)
		if err != nil {
			return err
		}
		if f.State != pypipackage.StateReady {
			return pypipackage.ErrNotFound
		}
		if _, err := tx.NewUpdate().Model(&f).
			Set("state = ?", pypipackage.StateRemoved).
			Set("removed_at = now()").
			Set("removed_by = ?", by).
			Where("id = ?", f.ID).
			Returning("*").Exec(ctx); err != nil {
			return err
		}
		if err := bumpRevision(ctx, tx, pkg.ID); err != nil {
			return err
		}
		out, err = fileDomain(ctx, tx, f)
		return err
	})
	if err != nil {
		return pypipackage.File{}, err
	}
	return out, nil
}

// checkRestorable maps the state of removed content to the error a restore
// answers with, nil when it can be restored.
func checkRestorable(state, removedState, purgedState string, removedAt *time.Time, notBefore time.Time) error {
	switch state {
	case purgedState:
		return pypipackage.ErrPurged
	case removedState:
		if removedAt != nil && !removedAt.After(notBefore) {
			return pypipackage.ErrRetentionEnded
		}
		return nil
	default:
		return pypipackage.ErrNotRemoved
	}
}

func (s *Store) RestoreRelease(ctx context.Context, tenantID, registryID, normalizedName, version string, notBefore time.Time) (pypipackage.Release, int, error) {
	var out pypipackage.Release
	restored := 0
	err := s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		pkg, err := lockPackageByName(ctx, tx, tenantID, registryID, normalizedName)
		if err != nil {
			return err
		}
		rel, err := releaseByVersion(ctx, tx, pkg.ID, version)
		if err != nil {
			return err
		}
		if err := checkRestorable(rel.State, pypipackage.ReleaseRemoved, pypipackage.ReleasePurged, rel.RemovedAt, notBefore); err != nil {
			return err
		}
		// The files the release's removal took share its removal time; files
		// removed on their own earlier stay removed.
		res, err := tx.NewUpdate().Model((*dbFile)(nil)).
			Set("state = ?", pypipackage.StateReady).
			Set("removed_at = NULL").
			Set("removed_by = ''").
			Where("release_id = ?", rel.ID).
			Where("state = ?", pypipackage.StateRemoved).
			Where("removed_at = (SELECT removed_at FROM pypi_releases WHERE id = ?)", rel.ID).
			Exec(ctx)
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		if err != nil {
			return err
		}
		restored = int(n)
		if _, err := tx.NewUpdate().Model((*dbRelease)(nil)).
			Set("state = ?", pypipackage.ReleaseActive).
			Set("removed_at = NULL").
			Set("removed_by = ''").
			Set("updated_at = now()").
			Where("id = ?", rel.ID).Exec(ctx); err != nil {
			return err
		}
		var restoredRel dbRelease // not rel: a NULL does not reset a pointer that is already set
		if err := tx.NewSelect().Model(&restoredRel).Where("id = ?", rel.ID).Scan(ctx); err != nil {
			return err
		}
		if _, err := tombstonespg.ClearRemoved(ctx, tx, tenantID, registryID, registries.PyPI, normalizedName, rel.Version); err != nil {
			return err
		}
		if err := bumpRevision(ctx, tx, pkg.ID); err != nil {
			return err
		}
		out = restoredRel.toDomain()
		return nil
	})
	if err != nil {
		return pypipackage.Release{}, 0, err
	}
	return out, restored, nil
}

func (s *Store) RestoreFile(ctx context.Context, tenantID, registryID, normalizedName, filename string, notBefore time.Time) (pypipackage.File, error) {
	var out pypipackage.File
	err := s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		pkg, err := lockPackageByName(ctx, tx, tenantID, registryID, normalizedName)
		if err != nil {
			return err
		}
		f, err := fileByName(ctx, tx, pkg.ID, filename)
		if err != nil {
			return err
		}
		if err := checkRestorable(f.State, pypipackage.StateRemoved, pypipackage.StatePurged, f.RemovedAt, notBefore); err != nil {
			return err
		}
		var rel dbRelease
		if err := tx.NewSelect().Model(&rel).Where("id = ?", f.ReleaseID).For("UPDATE").Scan(ctx); err != nil {
			return err
		}
		if rel.State != pypipackage.ReleaseActive {
			return pypipackage.ErrReleaseNotActive
		}
		if f.FileType == pypipackage.FileTypeSdist {
			n, err := tx.NewSelect().Model((*dbFile)(nil)).
				Where("release_id = ?", rel.ID).
				Where("filetype = ?", pypipackage.FileTypeSdist).
				Where("state IN (?, ?)", pypipackage.StatePending, pypipackage.StateReady).
				Count(ctx)
			if err != nil {
				return err
			}
			if n > 0 {
				return pypipackage.ErrSdistExists
			}
		}
		if _, err := tx.NewUpdate().Model((*dbFile)(nil)).
			Set("state = ?", pypipackage.StateReady).
			Set("removed_at = NULL").
			Set("removed_by = ''").
			Where("id = ?", f.ID).Exec(ctx); err != nil {
			return err
		}
		if err := bumpRevision(ctx, tx, pkg.ID); err != nil {
			return err
		}
		var restored dbFile // not f: a NULL does not reset a pointer that is already set
		if err := tx.NewSelect().Model(&restored).Where("id = ?", f.ID).Scan(ctx); err != nil {
			return err
		}
		out, err = fileDomain(ctx, tx, restored)
		return err
	})
	if err != nil {
		return pypipackage.File{}, err
	}
	return out, nil
}

// purgeReleaseTx marks a removed release and its removed files purged and
// upgrades its tombstone, or leaves a purged one as it is, and returns the
// release's purged files. An active release, or one with an upload in
// flight, is not removed.
func purgeReleaseTx(ctx context.Context, tx bun.Tx, tenantID, registryID, normalizedName string, rel *dbRelease, by string) ([]dbFile, error) {
	switch rel.State {
	case pypipackage.ReleaseActive:
		return nil, pypipackage.ErrNotRemoved
	case pypipackage.ReleaseRemoved:
		pending, err := tx.NewSelect().Model((*dbFile)(nil)).
			Where("release_id = ?", rel.ID).Where("state = ?", pypipackage.StatePending).Exists(ctx)
		if err != nil {
			return nil, err
		}
		if pending {
			return nil, pypipackage.ErrFilePending
		}
		if _, err := tx.NewUpdate().Model(rel).
			Set("state = ?", pypipackage.ReleasePurged).
			Set("updated_at = now()").
			Where("id = ?", rel.ID).Returning("*").Exec(ctx); err != nil {
			return nil, err
		}
		if _, err := tx.NewUpdate().Model((*dbFile)(nil)).
			Set("state = ?", pypipackage.StatePurged).
			Where("release_id = ?", rel.ID).
			Where("state = ?", pypipackage.StateRemoved).
			Exec(ctx); err != nil {
			return nil, err
		}
		if _, _, err := tombstonespg.Add(ctx, tx, tenantID, registryID, registries.PyPI, normalizedName, rel.Version, tombstones.KindPurged, "purged", by); err != nil {
			return nil, err
		}
	}
	var files []dbFile
	err := tx.NewSelect().Model(&files).
		Where("release_id = ?", rel.ID).
		Where("state = ?", pypipackage.StatePurged).
		Order("created_at", "filename").Scan(ctx)
	return files, err
}

func (s *Store) PurgeRelease(ctx context.Context, tenantID, registryID, normalizedName, version, by string, deleteBlobs func(ctx context.Context, keys []string) error) (pypipackage.Release, int, error) {
	var rel dbRelease
	var files []dbFile
	err := s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		pkg, err := lockPackageByName(ctx, tx, tenantID, registryID, normalizedName)
		if err != nil {
			return err
		}
		if rel, err = releaseByVersion(ctx, tx, pkg.ID, version); err != nil {
			return err
		}
		files, err = purgeReleaseTx(ctx, tx, tenantID, registryID, normalizedName, &rel, by)
		return err
	})
	if err != nil {
		return pypipackage.Release{}, 0, err
	}
	if err := s.deleteContent(ctx, registryID, files, deleteBlobs); err != nil {
		return rel.toDomain(), len(files), err
	}
	return rel.toDomain(), len(files), nil
}

func (s *Store) PurgePackage(ctx context.Context, tenantID, registryID, normalizedName, by string, deleteBlobs func(ctx context.Context, keys []string) error) ([]pypipackage.Release, int, error) {
	var out []pypipackage.Release
	var files []dbFile
	err := s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		out, files = nil, nil
		pkg, err := lockPackageByName(ctx, tx, tenantID, registryID, normalizedName)
		if err != nil {
			return err
		}
		var rels []dbRelease
		if err := tx.NewSelect().Model(&rels).
			Where("package_id = ?", pkg.ID).
			Order("created_at", "canonical_version").
			For("UPDATE").Scan(ctx); err != nil {
			return err
		}
		for _, rel := range rels {
			if rel.State == pypipackage.ReleaseActive {
				return pypipackage.ErrNotRemoved
			}
		}
		if len(rels) == 0 {
			return pypipackage.ErrNotFound
		}
		for i := range rels {
			got, err := purgeReleaseTx(ctx, tx, tenantID, registryID, normalizedName, &rels[i], by)
			if err != nil {
				return err
			}
			files = append(files, got...)
			out = append(out, rels[i].toDomain())
		}
		return nil
	})
	if err != nil {
		return nil, 0, err
	}
	if err := s.deleteContent(ctx, registryID, files, deleteBlobs); err != nil {
		return out, len(files), err
	}
	return out, len(files), nil
}

func (s *Store) PurgeFile(ctx context.Context, tenantID, registryID, normalizedName, filename, by string, deleteBlobs func(ctx context.Context, keys []string) error) (pypipackage.File, error) {
	var f dbFile
	var out pypipackage.File
	err := s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		pkg, err := lockPackageByName(ctx, tx, tenantID, registryID, normalizedName)
		if err != nil {
			return err
		}
		if f, err = fileByName(ctx, tx, pkg.ID, filename); err != nil {
			return err
		}
		switch f.State {
		case pypipackage.StatePurged:
		case pypipackage.StateRemoved:
			if _, err := tx.NewUpdate().Model(&f).
				Set("state = ?", pypipackage.StatePurged).
				Where("id = ?", f.ID).Returning("*").Exec(ctx); err != nil {
				return err
			}
		default:
			return pypipackage.ErrNotRemoved
		}
		out, err = fileDomain(ctx, tx, f)
		return err
	})
	if err != nil {
		return pypipackage.File{}, err
	}
	if err := s.deleteContent(ctx, registryID, []dbFile{f}, deleteBlobs); err != nil {
		return out, err
	}
	return out, nil
}

func (s *Store) ListStalePending(ctx context.Context, cutoff time.Time, limit int) ([]pypipackage.PendingClaim, error) {
	var rows []struct {
		ID         string    `bun:"id"`
		TenantID   string    `bun:"tenant_id"`
		RegistryID string    `bun:"registry_id"`
		Name       string    `bun:"normalized_name"`
		Filename   string    `bun:"filename"`
		Version    string    `bun:"version"`
		Since      time.Time `bun:"pending_since"`
	}
	err := s.db.NewRaw(`SELECT f.id, f.tenant_id, f.registry_id, p.normalized_name, f.filename, f.version, f.pending_since
		FROM pypi_package_files f JOIN pypi_packages p ON p.id = f.package_id
		WHERE f.state = 'pending' AND f.pending_since < ?
		ORDER BY f.pending_since LIMIT ?`, cutoff, limit).Scan(ctx, &rows)
	if err != nil {
		return nil, err
	}
	out := make([]pypipackage.PendingClaim, len(rows))
	for i, r := range rows {
		out[i] = pypipackage.PendingClaim{ID: r.ID, TenantID: r.TenantID, RegistryID: r.RegistryID, Name: r.Name, Filename: r.Filename, Version: r.Version, Since: r.Since}
	}
	return out, nil
}

func (s *Store) ReapPending(ctx context.Context, claim pypipackage.PendingClaim, cutoff time.Time, deleteBlobs func(ctx context.Context, keys []string) error) (bool, error) {
	reaped := false
	err := s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		reaped = false
		if err := lockBlobs(ctx, tx, claim.RegistryID, true); err != nil {
			return err
		}
		var packageID string
		err := tx.NewSelect().Model((*dbFile)(nil)).Column("package_id").
			Where("id = ?", claim.ID).Where("tenant_id = ?", claim.TenantID).Scan(ctx, &packageID)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		// The project is locked like every other write, so a finishing
		// upload waits here and then finds its claim gone.
		if _, err := lockPackageByID(ctx, tx, packageID); err != nil {
			if errors.Is(err, pypipackage.ErrNotFound) {
				return nil
			}
			return err
		}
		var row dbFile
		err = tx.NewSelect().Model(&row).
			Where("id = ?", claim.ID).
			Where("state = ?", pypipackage.StatePending).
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
		keys, err := unreferencedKeys(ctx, tx, row.RegistryID, []dbFile{row})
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

func (s *Store) AllVersionsPurged(ctx context.Context, tenantID, normalizedName string) (bool, error) {
	var left bool
	err := s.db.NewRaw(`SELECT EXISTS (
			SELECT 1 FROM pypi_package_files f
			JOIN pypi_packages p ON p.id = f.package_id
			WHERE p.tenant_id = ? AND p.normalized_name = ? AND f.state <> 'purged')`, tenantID, normalizedName).Scan(ctx, &left)
	return !left, err
}
