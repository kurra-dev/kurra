package postgres

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"strings"
	"time"

	"github.com/uptrace/bun"

	"github.com/kurra-dev/kurra/internal/mavenpackage"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/tombstones"
	tombstonespg "github.com/kurra-dev/kurra/internal/tombstones/postgres"
)

// lockBlobs takes the registry's content lock for the rest of tx. A deploy's
// claim takes it shared, so claims never wait for each other; a purge, a reap
// or an outright delete takes it exclusive while it decides which objects
// nothing references and deletes them. A claim therefore either committed
// before that decision, and keeps its content, or comes after the delete and
// writes its content after it. The lock is always taken before any row lock.
func lockBlobs(ctx context.Context, tx bun.Tx, registryID string, exclusive bool) error {
	fn := "pg_advisory_xact_lock_shared"
	if exclusive {
		fn = "pg_advisory_xact_lock"
	}
	_, err := tx.NewRaw("SELECT "+fn+"(hashtextextended(?, 0))", "maven-blobs/"+registryID).Exec(ctx)
	return err
}

// fileDigests returns the distinct content digests of every file row of the
// version, whatever its state.
func fileDigests(ctx context.Context, db bun.IDB, versionID string) ([]string, error) {
	var digests []string
	err := db.NewSelect().Model((*dbFile)(nil)).
		ColumnExpr("DISTINCT content_digest").
		Where("version_id = ?", versionID).
		Scan(ctx, &digests)
	return digests, err
}

// unreferencedKeys returns the object keys of the digests that no file of a
// live version of the registry still references. Files of purged versions do
// not count: their content is gone or going.
func unreferencedKeys(ctx context.Context, tx bun.Tx, registryID string, digests []string) ([]string, error) {
	var keys []string
	seen := map[string]bool{}
	for _, digest := range digests {
		if digest == "" || seen[digest] {
			continue
		}
		seen[digest] = true
		var referenced bool
		err := tx.NewRaw(`SELECT EXISTS (
				SELECT 1 FROM maven_package_files f
				JOIN maven_package_versions v ON v.id = f.version_id
				WHERE f.registry_id = ? AND f.content_digest = ? AND v.state <> ?)`,
			registryID, digest, mavenpackage.StatePurged).Scan(ctx, &referenced)
		if err != nil {
			return nil, err
		}
		if !referenced {
			keys = append(keys, mavenpackage.BlobKey(registryID, digest))
		}
	}
	return keys, nil
}

// deleteContent deletes the objects of digests that nothing references, under
// the exclusive content lock.
func (s *Store) deleteContent(ctx context.Context, registryID string, digests []string, deleteBlobs mavenpackage.BlobDeleter) error {
	if len(digests) == 0 || deleteBlobs == nil {
		return nil
	}
	return s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		if err := lockBlobs(ctx, tx, registryID, true); err != nil {
			return err
		}
		keys, err := unreferencedKeys(ctx, tx, registryID, digests)
		if err != nil || len(keys) == 0 {
			return err
		}
		return deleteBlobs(ctx, keys)
	})
}

// dropEmpty deletes the staged build, the staged version and the package that
// a deleted file claim left with nothing in them.
func dropEmpty(ctx context.Context, tx bun.Tx, packageID, versionID, buildID string) error {
	if buildID != "" {
		if _, err := tx.NewDelete().Model((*dbBuild)(nil)).
			Where("id = ?", buildID).
			Where("state = ?", mavenpackage.BuildStaged).
			Where("NOT EXISTS (SELECT 1 FROM maven_package_files WHERE build_id = ?)", buildID).
			Exec(ctx); err != nil {
			return err
		}
	}
	if _, err := tx.NewDelete().Model((*dbVersion)(nil)).
		Where("id = ?", versionID).
		Where("state = ?", mavenpackage.StateStaged).
		Where("NOT EXISTS (SELECT 1 FROM maven_package_files WHERE version_id = ?)", versionID).
		Where("NOT EXISTS (SELECT 1 FROM maven_snapshot_builds WHERE version_id = ?)", versionID).
		Exec(ctx); err != nil {
		return err
	}
	_, err := tx.NewDelete().Model((*dbPackage)(nil)).
		Where("id = ?", packageID).
		Where("NOT EXISTS (SELECT 1 FROM maven_package_versions WHERE package_id = ?)", packageID).
		Exec(ctx)
	return err
}

