package postgres

import (
	"context"
	"time"

	"github.com/uptrace/bun"

	"github.com/kurra-dev/kurra/internal/apkpackage"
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
	_, err := tx.NewRaw("SELECT "+fn+"(hashtextextended(?, 0))", "apk-content/"+registryID).Exec(ctx)
	return err
}

// lockPackages selects and locks the packages the ref names, one per
// architecture. A reference whose version cannot be canonicalised finds
// nothing.
func lockPackages(ctx context.Context, tx bun.Tx, tenantID, registryID string, ref apkpackage.Ref) ([]dbPackage, error) {
	key, err := apkpackage.VersionKey(ref.Version)
	if err != nil {
		return nil, apkpackage.ErrNotFound
	}
	var rows []dbPackage
	err = tx.NewSelect().Model(&rows).
		Where("tenant_id = ?", tenantID).
		Where("registry_id = ?", registryID).
		Where("name = ?", ref.Name).
		Where("version_key = ?", key).
		Order("id").
		For("UPDATE").Scan(ctx)
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return nil, apkpackage.ErrNotFound
	}
	return rows, nil
}

func ids(rows []dbPackage) []string {
	out := make([]string, len(rows))
	for i, r := range rows {
		out[i] = r.ID
	}
	return out
}

// listedRepos returns the repositories that list any of the packages, and
// locks them in a fixed order.
func listedRepos(ctx context.Context, tx bun.Tx, tenantID, registryID string, packageIDs []string) ([]apkpackage.RepoRef, error) {
	var members []dbMember
	if err := tx.NewSelect().Model(&members).
		Where("package_id IN (?)", bun.List(packageIDs)).
		Scan(ctx); err != nil {
		return nil, err
	}
	repos := make([]apkpackage.RepoRef, len(members))
	for i, m := range members {
		repos[i] = apkpackage.RepoRef{Branch: m.Branch, Repo: m.Repo, Arch: m.Arch}
	}
	repos = sortedRepos(repos)
	if err := lockRepos(ctx, tx, tenantID, registryID, repos); err != nil {
		return nil, err
	}
	return repos, nil
}

func toDomain(rows []dbPackage) []apkpackage.Package {
	out := make([]apkpackage.Package, len(rows))
	for i, r := range rows {
		out[i] = r.toDomain()
	}
	return out
}

func (s *Store) RemovePackage(ctx context.Context, tenantID, registryID string, ref apkpackage.Ref, by, reason string) ([]apkpackage.Package, error) {
	var out []dbPackage
	err := s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		rows, err := lockPackages(ctx, tx, tenantID, registryID, ref)
		if err != nil {
			return err
		}
		var live []dbPackage
		for _, r := range rows {
			if r.RemovedAt == nil && r.PurgedAt == nil {
				live = append(live, r)
			}
		}
		if len(live) == 0 {
			return apkpackage.ErrNotFound
		}
		repos, err := listedRepos(ctx, tx, tenantID, registryID, ids(live))
		if err != nil {
			return err
		}
		out = nil
		if err := tx.NewUpdate().Model(&out).
			Set("removed_at = now()").
			Set("removed_by = ?", by).
			Where("id IN (?)", bun.List(ids(live))).
			Returning("*").Scan(ctx); err != nil {
			return err
		}
		if _, _, err := tombstonespg.Add(ctx, tx, tenantID, registryID, ecosystem.Apk, live[0].Name,
			live[0].Version, tombstones.KindRemoved, reason, by); err != nil {
			return err
		}
		return bumpRepos(ctx, tx, registryID, repos)
	})
	if err != nil {
		return nil, err
	}
	return toDomain(out), nil
}

func (s *Store) RestorePackage(ctx context.Context, tenantID, registryID string, ref apkpackage.Ref, notBefore time.Time) ([]apkpackage.Package, error) {
	var out []dbPackage
	err := s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		rows, err := lockPackages(ctx, tx, tenantID, registryID, ref)
		if err != nil {
			return err
		}
		var removed []dbPackage
		purged := false
		for _, r := range rows {
			switch {
			case r.PurgedAt != nil:
				purged = true
			case r.RemovedAt != nil:
				removed = append(removed, r)
			}
		}
		switch {
		case purged:
			return apkpackage.ErrPurged
		case len(removed) == 0:
			return apkpackage.ErrNotRemoved
		}
		for _, r := range removed {
			if !r.RemovedAt.After(notBefore) {
				return apkpackage.ErrRetentionEnded
			}
		}
		repos, err := listedRepos(ctx, tx, tenantID, registryID, ids(removed))
		if err != nil {
			return err
		}
		out = nil
		if err := tx.NewUpdate().Model(&out).
			Set("removed_at = NULL").
			Set("removed_by = ''").
			Where("id IN (?)", bun.List(ids(removed))).
			Returning("*").Scan(ctx); err != nil {
			return err
		}
		if _, err := tombstonespg.ClearRemoved(ctx, tx, tenantID, registryID, ecosystem.Apk, removed[0].Name, removed[0].Version); err != nil {
			return err
		}
		return bumpRepos(ctx, tx, registryID, repos)
	})
	if err != nil {
		return nil, err
	}
	return toDomain(out), nil
}

