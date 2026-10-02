// Package postgres is the PostgreSQL implementation of npmpackage.Store,
// built on bun (github.com/uptrace/bun).
package postgres

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"maps"
	"strings"
	"time"

	"github.com/uptrace/bun"
	"github.com/uptrace/bun/dialect/pgdialect"

	"github.com/kurra-dev/kurra/internal/npmpackage"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/reservations"
	"github.com/kurra-dev/kurra/internal/tombstones"
	tombstonespg "github.com/kurra-dev/kurra/internal/tombstones/postgres"
)

type dbPackage struct {
	bun.BaseModel `bun:"table:npm_packages,alias:p"`

	ID         string            `bun:"id,pk,type:uuid,default:gen_random_uuid()"`
	TenantID   string            `bun:"tenant_id,notnull"`
	RegistryID string            `bun:"registry_id,notnull"`
	Name       string            `bun:"name,notnull"`
	DistTags   map[string]string `bun:"dist_tags,type:jsonb"`
	Rev        int64             `bun:"rev,notnull,default:1"`
	CreatedAt  time.Time         `bun:"created_at,notnull,default:now()"`
	UpdatedAt  time.Time         `bun:"updated_at,notnull,default:now()"`
}

func (p dbPackage) toDomain() npmpackage.Package {
	return npmpackage.Package{
		ID:         p.ID,
		TenantID:   p.TenantID,
		RegistryID: p.RegistryID,
		Name:       p.Name,
		DistTags:   p.DistTags,
		Rev:        p.Rev,
		CreatedAt:  p.CreatedAt,
		UpdatedAt:  p.UpdatedAt,
	}
}

type dbVersion struct {
	bun.BaseModel `bun:"table:npm_package_versions,alias:v"`

	ID            string         `bun:"id,pk,type:uuid,default:gen_random_uuid()"`
	TenantID      string         `bun:"tenant_id,notnull"`
	RegistryID    string         `bun:"registry_id,notnull"`
	PackageID     string         `bun:"package_id,notnull"`
	Version       string         `bun:"version,notnull"`
	VersionKey    string         `bun:"version_key,notnull"`
	Manifest      map[string]any `bun:"manifest,type:jsonb"`
	ContentDigest string         `bun:"content_digest,notnull"`
	Shasum        string         `bun:"shasum,notnull"`
	Integrity     string         `bun:"integrity,notnull"`
	SizeBytes     int64          `bun:"size_bytes,notnull"`
	Deprecated    string         `bun:"deprecated,notnull"`
	PublishedBy   string         `bun:"published_by,notnull"`
	State         string         `bun:"state,notnull,default:'ready'"`
	PendingSince  *time.Time     `bun:"pending_since"`
	RemovedAt     *time.Time     `bun:"removed_at"`
	RemovedBy     string         `bun:"removed_by,notnull"`
	CreatedAt     time.Time      `bun:"created_at,notnull,default:now()"`
}

func (v dbVersion) toDomain() npmpackage.Version {
	return npmpackage.Version{
		ID:            v.ID,
		Version:       v.Version,
		VersionKey:    v.VersionKey,
		Manifest:      v.Manifest,
		ContentDigest: v.ContentDigest,
		Shasum:        v.Shasum,
		Integrity:     v.Integrity,
		SizeBytes:     v.SizeBytes,
		Deprecated:    v.Deprecated,
		PublishedBy:   v.PublishedBy,
		State:         v.State,
		PendingSince:  v.PendingSince,
		RemovedAt:     v.RemovedAt,
		RemovedBy:     v.RemovedBy,
		CreatedAt:     v.CreatedAt,
	}
}

// Store implements npmpackage.Store against a *bun.DB opened with
// internal/db.Connect, after internal/db.Migrate has applied the schema.
type Store struct {
	db *bun.DB
}

// New wraps an already-connected, already-migrated database.
func New(database *bun.DB) *Store {
	return &Store{db: database}
}