func (s *Store) RemoveVersion(ctx context.Context, tenantID, registryID, groupID, artifactID, version, by, reason string, deleteBlobs mavenpackage.BlobDeleter) (mavenpackage.Removal, error) {
	var out mavenpackage.Removal
	var digests []string
	err := s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		digests = nil
		pkg, ver, err := s.lookupVersion(ctx, tx, tenantID, registryID, groupID, artifactID, version, true)
		if err != nil {
			return err
		}
		if ver.State == mavenpackage.StateRemoved || ver.State == mavenpackage.StatePurged {
			return mavenpackage.ErrNotFound
		}
		if ver.IsSnapshot || ver.State == mavenpackage.StateStaged {
			// Mutable content, or a release that was never available: an
			// ordinary delete with nothing to protect.
			if digests, err = fileDigests(ctx, tx, ver.ID); err != nil {
				return err
			}
			if _, err := tx.NewDelete().Model((*dbVersion)(nil)).Where("id = ?", ver.ID).Exec(ctx); err != nil {
				return err
			}
			if _, err := tx.NewDelete().Model((*dbPackage)(nil)).
				Where("id = ?", pkg.ID).
				Where("NOT EXISTS (SELECT 1 FROM maven_package_versions WHERE package_id = ?)", pkg.ID).
				Exec(ctx); err != nil {
				return err
			}
			out = mavenpackage.Removal{Version: ver.toDomain(), Deleted: true}
			if ver.State != mavenpackage.StateReady {
				return nil
			}
			return bumpIfPresent(ctx, tx, pkg.ID)
		}
		if _, err := tx.NewUpdate().Model((*dbVersion)(nil)).
			Set("state = ?", mavenpackage.StateRemoved).
			Set("removed_at = now()").
			Set("removed_by = ?", by).
			Where("id = ?", ver.ID).Exec(ctx); err != nil {
			return err
		}
		if _, _, err := tombstonespg.Add(ctx, tx, tenantID, registryID, registries.Maven, groupID+":"+artifactID, ver.Version, tombstones.KindRemoved, reason, by); err != nil {
			return err
		}
		removed, err := versionRow(ctx, tx, pkg.ID, ver.VersionKey, false)
		if err != nil {
			return err
		}
		out = mavenpackage.Removal{Version: removed.toDomain()}
		return bumpPackage(ctx, tx, pkg.ID)
	})
	if err != nil {
		return mavenpackage.Removal{}, err
	}
	if out.Deleted {
		// The rows are gone and cannot be retried, so a failed delete leaves
		// the objects for the registry's purge instead of failing the removal.
		if err := s.deleteContent(ctx, registryID, digests, deleteBlobs); err != nil {
			slog.WarnContext(ctx, "maven removal: delete content failed", "registry_id", registryID, "err", err)
		}
	}
	return out, nil
}

func (s *Store) RestoreVersion(ctx context.Context, tenantID, registryID, groupID, artifactID, version string, notBefore time.Time) (mavenpackage.Version, error) {
	var out mavenpackage.Version
	err := s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		pkg, ver, err := s.lookupVersion(ctx, tx, tenantID, registryID, groupID, artifactID, version, true)
		if err != nil {
			return err
		}
		switch ver.State {
		case mavenpackage.StatePurged:
			return mavenpackage.ErrPurged
		case mavenpackage.StateRemoved:
		default:
			return mavenpackage.ErrNotRemoved
		}
		if ver.RemovedAt != nil && !ver.RemovedAt.After(notBefore) {
			return mavenpackage.ErrRetentionEnded
		}
		if _, err := tx.NewUpdate().Model((*dbVersion)(nil)).
			Set("state = ?", mavenpackage.StateReady).
			Set("removed_at = NULL").
			Set("removed_by = ''").
			Where("id = ?", ver.ID).Exec(ctx); err != nil {
			return err
		}
		if _, err := tombstonespg.ClearRemoved(ctx, tx, tenantID, registryID, registries.Maven, groupID+":"+artifactID, ver.Version); err != nil {
			return err
		}
		restored, err := versionRow(ctx, tx, pkg.ID, ver.VersionKey, false)
		if err != nil {
			return err
		}
		out = restored.toDomain()
		return bumpPackage(ctx, tx, pkg.ID)
	})
	if err != nil {
		return mavenpackage.Version{}, err
	}
	return out, nil
}

