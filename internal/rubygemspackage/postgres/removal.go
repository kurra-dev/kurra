package postgres

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/uptrace/bun"

	"github.com/kurra-dev/kurra/internal/ecosystem"
	hosteddocpg "github.com/kurra-dev/kurra/internal/hosteddoc/postgres"
	"github.com/kurra-dev/kurra/internal/rubygemspackage"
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
	_, err := tx.NewRaw("SELECT "+fn+"(hashtextextended(?, 0))", "rubygems-blobs/"+registryID).Exec(ctx)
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
			Where("state <> ?", rubygemspackage.StatePurged).
			Where("content_digest = ?", v.ContentDigest).
			Exists(ctx)
		if err != nil {
			return nil, err
		}
		if !referenced {
			keys = append(keys, rubygemspackage.BlobKey(registryID, v.ContentDigest))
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

// lockPackageByID selects the gem row for update inside tx.
func lockPackageByID(ctx context.Context, tx bun.Tx, id string, row *dbPackage) error {
	err := tx.NewSelect().Model(row).Where("id = ?", id).For("UPDATE").Scan(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return rubygemspackage.ErrNotFound
	}
	return err
}

// touchPackage records a change to what the gem's documents show and
// refreshes pkg, then moves the registry's generation forward. It is the
// last statement of its transaction.
func touchPackage(ctx context.Context, tx bun.Tx, pkg *dbPackage) error {
	if _, err := tx.NewUpdate().Model(pkg).
		Set("updated_at = now()").
		Where("id = ?", pkg.ID).
		Returning("*").
		Exec(ctx); err != nil {
		return err
	}
	return hosteddocpg.Bump(ctx, tx, pkg.TenantID, pkg.RegistryID)
}

// versionByKey locks the version row of the gem whose canonical key is that of
// version and platform, in any state.
func versionByKey(ctx context.Context, tx bun.Tx, packageID, version, platform string) (dbVersion, error) {
	var row dbVersion
	key, err := rubygemspackage.ParseVersion(version, platform)
	if err != nil {
		return row, rubygemspackage.ErrNotFound
	}
	err = tx.NewSelect().Model(&row).
		Where("package_id = ?", packageID).
		Where("version_key = ?", key).
		For("UPDATE").Scan(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return row, rubygemspackage.ErrNotFound
	}
	return row, err
}

// removeTx removes the ready row v and writes its removed tombstone. The
// caller holds the gem lock and touches the gem.
func removeTx(ctx context.Context, tx bun.Tx, tenantID, registryID, name string, v *dbVersion, by, reason string) error {
	if _, err := tx.NewUpdate().Model(v).
		Set("state = ?", rubygemspackage.StateRemoved).
		Set("removed_at = now()").
		Set("removed_by = ?", by).
		Where("id = ?", v.ID).
		Returning("*").Exec(ctx); err != nil {
		return err
	}
	_, _, err := tombstonespg.Add(ctx, tx, tenantID, registryID, ecosystem.RubyGems, name,
		rubygemspackage.TombstoneVersion(v.Version, v.Platform), tombstones.KindRemoved, reason, by)
	return err
}

func (s *Store) RemoveVersion(ctx context.Context, tenantID, registryID, name, version, platform, by, reason string) (rubygemspackage.Package, rubygemspackage.Version, error) {
	var pkg dbPackage
	var out dbVersion
	err := s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		if err := lockPackage(ctx, tx, tenantID, registryID, name, &pkg); err != nil {
			return err
		}
		row, err := versionByKey(ctx, tx, pkg.ID, version, platform)
		if err != nil {
			return err
		}
		switch row.State {
		case rubygemspackage.StateReady:
		case rubygemspackage.StateRemoved, rubygemspackage.StatePurged:
			return rubygemspackage.ErrRemoved
		default:
			return rubygemspackage.ErrNotFound
		}
		if err := removeTx(ctx, tx, tenantID, registryID, pkg.Name, &row, by, reason); err != nil {
			return err
		}
		out = row
		return touchPackage(ctx, tx, &pkg)
	})
	if err != nil {
		return rubygemspackage.Package{}, rubygemspackage.Version{}, err
	}
	return pkg.toDomain(), out.toDomain(), nil
}