func (s *Store) GetPackage(ctx context.Context, tenantID, registryID, name string) (npmpackage.Package, error) {
	row := new(dbPackage)
	err := s.db.NewSelect().Model(row).
		Where("tenant_id = ?", tenantID).
		Where("registry_id = ?", registryID).
		Where("name = ?", name).
		Scan(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return npmpackage.Package{}, npmpackage.ErrNotFound
	}
	if err != nil {
		return npmpackage.Package{}, err
	}
	return row.toDomain(), nil
}

// HostedNames implements npmpackage.Store.
func (s *Store) HostedNames(ctx context.Context, tenantID string, names []string) (map[string]bool, error) {
	out := make(map[string]bool)
	if len(names) == 0 {
		return out, nil
	}
	var found []string
	err := s.db.NewSelect().Model((*dbPackage)(nil)).
		Column("name").
		Where("tenant_id = ?", tenantID).
		Where("name IN (?)", bun.List(names)).
		Scan(ctx, &found)
	if err != nil {
		return nil, err
	}
	for _, name := range found {
		out[name] = true
	}
	return out, nil
}

// lockPackage selects the package row for update inside tx, so writes to one
// package serialize and the rev bump cannot be lost.
func lockPackage(ctx context.Context, tx bun.Tx, tenantID, registryID, name string, row *dbPackage) error {
	err := tx.NewSelect().Model(row).
		Where("tenant_id = ?", tenantID).
		Where("registry_id = ?", registryID).
		Where("name = ?", name).
		For("UPDATE").
		Scan(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return npmpackage.ErrNotFound
	}
	return err
}

// bumpRev increments the package's rev inside tx and refreshes row.
func bumpRev(ctx context.Context, tx bun.Tx, row *dbPackage) error {
	_, err := tx.NewUpdate().Model(row).
		Set("rev = rev + 1").
		Set("updated_at = now()").
		Where("id = ?", row.ID).
		Returning("*").
		Exec(ctx)
	return err
}

// checkRev is the compare-and-swap of a write that carries the revision the
// client read; row is the locked package.
func checkRev(row *dbPackage, rev int64) error {
	if row.Rev != rev {
		return npmpackage.ErrRevConflict
	}
	return nil
}

// saveDistTags writes tags as the package's dist-tags and bumps rev (unless
// bump is false, for a package created by this very transaction), then
// refreshes row.
func saveDistTags(ctx context.Context, tx bun.Tx, row *dbPackage, tags map[string]string, bump bool) error {
	row.DistTags = tags
	q := tx.NewUpdate().Model(row).
		Column("dist_tags").
		Set("updated_at = now()").
		Where("id = ?", row.ID).
		Returning("*")
	if bump {
		q = q.Set("rev = rev + 1")
	}
	_, err := q.Exec(ctx)
	return err
}

// readyVersions returns the set of ready versions of the package.
func readyVersions(ctx context.Context, tx bun.Tx, packageID string) (map[string]bool, error) {
	var versions []string
	err := tx.NewSelect().Model((*dbVersion)(nil)).
		Column("version").
		Where("package_id = ?", packageID).
		Where("state = ?", npmpackage.StateReady).
		Scan(ctx, &versions)
	if err != nil {
		return nil, err
	}
	set := make(map[string]bool, len(versions))
	for _, v := range versions {
		set[v] = true
	}
	return set, nil
}

