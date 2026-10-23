package postgres

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/uptrace/bun"

	"github.com/kurra-dev/kurra/internal/aptpackage"
	"github.com/kurra-dev/kurra/internal/debfile"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/tombstones"
	tombstonespg "github.com/kurra-dev/kurra/internal/tombstones/postgres"
)

// lockContent takes the registry's content lock for the rest of tx. A publish
// takes it shared, so publishes never wait for each other; a purge or a
// cleanup takes it exclusive while it decides which files nothing references
// and deletes them. A publish therefore either committed before that decision,
// and its package keeps the file, or comes after the delete and finds the file
// missing.
func lockContent(ctx context.Context, tx bun.Tx, registryID string, exclusive bool) error {
	fn := "pg_advisory_xact_lock_shared"
	if exclusive {
		fn = "pg_advisory_xact_lock"
	}
	_, err := tx.NewRaw("SELECT "+fn+"(hashtextextended(?, 0))", "apt-content/"+registryID).Exec(ctx)
	return err
}

// lockPackage selects and locks the package ref names. A reference whose
// version cannot be canonicalised finds nothing.
func lockPackage(ctx context.Context, tx bun.Tx, tenantID, registryID string, ref aptpackage.Ref) (dbPackage, error) {
	var row dbPackage
	key, err := ref.VersionKey()
	if err != nil {
		return row, aptpackage.ErrNotFound
	}
	err = tx.NewSelect().Model(&row).
		Where("tenant_id = ?", tenantID).
		Where("registry_id = ?", registryID).
		Where("name = ?", ref.Name).
		Where("version_key = ?", key).
		For("UPDATE").Scan(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return row, aptpackage.ErrNotFound
	}
	return row, err
}

// tombstoneVersion is the version a package is tombstoned under.
func tombstoneVersion(p dbPackage) string { return p.Version + "/" + p.Arch }

// lockSuites locks the named suites of the registry in a fixed order, so
// changes that touch several suites cannot deadlock.
func lockSuites(ctx context.Context, tx bun.Tx, registryID string, suites []string) error {
	if len(suites) == 0 {
		return nil
	}
	var locked []string
	return tx.NewSelect().Model((*dbSuite)(nil)).Column("suite").
		Where("registry_id = ?", registryID).
		Where("suite IN (?)", bun.List(suites)).
		Order("suite").For("UPDATE").Scan(ctx, &locked)
}

// bumpSuites grows the change counter of the suites, which tells the next
// read to build a new snapshot.
func bumpSuites(ctx context.Context, tx bun.Tx, registryID string, suites []string) error {
	if len(suites) == 0 {
		return nil
	}
	_, err := tx.NewUpdate().Model((*dbSuite)(nil)).
		Set("generation = generation + 1").Set("updated_at = now()").
		Where("registry_id = ?", registryID).
		Where("suite IN (?)", bun.List(suites)).
		Exec(ctx)
	return err
}

// listedSuites returns the suites that list the package now, ordered.
func listedSuites(ctx context.Context, tx bun.Tx, packageID string) ([]string, error) {
	var suites []string
	err := tx.NewSelect().Model((*dbMember)(nil)).Column("suite").
		Where("package_id = ?", packageID).
		Where("superseded_at IS NULL").
		Order("suite").Scan(ctx, &suites)
	return suites, err
}

func (s *Store) RemovePackage(ctx context.Context, tenantID, registryID string, ref aptpackage.Ref, by, reason string) (aptpackage.Package, error) {
	var out dbPackage
	err := s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		row, err := lockPackage(ctx, tx, tenantID, registryID, ref)
		if err != nil {
			return err
		}
		if row.RemovedAt != nil || row.PurgedAt != nil {
			return aptpackage.ErrNotFound
		}
		suites, err := listedSuites(ctx, tx, row.ID)
		if err != nil {
			return err
		}
		if err := lockSuites(ctx, tx, registryID, suites); err != nil {
			return err
		}
		if _, err := tx.NewUpdate().Model(&row).
			Set("removed_at = now()").
			Set("removed_by = ?", by).
			Where("id = ?", row.ID).
			Returning("*").Exec(ctx); err != nil {
			return err
		}
		if _, _, err := tombstonespg.Add(ctx, tx, tenantID, registryID, ecosystem.Apt, row.Name,
			tombstoneVersion(row), tombstones.KindRemoved, reason, by); err != nil {
			return err
		}
		out = row
		return bumpSuites(ctx, tx, registryID, suites)
	})
	if err != nil {
		return aptpackage.Package{}, err
	}
	return out.toDomain(), nil
}