func (s *Store) RemovePackage(ctx context.Context, tenantID, registryID, name, by, reason string) (rubygemspackage.Package, []rubygemspackage.Version, error) {
	var pkg dbPackage
	var out []rubygemspackage.Version
	err := s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		out = nil
		if err := lockPackage(ctx, tx, tenantID, registryID, name, &pkg); err != nil {
			return err
		}
		var rows []dbVersion
		if err := tx.NewSelect().Model(&rows).
			Where("package_id = ?", pkg.ID).
			Where("state = ?", rubygemspackage.StateReady).
			Order("created_at", "id").
			For("UPDATE").Scan(ctx); err != nil {
			return err
		}
		if len(rows) == 0 {
			return rubygemspackage.ErrNotFound
		}
		for i := range rows {
			if err := removeTx(ctx, tx, tenantID, registryID, pkg.Name, &rows[i], by, reason); err != nil {
				return err
			}
			out = append(out, rows[i].toDomain())
		}
		return touchPackage(ctx, tx, &pkg)
	})
	if err != nil {
		return rubygemspackage.Package{}, nil, err
	}
	return pkg.toDomain(), out, nil
}

func (s *Store) RestoreVersion(ctx context.Context, tenantID, registryID, name, version, platform string, notBefore time.Time) (rubygemspackage.Package, rubygemspackage.Version, error) {
	var pkg dbPackage
	var out dbVersion
	err := s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		if err := lockPackage(ctx, tx, tenantID, registryID, name, &pkg); err != nil {
			return err
		}
		row, err := versionByKey(ctx, tx, pkg.ID, version, platform)
		if err != nil {
			return err
		}
		switch row.State {
		case rubygemspackage.StatePurged:
			return rubygemspackage.ErrPurged
		case rubygemspackage.StateRemoved:
			if row.RemovedAt != nil && !row.RemovedAt.After(notBefore) {
				return rubygemspackage.ErrRetentionEnded
			}
		case rubygemspackage.StateReady:
			return rubygemspackage.ErrNotRemoved
		default:
			return rubygemspackage.ErrNotFound
		}
		if _, err := tx.NewUpdate().Model((*dbVersion)(nil)).
			Set("state = ?", rubygemspackage.StateReady).
			Set("removed_at = NULL").
			Set("removed_by = ''").
			Where("id = ?", row.ID).Exec(ctx); err != nil {
			return err
		}
		if _, err := tombstonespg.ClearRemoved(ctx, tx, tenantID, registryID, ecosystem.RubyGems, pkg.Name,
			rubygemspackage.TombstoneVersion(row.Version, row.Platform)); err != nil {
			return err
		}
		// Read the row back: a NULL does not reset a pointer already set on row.
		if err := tx.NewSelect().Model(&out).Where("id = ?", row.ID).Scan(ctx); err != nil {
			return err
		}
		return touchPackage(ctx, tx, &pkg)
	})
	if err != nil {
		return rubygemspackage.Package{}, rubygemspackage.Version{}, err
	}
	return pkg.toDomain(), out.toDomain(), nil
}

// purgeTx marks the removed row v purged and upgrades its tombstone, or
// leaves a purged one as it is. A ready row is not removed. The caller holds
// the gem lock.
func purgeTx(ctx context.Context, tx bun.Tx, tenantID, registryID, name string, v *dbVersion, by string) error {
	switch v.State {
	case rubygemspackage.StatePurged:
		return nil
	case rubygemspackage.StateRemoved:
		if _, err := tx.NewUpdate().Model(v).
			Set("state = ?", rubygemspackage.StatePurged).
			Where("id = ?", v.ID).Returning("*").Exec(ctx); err != nil {
			return err
		}
		_, _, err := tombstonespg.Add(ctx, tx, tenantID, registryID, ecosystem.RubyGems, name,
			rubygemspackage.TombstoneVersion(v.Version, v.Platform), tombstones.KindPurged, "purged", by)
		return err
	case rubygemspackage.StateReady:
		return rubygemspackage.ErrNotRemoved
	}
	return rubygemspackage.ErrNotFound
}

func (s *Store) PurgeVersion(ctx context.Context, tenantID, registryID, name, version, platform, by string, deleteBlobs func(ctx context.Context, keys []string) error) (rubygemspackage.Package, rubygemspackage.Version, error) {
	var row dbVersion
	var pkg dbPackage
	err := s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		if err := lockPackage(ctx, tx, tenantID, registryID, name, &pkg); err != nil {
			return err
		}
		var err error
		if row, err = versionByKey(ctx, tx, pkg.ID, version, platform); err != nil {
			return err
		}
		if err := purgeTx(ctx, tx, tenantID, registryID, pkg.Name, &row, by); err != nil {
			return err
		}
		return hosteddocpg.Bump(ctx, tx, tenantID, registryID)
	})
	if err != nil {
		return rubygemspackage.Package{}, rubygemspackage.Version{}, err
	}
	if err := s.deleteContent(ctx, registryID, []dbVersion{row}, deleteBlobs); err != nil {
		return pkg.toDomain(), row.toDomain(), err
	}
	return pkg.toDomain(), row.toDomain(), nil
}

