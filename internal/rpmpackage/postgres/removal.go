package postgres

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/uptrace/bun"

	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/rpmpackage"
	"github.com/kurra-dev/kurra/internal/tombstones"
	tombstonespg "github.com/kurra-dev/kurra/internal/tombstones/postgres"
)

// lockBlobs takes the registry's content lock for the rest of tx. An upload's
// claim takes it shared, so claims never wait for each other; a purge or reap
// takes it exclusive while it decides which files nothing references and
// deletes them. A claim therefore either committed before that decision, and
// keeps its file, or comes after the delete and writes its file after it.
func lockBlobs(ctx context.Context, tx bun.Tx, registryID string, exclusive bool) error {
	fn := "pg_advisory_xact_lock_shared"
	if exclusive {
		fn = "pg_advisory_xact_lock"
	}
	_, err := tx.NewRaw("SELECT "+fn+"(hashtextextended(?, 0))", "rpm-blobs/"+registryID).Exec(ctx)
	return err
}

// unreferencedKeys returns the object keys of the packages' files that no
// package row of the registry still references. Purged rows do not count:
// their file is gone or going.
func unreferencedKeys(ctx context.Context, tx bun.Tx, registryID string, packages []dbPackage) ([]string, error) {
	var keys []string
	seen := map[string]bool{}
	for _, p := range packages {
		if p.ContentDigest == "" || seen[p.ContentDigest] {
			continue
		}
		seen[p.ContentDigest] = true
		referenced, err := tx.NewSelect().Model((*dbPackage)(nil)).
			Where("registry_id = ?", registryID).
			Where("state <> ?", rpmpackage.StatePurged).
			Where("content_digest = ?", p.ContentDigest).
			Exists(ctx)
		if err != nil {
			return nil, err
		}
		if !referenced {
			keys = append(keys, rpmpackage.BlobKey(registryID, p.ContentDigest))
		}
	}
	return keys, nil
}

// lockPackage selects and locks the non-pending row ref names. A reference
// whose version, release or architecture cannot be canonicalised, or whose
// epoch differs from the stored one, finds nothing.
func lockPackage(ctx context.Context, tx bun.Tx, tenantID, registryID string, ref rpmpackage.Ref) (dbPackage, error) {
	var row dbPackage
	key, err := ref.VersionKey()
	if err != nil {
		return row, rpmpackage.ErrNotFound
	}
	err = tx.NewSelect().Model(&row).
		Where("tenant_id = ?", tenantID).
		Where("registry_id = ?", registryID).
		Where("name = ?", ref.Name).
		Where("version_key = ?", key).
		Where("epoch = ?", ref.Epoch).
		Where("state <> ?", rpmpackage.StatePending).
		For("UPDATE").Scan(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return row, rpmpackage.ErrNotFound
	}
	return row, err
}

func (s *Store) RemovePackage(ctx context.Context, tenantID, registryID string, ref rpmpackage.Ref, by, reason string) (rpmpackage.Package, error) {
	var out dbPackage
	err := s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		row, err := lockPackage(ctx, tx, tenantID, registryID, ref)
		if err != nil {
			return err
		}
		if row.State != rpmpackage.StateReady {
			return rpmpackage.ErrNotFound
		}
		if _, err := tx.NewUpdate().Model(&row).
			Set("state = ?", rpmpackage.StateRemoved).
			Set("removed_at = now()").
			Set("removed_by = ?", by).
			Where("id = ?", row.ID).
			Returning("*").Exec(ctx); err != nil {
			return err
		}
		if _, _, err := tombstonespg.Add(ctx, tx, tenantID, registryID, registries.RPM, row.Name,
			rpmpackage.TombstoneVersion(row.Version, row.Release, row.Arch), tombstones.KindRemoved, reason, by); err != nil {
			return err
		}
		out = row
		return bumpGeneration(ctx, tx, tenantID, registryID)
	})
	if err != nil {
		return rpmpackage.Package{}, err
	}
	return out.toDomain(), nil
}