func (s *Store) RestorePackage(ctx context.Context, tenantID, registryID string, ref aptpackage.Ref, notBefore time.Time) (aptpackage.Package, error) {
	var out dbPackage
	err := s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		row, err := lockPackage(ctx, tx, tenantID, registryID, ref)
		if err != nil {
			return err
		}
		switch {
		case row.PurgedAt != nil:
			return aptpackage.ErrPurged
		case row.RemovedAt == nil:
			return aptpackage.ErrNotRemoved
		case !row.RemovedAt.After(notBefore):
			return aptpackage.ErrRetentionEnded
		}
		suites, err := listedSuites(ctx, tx, row.ID)
		if err != nil {
			return err
		}
		if err := lockSuites(ctx, tx, registryID, suites); err != nil {
			return err
		}
		if _, err := tx.NewUpdate().Model((*dbPackage)(nil)).
			Set("removed_at = NULL").
			Set("removed_by = ''").
			Where("id = ?", row.ID).Exec(ctx); err != nil {
			return err
		}
		if _, err := tombstonespg.ClearRemoved(ctx, tx, tenantID, registryID, ecosystem.Apt, row.Name, tombstoneVersion(row)); err != nil {
			return err
		}
		// Versions were published into the suites while the package was
		// removed. Keep the rule that a suite lists one version of a package
		// and architecture: the newest.
		for _, suite := range suites {
			if err := resolveListing(ctx, tx, registryID, suite, row); err != nil {
				return err
			}
		}
		if err := tx.NewSelect().Model(&out).Where("id = ?", row.ID).Scan(ctx); err != nil {
			return err
		}
		return bumpSuites(ctx, tx, registryID, suites)
	})
	if err != nil {
		return aptpackage.Package{}, err
	}
	return out.toDomain(), nil
}

// resolveListing settles a restored package against the other versions its
// suite lists for the same name and architecture. If one is as new, the
// restored package is superseded; otherwise it supersedes the older ones.
func resolveListing(ctx context.Context, tx bun.Tx, registryID, suite string, restored dbPackage) error {
	var listed []struct {
		PackageID string `bun:"package_id"`
		Version   string `bun:"version"`
	}
	if err := tx.NewSelect().
		TableExpr("apt_suite_packages AS m").
		ColumnExpr("m.package_id, p.version").
		Join("JOIN apt_packages AS p ON p.id = m.package_id").
		Where("m.registry_id = ?", registryID).Where("m.suite = ?", suite).
		Where("p.name = ?", restored.Name).Where("p.arch = ?", restored.Arch).
		Where("m.superseded_at IS NULL").
		Where("p.removed_at IS NULL").
		Where("p.id <> ?", restored.ID).
		Scan(ctx, &listed); err != nil {
		return err
	}
	var older []string
	for _, l := range listed {
		if debfile.CompareVersions(l.Version, restored.Version) >= 0 {
			_, err := tx.NewUpdate().Model((*dbMember)(nil)).
				Set("superseded_at = now()").
				Where("registry_id = ?", registryID).Where("suite = ?", suite).Where("package_id = ?", restored.ID).
				Exec(ctx)
			return err
		}
		older = append(older, l.PackageID)
	}
	if len(older) == 0 {
		return nil
	}
	_, err := tx.NewUpdate().Model((*dbMember)(nil)).
		Set("superseded_at = now()").
		Where("registry_id = ?", registryID).Where("suite = ?", suite).
		Where("package_id IN (?)", bun.List(older)).
		Exec(ctx)
	return err
}