func (s *Store) PurgePackage(ctx context.Context, tenantID, registryID, name, by string, deleteBlobs func(ctx context.Context, keys []string) error) (rubygemspackage.Package, []rubygemspackage.Version, error) {
	var rows []dbVersion
	var pkg dbPackage
	err := s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		rows = nil
		if err := lockPackage(ctx, tx, tenantID, registryID, name, &pkg); err != nil {
			return err
		}
		if err := tx.NewSelect().Model(&rows).
			Where("package_id = ?", pkg.ID).
			Where("state <> ?", rubygemspackage.StatePending).
			Order("created_at", "id").
			For("UPDATE").Scan(ctx); err != nil {
			return err
		}
		if len(rows) == 0 {
			return rubygemspackage.ErrNotFound
		}
		for _, r := range rows {
			if r.State == rubygemspackage.StateReady {
				return rubygemspackage.ErrNotRemoved
			}
		}
		for i := range rows {
			if err := purgeTx(ctx, tx, tenantID, registryID, pkg.Name, &rows[i], by); err != nil {
				return err
			}
		}
		return hosteddocpg.Bump(ctx, tx, tenantID, registryID)
	})
	if err != nil {
		return rubygemspackage.Package{}, nil, err
	}
	out := make([]rubygemspackage.Version, len(rows))
	for i, r := range rows {
		out[i] = r.toDomain()
	}
	if err := s.deleteContent(ctx, registryID, rows, deleteBlobs); err != nil {
		return pkg.toDomain(), out, err
	}
	return pkg.toDomain(), out, nil
}

func (s *Store) ListStalePending(ctx context.Context, cutoff time.Time, limit int) ([]rubygemspackage.PendingClaim, error) {
	var rows []struct {
		ID         string    `bun:"id"`
		TenantID   string    `bun:"tenant_id"`
		RegistryID string    `bun:"registry_id"`
		Name       string    `bun:"name"`
		Version    string    `bun:"version"`
		Platform   string    `bun:"platform"`
		Digest     string    `bun:"content_digest"`
		Since      time.Time `bun:"pending_since"`
	}
	err := s.db.NewRaw(`SELECT v.id, v.tenant_id, v.registry_id, p.name, v.version, v.platform, v.content_digest, v.pending_since
		FROM rubygems_package_versions v JOIN rubygems_packages p ON p.id = v.package_id
		WHERE v.state = 'pending' AND v.pending_since < ?
		ORDER BY v.pending_since LIMIT ?`, cutoff, limit).Scan(ctx, &rows)
	if err != nil {
		return nil, err
	}
	out := make([]rubygemspackage.PendingClaim, len(rows))
	for i, r := range rows {
		out[i] = rubygemspackage.PendingClaim{ID: r.ID, TenantID: r.TenantID, RegistryID: r.RegistryID, Name: r.Name,
			Version: r.Version, Platform: r.Platform, Digest: r.Digest, Since: r.Since}
	}
	return out, nil
}

func (s *Store) ReapPending(ctx context.Context, claim rubygemspackage.PendingClaim, cutoff time.Time, deleteBlobs func(ctx context.Context, keys []string) error) (bool, error) {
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
		// The gem is locked like every other write, so a finishing push waits
		// here and then finds its claim gone.
		var pkg dbPackage
		if err := lockPackageByID(ctx, tx, packageID, &pkg); err != nil {
			if errors.Is(err, rubygemspackage.ErrNotFound) {
				return nil
			}
			return err
		}
		var row dbVersion
		err = tx.NewSelect().Model(&row).
			Where("id = ?", claim.ID).
			Where("state = ?", rubygemspackage.StatePending).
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
	var left bool
	err := s.db.NewRaw(`SELECT EXISTS (
			SELECT 1 FROM rubygems_package_versions v
			JOIN rubygems_packages p ON p.id = v.package_id
			WHERE p.tenant_id = ? AND p.name_key = ? AND v.state <> 'purged')`, tenantID, rubygemspackage.NameKey(name)).Scan(ctx, &left)
	return !left, err
}