// unreferencedKeys returns the object keys of the files of the packages that
// no package of the registry that is not purged references.
func unreferencedKeys(ctx context.Context, tx bun.Tx, registryID string, rows []dbPackage) ([]string, error) {
	digests := make([]string, 0, len(rows))
	seen := map[string]bool{}
	for _, r := range rows {
		if !seen[r.SHA256] {
			seen[r.SHA256] = true
			digests = append(digests, r.SHA256)
		}
	}
	var referenced []string
	if err := tx.NewSelect().Model((*dbPackage)(nil)).Distinct().Column("sha256").
		Where("registry_id = ?", registryID).
		Where("purged_at IS NULL").
		Where("sha256 IN (?)", bun.List(digests)).
		Scan(ctx, &referenced); err != nil {
		return nil, err
	}
	keep := make(map[string]bool, len(referenced))
	for _, d := range referenced {
		keep[d] = true
	}
	var keys []string
	for _, d := range digests {
		if !keep[d] {
			keys = append(keys, apkpackage.PoolKey(registryID, d))
		}
	}
	return keys, nil
}

func (s *Store) PurgePackage(ctx context.Context, tenantID, registryID string, ref apkpackage.Ref, by string, deleteBlobs func(ctx context.Context, keys []string) error) ([]apkpackage.Package, error) {
	var affected []dbPackage
	err := s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		rows, err := lockPackages(ctx, tx, tenantID, registryID, ref)
		if err != nil {
			return err
		}
		affected = nil
		var toPurge []string
		for _, r := range rows {
			if r.RemovedAt == nil && r.PurgedAt == nil {
				continue
			}
			affected = append(affected, r)
			if r.PurgedAt == nil {
				toPurge = append(toPurge, r.ID)
			}
		}
		if len(affected) == 0 {
			return apkpackage.ErrNotRemoved
		}
		if len(toPurge) == 0 {
			return nil
		}
		affected = nil
		if err := tx.NewUpdate().Model(&affected).
			Set("purged_at = now()").
			Where("id IN (?)", bun.List(toPurge)).
			Returning("*").Scan(ctx); err != nil {
			return err
		}
		_, _, err = tombstonespg.Add(ctx, tx, tenantID, registryID, ecosystem.Apk, rows[0].Name,
			rows[0].Version, tombstones.KindPurged, "purged", by)
		return err
	})
	if err != nil {
		return nil, err
	}
	out := toDomain(affected)
	if deleteBlobs == nil {
		return out, nil
	}
	err = s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		if err := lockContent(ctx, tx, registryID, true); err != nil {
			return err
		}
		keys, err := unreferencedKeys(ctx, tx, registryID, affected)
		if err != nil || len(keys) == 0 {
			return err
		}
		return deleteBlobs(ctx, keys)
	})
	return out, err
}

func (s *Store) ListPoolRegistries(ctx context.Context, after string, limit int) ([]apkpackage.PoolRegistry, error) {
	var rows []struct {
		ID       string `bun:"id"`
		TenantID string `bun:"tenant_id"`
	}
	q := s.db.NewSelect().TableExpr("registries").
		Column("id", "tenant_id").
		Where("ecosystem = ?", ecosystem.Apk).
		Where("kind = ?", registries.KindHosted).
		Where("state = 'active'").
		Order("id").Limit(limit)
	if after != "" {
		q = q.Where("id > ?", after)
	}
	if err := q.Scan(ctx, &rows); err != nil {
		return nil, err
	}
	out := make([]apkpackage.PoolRegistry, len(rows))
	for i, r := range rows {
		out[i] = apkpackage.PoolRegistry{TenantID: r.TenantID, RegistryID: r.ID}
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
				keys = append(keys, apkpackage.PoolKey(registryID, d))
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