// PublishVersion find-or-creates the package row, inserts v, then runs
// store before commit — see npmpackage.Store. ON CONFLICT DO NOTHING makes
// concurrent first publishes wait for each other instead of failing, and a
// unique violation on the version insert is translated to ErrVersionExists.
func (s *Store) PublishVersion(ctx context.Context, tenantID, registryID, name string, v npmpackage.Version, distTags map[string]string, store func(ctx context.Context) error) (npmpackage.Package, npmpackage.Version, error) {
	claim, created, err := s.claimVersion(ctx, tenantID, registryID, name, v, distTags)
	if err != nil {
		return npmpackage.Package{}, npmpackage.Version{}, err
	}
	if err := store(ctx); err != nil {
		s.abandonClaim(context.WithoutCancel(ctx), claim)
		return npmpackage.Package{}, npmpackage.Version{}, err
	}
	// A failure from here on leaves the claim (and the tarball) for the
	// reaper, which removes both together once the claim is stale.
	var pkgRow dbPackage
	var verRow dbVersion
	err = s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		if err := lockPackage(ctx, tx, tenantID, registryID, name, &pkgRow); err != nil {
			return err
		}
		res, err := tx.NewUpdate().Model(&verRow).
			Set("state = ?", npmpackage.StateReady).
			Set("pending_since = NULL").
			Where("id = ?", claim.ID).
			Where("state = ?", npmpackage.StatePending).
			Returning("*").
			Exec(ctx)
		if err != nil {
			return err
		}
		if err := rowsAffectedOr(res, npmpackage.ErrClaimLost); err != nil {
			return err
		}
		tags := maps.Clone(pkgRow.DistTags)
		if tags == nil {
			tags = map[string]string{}
		}
		ready, err := readyVersions(ctx, tx, pkgRow.ID)
		if err != nil {
			return err
		}
		for tag, target := range distTags {
			if !ready[target] {
				return npmpackage.ErrInvalidDistTag
			}
			tags[tag] = target
		}
		// The package row this publish created starts at rev 1; every
		// later write bumps it.
		return saveDistTags(ctx, tx, &pkgRow, tags, !created)
	})
	if err != nil {
		return npmpackage.Package{}, npmpackage.Version{}, err
	}
	return pkgRow.toDomain(), verRow.toDomain(), nil
}

// claimVersion is the first step of PublishVersion: find-or-create the
// package row and insert v as pending, in one short transaction.
// ON CONFLICT DO NOTHING makes concurrent first publishes wait for each other
// instead of failing, and a conflict on the version insert means another
// publish holds the claim or the version exists in some state.
func (s *Store) claimVersion(ctx context.Context, tenantID, registryID, name string, v npmpackage.Version, distTags map[string]string) (claim dbVersion, created bool, err error) {
	err = s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		newPkg := dbPackage{TenantID: tenantID, RegistryID: registryID, Name: name, DistTags: map[string]string{}}
		res, err := tx.NewInsert().Model(&newPkg).On("CONFLICT (registry_id, name) DO NOTHING").Exec(ctx)
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		if err != nil {
			return err
		}
		created = n > 0
		var pkgRow dbPackage
		if err := lockPackage(ctx, tx, tenantID, registryID, name, &pkgRow); err != nil {
			return err
		}
		tombstoned, err := tombstonespg.IsTombstoned(ctx, tx, tenantID, registryID, registries.NPM, name, v.Version)
		if err != nil {
			return err
		}
		if tombstoned {
			return npmpackage.ErrVersionRemoved
		}

		now := time.Now()
		claim = dbVersion{
			TenantID:      tenantID,
			RegistryID:    registryID,
			PackageID:     pkgRow.ID,
			Version:       v.Version,
			VersionKey:    v.VersionKey,
			Manifest:      v.Manifest,
			ContentDigest: v.ContentDigest,
			Shasum:        v.Shasum,
			Integrity:     v.Integrity,
			SizeBytes:     v.SizeBytes,
			PublishedBy:   v.PublishedBy,
			State:         npmpackage.StatePending,
			PendingSince:  &now,
		}
		inserted, err := tx.NewInsert().Model(&claim).On("CONFLICT DO NOTHING").Returning("*").Exec(ctx)
		if err != nil {
			return err
		}
		if n, err := inserted.RowsAffected(); err != nil {
			return err
		} else if n == 0 {
			var state string
			err := tx.NewSelect().Model((*dbVersion)(nil)).Column("state").
				Where("package_id = ?", pkgRow.ID).
				Where("version_key = ? OR version = ?", v.VersionKey, v.Version).
				Limit(1).Scan(ctx, &state)
			if err == nil && (state == npmpackage.StateRemoved || state == npmpackage.StatePurged) {
				return npmpackage.ErrVersionRemoved
			}
			return npmpackage.ErrVersionExists
		}

		// Checked before the tarball is written so a bad tag leaves no
		// orphan; the last step checks again.
		var ready map[string]bool
		for _, target := range distTags {
			if target == v.Version {
				continue
			}
			if ready == nil {
				if ready, err = readyVersions(ctx, tx, pkgRow.ID); err != nil {
					return err
				}
			}
			if !ready[target] {
				return npmpackage.ErrInvalidDistTag
			}
		}
		return nil
	})
	return claim, created, err
}