// unreferencedKey returns the object key of the package's file when no other
// package of the registry that is not purged has the same content.
func unreferencedKey(ctx context.Context, tx bun.Tx, registryID string, p dbPackage) ([]string, error) {
	referenced, err := tx.NewSelect().Model((*dbPackage)(nil)).
		Where("registry_id = ?", registryID).
		Where("purged_at IS NULL").
		Where("id <> ?", p.ID).
		Where("sha256 = ?", p.SHA256).
		Exists(ctx)
	if err != nil || referenced {
		return nil, err
	}
	return []string{aptpackage.PoolKey(registryID, p.SHA256)}, nil
}

func (s *Store) PurgePackage(ctx context.Context, tenantID, registryID string, ref aptpackage.Ref, by string, deleteBlobs func(ctx context.Context, keys []string) error) (aptpackage.Package, error) {
	var affected dbPackage
	err := s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		row, err := lockPackage(ctx, tx, tenantID, registryID, ref)
		if err != nil {
			return err
		}
		if row.RemovedAt == nil && row.PurgedAt == nil {
			return aptpackage.ErrNotRemoved
		}
		if row.PurgedAt == nil {
			if _, err := tx.NewUpdate().Model(&row).
				Set("purged_at = now()").
				Where("id = ?", row.ID).Returning("*").Exec(ctx); err != nil {
				return err
			}
			if _, _, err := tombstonespg.Add(ctx, tx, tenantID, registryID, ecosystem.Apt, row.Name,
				tombstoneVersion(row), tombstones.KindPurged, "purged", by); err != nil {
				return err
			}
		}
		affected = row
		return nil
	})
	if err != nil {
		return aptpackage.Package{}, err
	}
	out := affected.toDomain()
	if deleteBlobs == nil {
		return out, nil
	}
	err = s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		if err := lockContent(ctx, tx, registryID, true); err != nil {
			return err
		}
		keys, err := unreferencedKey(ctx, tx, registryID, affected)
		if err != nil || len(keys) == 0 {
			return err
		}
		return deleteBlobs(ctx, keys)
	})
	return out, err
}

func (s *Store) ListPoolRegistries(ctx context.Context, after string, limit int) ([]aptpackage.PoolRegistry, error) {
	var rows []struct {
		ID       string `bun:"id"`
		TenantID string `bun:"tenant_id"`
	}
	q := s.db.NewSelect().TableExpr("registries").
		Column("id", "tenant_id").
		Where("ecosystem = ?", ecosystem.Apt).
		Where("kind = ?", registries.KindHosted).
		Where("state = 'active'").
		Order("id").Limit(limit)
	if after != "" {
		q = q.Where("id > ?", after)
	}
	if err := q.Scan(ctx, &rows); err != nil {
		return nil, err
	}
	out := make([]aptpackage.PoolRegistry, len(rows))
	for i, r := range rows {
		out[i] = aptpackage.PoolRegistry{TenantID: r.TenantID, RegistryID: r.ID}
	}
	return out, nil
}

func (s *Store) ReapPool(ctx context.Context, tenantID, registryID string, digests []string, deleteBlobs func(ctx context.Context, keys []string) error) (int, error) {
	if len(digests) == 0 {
		return 0, nil
	}
	reaped := 0
	err := s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		reaped = 0
		if err := lockContent(ctx, tx, registryID, true); err != nil {
			return err
		}
		var referenced []string
		if err := tx.NewSelect().Model((*dbPackage)(nil)).Distinct().Column("sha256").
			Where("tenant_id = ?", tenantID).
			Where("registry_id = ?", registryID).
			Where("purged_at IS NULL").
			Where("sha256 IN (?)", bun.List(digests)).
			Scan(ctx, &referenced); err != nil {
			return err
		}
		keep := make(map[string]bool, len(referenced))
		for _, d := range referenced {
			keep[d] = true
		}
		var keys []string
		for _, d := range digests {
			if !keep[d] {
				keys = append(keys, aptpackage.PoolKey(registryID, d))
			}
		}
		if len(keys) == 0 {
			return nil
		}
		if err := deleteBlobs(ctx, keys); err != nil {
			return err
		}
		reaped = len(keys)
		return nil
	})
	return reaped, err
}