func (s *Store) RestorePackage(ctx context.Context, tenantID, registryID string, ref rpmpackage.Ref, notBefore time.Time) (rpmpackage.Package, error) {
	var out dbPackage
	err := s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		row, err := lockPackage(ctx, tx, tenantID, registryID, ref)
		if err != nil {
			return err
		}
		switch row.State {
		case rpmpackage.StateReady:
			return rpmpackage.ErrNotRemoved
		case rpmpackage.StatePurged:
			return rpmpackage.ErrPurged
		}
		if row.RemovedAt != nil && !row.RemovedAt.After(notBefore) {
			return rpmpackage.ErrRetentionEnded
		}
		if _, err := tx.NewUpdate().Model((*dbPackage)(nil)).
			Set("state = ?", rpmpackage.StateReady).
			Set("removed_at = NULL").
			Set("removed_by = ''").
			Where("id = ?", row.ID).Exec(ctx); err != nil {
			return err
		}
		if _, err := tombstonespg.ClearRemoved(ctx, tx, tenantID, registryID, registries.RPM, row.Name,
			rpmpackage.TombstoneVersion(row.Version, row.Release, row.Arch)); err != nil {
			return err
		}
		// Read the row back: a NULL does not reset a pointer already set on row.
		if err := tx.NewSelect().Model(&out).Where("id = ?", row.ID).Scan(ctx); err != nil {
			return err
		}
		return bumpGeneration(ctx, tx, tenantID, registryID)
	})
	if err != nil {
		return rpmpackage.Package{}, err
	}
	return out.toDomain(), nil
}

func (s *Store) PurgePackage(ctx context.Context, tenantID, registryID string, ref rpmpackage.Ref, by string, deleteBlobs func(ctx context.Context, keys []string) error) (rpmpackage.Package, error) {
	var affected dbPackage
	err := s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		row, err := lockPackage(ctx, tx, tenantID, registryID, ref)
		if err != nil {
			return err
		}
		if row.State == rpmpackage.StateReady {
			return rpmpackage.ErrNotRemoved
		}
		if row.State != rpmpackage.StatePurged {
			if _, err := tx.NewUpdate().Model(&row).
				Set("state = ?", rpmpackage.StatePurged).
				Where("id = ?", row.ID).Returning("*").Exec(ctx); err != nil {
				return err
			}
			if _, _, err := tombstonespg.Add(ctx, tx, tenantID, registryID, registries.RPM, row.Name,
				rpmpackage.TombstoneVersion(row.Version, row.Release, row.Arch), tombstones.KindPurged, "purged", by); err != nil {
				return err
			}
		}
		affected = row
		return nil
	})
	if err != nil {
		return rpmpackage.Package{}, err
	}
	out := affected.toDomain()
	if deleteBlobs == nil {
		return out, nil
	}
	err = s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		if err := lockBlobs(ctx, tx, registryID, true); err != nil {
			return err
		}
		keys, err := unreferencedKeys(ctx, tx, registryID, []dbPackage{affected})
		if err != nil || len(keys) == 0 {
			return err
		}
		return deleteBlobs(ctx, keys)
	})
	return out, err
}

func (s *Store) ListStalePending(ctx context.Context, cutoff time.Time, limit int) ([]rpmpackage.PendingClaim, error) {
	var rows []dbPackage
	if err := s.db.NewSelect().Model(&rows).
		Where("state = ?", rpmpackage.StatePending).
		Where("pending_since < ?", cutoff).
		Order("pending_since", "id").
		Limit(limit).Scan(ctx); err != nil {
		return nil, err
	}
	out := make([]rpmpackage.PendingClaim, len(rows))
	for i, r := range rows {
		out[i] = rpmpackage.PendingClaim{ID: r.ID, TenantID: r.TenantID, RegistryID: r.RegistryID, Name: r.Name,
			Version: r.Version, Release: r.Release, Arch: r.Arch, Digest: r.ContentDigest}
		if r.PendingSince != nil {
			out[i].Since = *r.PendingSince
		}
	}
	return out, nil
}

func (s *Store) ReapPending(ctx context.Context, claim rpmpackage.PendingClaim, cutoff time.Time, deleteBlobs func(ctx context.Context, keys []string) error) (bool, error) {
	reaped := false
	err := s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		reaped = false
		if err := lockBlobs(ctx, tx, claim.RegistryID, true); err != nil {
			return err
		}
		var row dbPackage
		err := tx.NewSelect().Model(&row).
			Where("id = ?", claim.ID).
			Where("tenant_id = ?", claim.TenantID).
			Where("state = ?", rpmpackage.StatePending).
			Where("pending_since < ?", cutoff).
			For("UPDATE").Scan(ctx)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		if _, err := tx.NewDelete().Model((*dbPackage)(nil)).
			Where("id = ?", row.ID).Where("state = ?", rpmpackage.StatePending).Exec(ctx); err != nil {
			return err
		}
		keys, err := unreferencedKeys(ctx, tx, row.RegistryID, []dbPackage{row})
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
	left, err := s.db.NewSelect().Model((*dbPackage)(nil)).
		Where("tenant_id = ?", tenantID).
		Where("name = ?", name).
		Where("state <> ?", rpmpackage.StatePurged).
		Exists(ctx)
	return !left, err
}