// abandonClaim deletes the pending row of a publish whose tarball could not
// be written, and the package row too when this was its only version, so a
// failed first publish does not leave the name owned.
func (s *Store) abandonClaim(ctx context.Context, claim dbVersion) {
	err := s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		return deleteClaim(ctx, tx, claim.PackageID, claim.ID)
	})
	if err != nil {
		slog.WarnContext(ctx, "npm publish: abandon claim failed; the reaper will remove it", "version_id", claim.ID, "err", err)
	}
}

// deleteClaim deletes the pending version id of package packageID and the
// package when no version of any state is left. It locks the package first,
// like every other write, so it cannot deadlock with them.
func deleteClaim(ctx context.Context, tx bun.Tx, packageID, id string) error {
	var pkgRow dbPackage
	err := tx.NewSelect().Model(&pkgRow).Where("id = ?", packageID).For("UPDATE").Scan(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if _, err := tx.NewDelete().Model((*dbVersion)(nil)).
		Where("id = ?", id).Where("state = ?", npmpackage.StatePending).Exec(ctx); err != nil {
		return err
	}
	_, err = tx.NewDelete().Model((*dbPackage)(nil)).
		Where("id = ?", packageID).
		Where("NOT EXISTS (SELECT 1 FROM npm_package_versions WHERE package_id = ?)", packageID).
		Exec(ctx)
	return err
}

func (s *Store) GetVersion(ctx context.Context, tenantID, registryID, name, version string) (npmpackage.Version, error) {
	pkg, err := s.GetPackage(ctx, tenantID, registryID, name)
	if err != nil {
		return npmpackage.Version{}, err
	}

	row := new(dbVersion)
	err = s.db.NewSelect().Model(row).
		Where("package_id = ?", pkg.ID).
		Where("version = ?", version).
		Where("state = ?", npmpackage.StateReady).
		Scan(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return npmpackage.Version{}, npmpackage.ErrNotFound
	}
	if err != nil {
		return npmpackage.Version{}, err
	}
	return row.toDomain(), nil
}

func (s *Store) ListVersions(ctx context.Context, tenantID, registryID, name string) ([]npmpackage.Version, error) {
	pkg, err := s.GetPackage(ctx, tenantID, registryID, name)
	if err != nil {
		return nil, err
	}

	var rows []dbVersion
	if err := s.db.NewSelect().Model(&rows).
		Where("package_id = ?", pkg.ID).
		Where("state = ?", npmpackage.StateReady).
		Order("created_at").Scan(ctx); err != nil {
		return nil, err
	}
	out := make([]npmpackage.Version, len(rows))
	for i, r := range rows {
		out[i] = r.toDomain()
	}
	return out, nil
}

func (s *Store) SetDeprecations(ctx context.Context, tenantID, registryID, name string, rev int64, messages map[string]string) (npmpackage.Package, error) {
	var pkgRow dbPackage
	err := s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		if err := lockPackage(ctx, tx, tenantID, registryID, name, &pkgRow); err != nil {
			return err
		}
		if err := checkRev(&pkgRow, rev); err != nil {
			return err
		}
		for version, message := range messages {
			res, err := tx.NewUpdate().Model((*dbVersion)(nil)).
				Set("deprecated = ?", message).
				Where("package_id = ?", pkgRow.ID).
				Where("version = ?", version).
				Where("state = ?", npmpackage.StateReady).
				Exec(ctx)
			if err != nil {
				return err
			}
			if err := rowsAffectedOrNotFound(res); err != nil {
				return err
			}
		}
		return bumpRev(ctx, tx, &pkgRow)
	})
	if err != nil {
		return npmpackage.Package{}, err
	}
	return pkgRow.toDomain(), nil
}