func (s *Store) PurgeVersion(ctx context.Context, tenantID, registryID, groupID, artifactID, version, by string, deleteBlobs mavenpackage.BlobDeleter) (mavenpackage.Version, error) {
	var out mavenpackage.Version
	var digests []string
	err := s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		_, ver, err := s.lookupVersion(ctx, tx, tenantID, registryID, groupID, artifactID, version, true)
		if err != nil {
			return err
		}
		switch ver.State {
		case mavenpackage.StateRemoved:
			if _, err := tx.NewUpdate().Model((*dbVersion)(nil)).
				Set("state = ?", mavenpackage.StatePurged).
				Where("id = ?", ver.ID).Exec(ctx); err != nil {
				return err
			}
			if _, _, err := tombstonespg.Add(ctx, tx, tenantID, registryID, registries.Maven, groupID+":"+artifactID, ver.Version, tombstones.KindPurged, "purged", by); err != nil {
				return err
			}
			ver.State = mavenpackage.StatePurged
		case mavenpackage.StatePurged:
		default:
			return mavenpackage.ErrNotRemoved
		}
		// A deploy still writing a file of the version loses its claim.
		if digests, err = fileDigests(ctx, tx, ver.ID); err != nil {
			return err
		}
		if _, err := tx.NewDelete().Model((*dbFile)(nil)).
			Where("version_id = ?", ver.ID).
			Where("state = ?", mavenpackage.FileStatePending).Exec(ctx); err != nil {
			return err
		}
		out = ver.toDomain()
		return nil
	})
	if err != nil {
		return mavenpackage.Version{}, err
	}
	if err := s.deleteContent(ctx, registryID, digests, deleteBlobs); err != nil {
		return out, err
	}
	return out, nil
}

func (s *Store) ListStalePending(ctx context.Context, cutoff time.Time, limit int) ([]mavenpackage.PendingClaim, error) {
	var rows []struct {
		ID         string    `bun:"id"`
		TenantID   string    `bun:"tenant_id"`
		RegistryID string    `bun:"registry_id"`
		GroupID    string    `bun:"group_id"`
		ArtifactID string    `bun:"artifact_id"`
		Version    string    `bun:"version"`
		Path       string    `bun:"path"`
		Digest     string    `bun:"content_digest"`
		Since      time.Time `bun:"claimed_at"`
	}
	err := s.db.NewRaw(`SELECT f.id, f.tenant_id, f.registry_id, p.group_id, p.artifact_id, v.version, f.path, f.content_digest, f.claimed_at
		FROM maven_package_files f
		JOIN maven_package_versions v ON v.id = f.version_id
		JOIN maven_packages p ON p.id = v.package_id
		WHERE f.state = 'pending' AND f.claimed_at < ?
		ORDER BY f.claimed_at LIMIT ?`, cutoff, limit).Scan(ctx, &rows)
	if err != nil {
		return nil, err
	}
	out := make([]mavenpackage.PendingClaim, len(rows))
	for i, r := range rows {
		out[i] = mavenpackage.PendingClaim{ID: r.ID, TenantID: r.TenantID, RegistryID: r.RegistryID, GroupID: r.GroupID,
			ArtifactID: r.ArtifactID, Version: r.Version, Path: r.Path, Digest: r.Digest, Since: r.Since}
	}
	return out, nil
}

func (s *Store) ReapPending(ctx context.Context, claim mavenpackage.PendingClaim, cutoff time.Time, deleteBlobs mavenpackage.BlobDeleter) (bool, error) {
	reaped := false
	err := s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		reaped = false
		if err := lockBlobs(ctx, tx, claim.RegistryID, true); err != nil {
			return err
		}
		var owner struct {
			VersionID string `bun:"version_id"`
			PackageID string `bun:"package_id"`
		}
		err := tx.NewRaw(`SELECT f.version_id, v.package_id FROM maven_package_files f
			JOIN maven_package_versions v ON v.id = f.version_id
			WHERE f.id = ? AND f.tenant_id = ?`, claim.ID, claim.TenantID).Scan(ctx, &owner)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		// The package is locked like every other write, so a finishing deploy
		// waits here and then finds its claim gone.
		var pkgID string
		err = tx.NewSelect().Model((*dbPackage)(nil)).Column("id").
			Where("id = ?", owner.PackageID).For("UPDATE").Scan(ctx, &pkgID)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		var row dbFile
		err = tx.NewSelect().Model(&row).
			Where("id = ?", claim.ID).
			Where("state = ?", mavenpackage.FileStatePending).
			Where("claimed_at < ?", cutoff).
			For("UPDATE").Scan(ctx)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		if _, err := tx.NewDelete().Model((*dbFile)(nil)).Where("id = ?", row.ID).Exec(ctx); err != nil {
			return err
		}
		buildID := ""
		if row.BuildID != nil {
			buildID = *row.BuildID
		}
		if err := dropEmpty(ctx, tx, owner.PackageID, owner.VersionID, buildID); err != nil {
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

func (s *Store) AllVersionsPurged(ctx context.Context, tenantID, name string) (bool, error) {
	groupID, artifactID, ok := strings.Cut(name, ":")
	if !ok {
		return true, nil
	}
	var left bool
	err := s.db.NewRaw(`SELECT EXISTS (
			SELECT 1 FROM maven_package_versions v
			JOIN maven_packages p ON p.id = v.package_id
			WHERE p.tenant_id = ? AND p.group_id = ? AND p.artifact_id = ? AND v.state <> 'purged')`,
		tenantID, groupID, artifactID).Scan(ctx, &left)
	return !left, err
}