// SetDistTag verifies version is an already-published version of name,
// then read-modify-writes it into the package's dist_tags jsonb column —
// in one transaction under the package row lock, so a concurrent SetDistTag
// for a different tag on the same package can't clobber this one's write.
func (s *Store) SetDistTag(ctx context.Context, tenantID, registryID, name, tag, version string) (npmpackage.Package, error) {
	var pkgRow dbPackage

	err := s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		if err := lockPackage(ctx, tx, tenantID, registryID, name, &pkgRow); err != nil {
			return err
		}

		exists, err := tx.NewSelect().Model((*dbVersion)(nil)).
			Where("package_id = ?", pkgRow.ID).
			Where("version = ?", version).
			Where("state = ?", npmpackage.StateReady).
			Exists(ctx)
		if err != nil {
			return err
		}
		if !exists {
			return npmpackage.ErrNotFound
		}

		_, err = tx.NewUpdate().Model(&pkgRow).
			Set("dist_tags = jsonb_set(dist_tags, ARRAY[?]::text[], to_jsonb(?::text), true)", tag, version).
			Set("rev = rev + 1").
			Set("updated_at = now()").
			Where("id = ?", pkgRow.ID).
			Returning("*").
			Exec(ctx)
		return err
	})
	if err != nil {
		return npmpackage.Package{}, err
	}
	return pkgRow.toDomain(), nil
}

func (s *Store) DeleteDistTag(ctx context.Context, tenantID, registryID, name, tag string) (npmpackage.Package, error) {
	var pkgRow dbPackage

	err := s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		if err := lockPackage(ctx, tx, tenantID, registryID, name, &pkgRow); err != nil {
			return err
		}
		if _, ok := pkgRow.DistTags[tag]; !ok {
			return npmpackage.ErrNotFound
		}

		_, err := tx.NewUpdate().Model(&pkgRow).
			Set("dist_tags = dist_tags - ?::text", tag).
			Set("rev = rev + 1").
			Set("updated_at = now()").
			Where("id = ?", pkgRow.ID).
			Returning("*").
			Exec(ctx)
		return err
	})
	if err != nil {
		return npmpackage.Package{}, err
	}
	return pkgRow.toDomain(), nil
}

// versionByKey reads the version of package packageID whose canonical key is
// the one of version, in any state. ErrNotFound when it has none, or when
// version is not a valid npm version at all.
func versionByKey(ctx context.Context, tx bun.Tx, packageID, version string) (dbVersion, error) {
	var row dbVersion
	key, err := tombstones.CanonicalVersion(registries.NPM, version)
	if err != nil {
		return row, npmpackage.ErrNotFound
	}
	err = tx.NewSelect().Model(&row).
		Where("package_id = ?", packageID).
		Where("version_key = ?", key).
		Scan(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return row, npmpackage.ErrNotFound
	}
	return row, err
}

// versionStrings lists the ready versions of the package, as published.
func versionStrings(ctx context.Context, tx bun.Tx, packageID string) ([]string, error) {
	ready, err := readyVersions(ctx, tx, packageID)
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(ready))
	for v := range ready {
		out = append(out, v)
	}
	return out, nil
}

// markRemoved turns the ready row removed and writes its removed tombstone,
// in tx.
func markRemoved(ctx context.Context, tx bun.Tx, row *dbVersion, name string, r npmpackage.Removal) error {
	_, err := tx.NewUpdate().Model(row).
		Set("state = ?", npmpackage.StateRemoved).
		Set("removed_at = now()").
		Set("removed_by = ?", r.By).
		Where("id = ?", row.ID).
		Returning("*").
		Exec(ctx)
	if err != nil {
		return err
	}
	_, _, err = tombstonespg.Add(ctx, tx, row.TenantID, row.RegistryID, registries.NPM, name, row.Version, tombstones.KindRemoved, r.Reason, r.By)
	return err
}

func (s *Store) RemoveVersion(ctx context.Context, tenantID, registryID, name, version string, r npmpackage.Removal) (npmpackage.Package, npmpackage.Version, error) {
	var pkgRow dbPackage
	var removed dbVersion
	err := s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		if err := lockPackage(ctx, tx, tenantID, registryID, name, &pkgRow); err != nil {
			return err
		}
		if r.Rev > 0 {
			if err := checkRev(&pkgRow, r.Rev); err != nil {
				return err
			}
		}
		row, err := versionByKey(ctx, tx, pkgRow.ID, version)
		if err != nil {
			return err
		}
		if row.State != npmpackage.StateReady {
			return npmpackage.ErrNotFound
		}
		if err := markRemoved(ctx, tx, &row, name, r); err != nil {
			return err
		}
		removed = row
		remaining, err := versionStrings(ctx, tx, pkgRow.ID)
		if err != nil {
			return err
		}
		tags, err := npmpackage.TagsAfterRemoval(pkgRow.DistTags, map[string]bool{row.Version: true}, remaining, r.DistTags)
		if err != nil {
			return err
		}
		return saveDistTags(ctx, tx, &pkgRow, tags, true)
	})
	if err != nil {
		return npmpackage.Package{}, npmpackage.Version{}, err
	}
	return pkgRow.toDomain(), removed.toDomain(), nil
}

func (s *Store) RemovePackage(ctx context.Context, tenantID, registryID, name string, r npmpackage.Removal) (npmpackage.Package, []npmpackage.Version, error) {
	var pkgRow dbPackage
	var out []npmpackage.Version
	err := s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		out = nil
		if err := lockPackage(ctx, tx, tenantID, registryID, name, &pkgRow); err != nil {
			return err
		}
		if r.Rev > 0 {
			if err := checkRev(&pkgRow, r.Rev); err != nil {
				return err
			}
		}
		var rows []dbVersion
		if err := tx.NewSelect().Model(&rows).
			Where("package_id = ?", pkgRow.ID).
			Where("state = ?", npmpackage.StateReady).
			Order("created_at").Scan(ctx); err != nil {
			return err
		}
		if len(rows) == 0 {
			return npmpackage.ErrNotFound
		}
		for i := range rows {
			if err := markRemoved(ctx, tx, &rows[i], name, r); err != nil {
				return err
			}
			out = append(out, rows[i].toDomain())
		}
		return saveDistTags(ctx, tx, &pkgRow, map[string]string{}, true)
	})
	if err != nil {
		return npmpackage.Package{}, nil, err
	}
	return pkgRow.toDomain(), out, nil
}

func (s *Store) RestoreVersion(ctx context.Context, tenantID, registryID, name, version string, notBefore time.Time) (npmpackage.Package, npmpackage.Version, error) {
	var pkgRow dbPackage
	var restored dbVersion
	err := s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		if err := lockPackage(ctx, tx, tenantID, registryID, name, &pkgRow); err != nil {
			return err
		}
		row, err := versionByKey(ctx, tx, pkgRow.ID, version)
		if err != nil {
			return err
		}
		switch row.State {
		case npmpackage.StateRemoved:
		case npmpackage.StatePurged:
			return npmpackage.ErrPurged
		default:
			return npmpackage.ErrNotRemoved
		}
		if row.RemovedAt == nil || !row.RemovedAt.After(notBefore) {
			return npmpackage.ErrRetentionEnded
		}
		if _, err := tx.NewUpdate().Model(&row).
			Set("state = ?", npmpackage.StateReady).
			Set("removed_at = NULL").
			Set("removed_by = ''").
			Where("id = ?", row.ID).
			Returning("*").
			Exec(ctx); err != nil {
			return err
		}
		row.RemovedAt = nil
		restored = row
		if _, err := tombstonespg.ClearRemoved(ctx, tx, tenantID, registryID, registries.NPM, name, row.Version); err != nil {
			return err
		}

		ready, err := versionStrings(ctx, tx, pkgRow.ID)
		if err != nil {
			return err
		}
		tags := maps.Clone(pkgRow.DistTags)
		if tags == nil {
			tags = map[string]string{}
		}
		if npmpackage.LatestVersion(ready) == row.Version && (npmpackage.IsStable(row.Version) || tags["latest"] == "") {
			tags["latest"] = row.Version
		}
		return saveDistTags(ctx, tx, &pkgRow, tags, true)
	})
	if err != nil {
		return npmpackage.Package{}, npmpackage.Version{}, err
	}
	return pkgRow.toDomain(), restored.toDomain(), nil
}

// markPurged turns the removed row purged and upgrades its tombstone, in tx.
func markPurged(ctx context.Context, tx bun.Tx, row *dbVersion, name, by string) error {
	_, err := tx.NewUpdate().Model(row).
		Set("state = ?", npmpackage.StatePurged).
		Where("id = ?", row.ID).
		Returning("*").
		Exec(ctx)
	if err != nil {
		return err
	}
	_, _, err = tombstonespg.Add(ctx, tx, row.TenantID, row.RegistryID, registries.NPM, name, row.Version, tombstones.KindPurged, "purged", by)
	return err
}

func (s *Store) PurgeVersion(ctx context.Context, tenantID, registryID, name, version, by string) (npmpackage.Version, error) {
	var purged dbVersion
	err := s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		var pkgRow dbPackage
		if err := lockPackage(ctx, tx, tenantID, registryID, name, &pkgRow); err != nil {
			return err
		}
		row, err := versionByKey(ctx, tx, pkgRow.ID, version)
		if err != nil {
			return err
		}
		switch row.State {
		case npmpackage.StatePurged:
		case npmpackage.StateRemoved:
			if err := markPurged(ctx, tx, &row, name, by); err != nil {
				return err
			}
		default:
			return npmpackage.ErrNotRemoved
		}
		purged = row
		return nil
	})
	if err != nil {
		return npmpackage.Version{}, err
	}
	return purged.toDomain(), nil
}

func (s *Store) PurgePackage(ctx context.Context, tenantID, registryID, name, by string) ([]npmpackage.Version, error) {
	var out []npmpackage.Version
	err := s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		out = nil
		var pkgRow dbPackage
		if err := lockPackage(ctx, tx, tenantID, registryID, name, &pkgRow); err != nil {
			return err
		}
		var rows []dbVersion
		if err := tx.NewSelect().Model(&rows).
			Where("package_id = ?", pkgRow.ID).
			Order("created_at").Scan(ctx); err != nil {
			return err
		}
		for _, row := range rows {
			if row.State == npmpackage.StateReady || row.State == npmpackage.StatePending {
				return npmpackage.ErrNotRemoved
			}
		}
		if len(rows) == 0 {
			return npmpackage.ErrNotFound
		}
		for i := range rows {
			if rows[i].State == npmpackage.StateRemoved {
				if err := markPurged(ctx, tx, &rows[i], name, by); err != nil {
					return err
				}
			}
			out = append(out, rows[i].toDomain())
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

func (s *Store) ListStalePending(ctx context.Context, cutoff time.Time, limit int) ([]npmpackage.PendingClaim, error) {
	var rows []struct {
		ID         string    `bun:"id"`
		TenantID   string    `bun:"tenant_id"`
		RegistryID string    `bun:"registry_id"`
		Name       string    `bun:"name"`
		Version    string    `bun:"version"`
		Since      time.Time `bun:"pending_since"`
	}
	err := s.db.NewRaw(`SELECT v.id, v.tenant_id, v.registry_id, p.name, v.version, v.pending_since
		FROM npm_package_versions v JOIN npm_packages p ON p.id = v.package_id
		WHERE v.state = 'pending' AND v.pending_since < ?
		ORDER BY v.pending_since LIMIT ?`, cutoff, limit).Scan(ctx, &rows)
	if err != nil {
		return nil, err
	}
	out := make([]npmpackage.PendingClaim, len(rows))
	for i, r := range rows {
		out[i] = npmpackage.PendingClaim{ID: r.ID, TenantID: r.TenantID, RegistryID: r.RegistryID, Name: r.Name, Version: r.Version, Since: r.Since}
	}
	return out, nil
}

func (s *Store) ReapPending(ctx context.Context, claim npmpackage.PendingClaim, cutoff time.Time, deleteBlob func(ctx context.Context) error) (bool, error) {
	var packageID string
	err := s.db.NewSelect().Model((*dbVersion)(nil)).Column("package_id").
		Where("id = ?", claim.ID).Where("tenant_id = ?", claim.TenantID).Scan(ctx, &packageID)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	reaped := false
	err = s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		reaped = false
		// The package is locked first, like every other write.
		var pkgRow dbPackage
		if err := tx.NewSelect().Model(&pkgRow).Where("id = ?", packageID).For("UPDATE").Scan(ctx); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return nil
			}
			return err
		}
		var row dbVersion
		err := tx.NewSelect().Model(&row).
			Where("id = ?", claim.ID).
			Where("state = ?", npmpackage.StatePending).
			Where("pending_since < ?", cutoff).
			For("UPDATE").
			Scan(ctx)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		// Nothing can have written this key but the claim's own publish:
		// the claim holds the unique key of the version, and the tarball
		// path is derived from that version, so another version's tarball
		// is never at it.
		if err := deleteBlob(ctx); err != nil {
			return err
		}
		reaped = true
		return deleteClaim(ctx, tx, packageID, row.ID)
	})
	if err != nil {
		return false, err
	}
	return reaped, nil
}

func (s *Store) DeleteRegistryRows(ctx context.Context, tenantID, registryID string) (int, error) {
	res, err := s.db.NewDelete().Model((*dbPackage)(nil)).
		Where("tenant_id = ?", tenantID).
		Where("registry_id = ?", registryID).
		Exec(ctx)
	if err != nil {
		return 0, err
	}
	n, err := res.RowsAffected()
	return int(n), err
}

// AllVersionsPurged implements npmpackage.Store.
func (s *Store) AllVersionsPurged(ctx context.Context, tenantID, name string) (bool, error) {
	var left bool
	err := s.db.NewRaw(`SELECT EXISTS (
			SELECT 1 FROM npm_package_versions v
			JOIN npm_packages p ON p.id = v.package_id
			WHERE p.tenant_id = ? AND p.name = ? AND v.state <> 'purged')`, tenantID, name).Scan(ctx, &left)
	return !left, err
}

// likeFromGlob turns a glob ("*" any run of characters) into a LIKE pattern
// matching the same names, escaping LIKE's own wildcards.
func likeFromGlob(glob string) string {
	var b strings.Builder
	for _, r := range glob {
		switch r {
		case '*':
			b.WriteByte('%')
		case '%', '_', '\\':
			b.WriteByte('\\')
			b.WriteRune(r)
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// zeroUUID stands in for "no registry to exclude".
const zeroUUID = "00000000-0000-0000-0000-000000000000"

// FindHostedName implements npmpackage.Store.
func (s *Store) FindHostedName(ctx context.Context, tenantID string, globs []string, excludeRegistryID string) (reservations.HostedName, bool, error) {
	if len(globs) == 0 {
		return reservations.HostedName{}, false, nil
	}
	if excludeRegistryID == "" {
		excludeRegistryID = zeroUUID
	}
	patterns := make([]string, len(globs))
	for i, g := range globs {
		patterns[i] = likeFromGlob(g)
	}
	var found reservations.HostedName
	err := s.db.NewRaw(`SELECT p.tenant_id, p.registry_id, p.name FROM npm_packages p
			JOIN tenants t ON t.id = p.tenant_id
			WHERE t.organization_id = (SELECT organization_id FROM tenants WHERE id = ?)
			AND p.registry_id <> ? AND p.name LIKE ANY (?)
			AND EXISTS (SELECT 1 FROM npm_package_versions v WHERE v.package_id = p.id AND v.state <> 'purged')
			ORDER BY p.created_at LIMIT 1`, tenantID, excludeRegistryID, pgdialect.Array(patterns)).
		Scan(ctx, &found.TenantID, &found.RegistryID, &found.Name)
	if errors.Is(err, sql.ErrNoRows) {
		return reservations.HostedName{}, false, nil
	}
	if err != nil {
		return reservations.HostedName{}, false, err
	}
	return found, true, nil
}

func rowsAffectedOrNotFound(res sql.Result) error {
	return rowsAffectedOr(res, npmpackage.ErrNotFound)
}

func rowsAffectedOr(res sql.Result, none error) error {
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return none
	}
	return nil
}

var _ npmpackage.Store = (*Store)(nil)
