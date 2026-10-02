// Package postgres is the PostgreSQL implementation of npmpackage.Store,
// built on bun (github.com/uptrace/bun).
package postgres

import (
	"context"
	"database/sql"
	"errors"
	"maps"
	"time"

	"github.com/uptrace/bun"
	"github.com/uptrace/bun/driver/pgdriver"

	"github.com/kurra-dev/kurra/internal/npmpackage"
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
	var pkgRow dbPackage
	var verRow dbVersion

	err := s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		newPkg := dbPackage{TenantID: tenantID, RegistryID: registryID, Name: name, DistTags: map[string]string{}}
		res, err := tx.NewInsert().Model(&newPkg).On("CONFLICT (registry_id, name) DO NOTHING").Exec(ctx)
		if err != nil {
			return err
		}
		created, err := res.RowsAffected()
		if err != nil {
			return err
		}
		if err := lockPackage(ctx, tx, tenantID, registryID, name, &pkgRow); err != nil {
			return err
		}

		verRow = dbVersion{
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
			State:         npmpackage.StateReady,
		}
		if _, err := tx.NewInsert().Model(&verRow).Returning("*").Exec(ctx); err != nil {
			if isUniqueViolation(err) {
				return npmpackage.ErrVersionExists
			}
			return err
		}
		// The dist-tags and the revision change in the version's own
		// transaction, so a failure leaves no version behind. They are
		// checked before the blob is written so a bad tag leaves no orphan.
		tags := maps.Clone(pkgRow.DistTags)
		if tags == nil {
			tags = map[string]string{}
		}
		var ready map[string]bool
		for tag, target := range distTags {
			if target != v.Version {
				if ready == nil {
					if ready, err = readyVersions(ctx, tx, pkgRow.ID); err != nil {
						return err
					}
				}
				if !ready[target] {
					return npmpackage.ErrInvalidDistTag
				}
			}
			tags[tag] = target
		}
		if err := store(ctx); err != nil {
			return err
		}
		// A new package row starts at rev 1; every later write bumps it.
		return saveDistTags(ctx, tx, &pkgRow, tags, created == 0)
	})
	if err != nil {
		return npmpackage.Package{}, npmpackage.Version{}, err
	}
	return pkgRow.toDomain(), verRow.toDomain(), nil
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

// UnpublishVersion removes one version; if it was the package's last
// remaining one, the package row goes too — matching real npm's own
// "unpublishing the last version unpublishes the package" behavior.
func (s *Store) UnpublishVersion(ctx context.Context, tenantID, registryID, name, version string, rev int64, distTags map[string]string) (npmpackage.Package, error) {
	var pkgRow dbPackage
	err := s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		if err := lockPackage(ctx, tx, tenantID, registryID, name, &pkgRow); err != nil {
			return err
		}
		if err := checkRev(&pkgRow, rev); err != nil {
			return err
		}

		res, err := tx.NewDelete().Model((*dbVersion)(nil)).
			Where("package_id = ?", pkgRow.ID).
			Where("version = ?", version).
			Exec(ctx)
		if err != nil {
			return err
		}
		if err := rowsAffectedOrNotFound(res); err != nil {
			return err
		}

		remaining, err := readyVersions(ctx, tx, pkgRow.ID)
		if err != nil {
			return err
		}
		if len(remaining) == 0 {
			_, err = tx.NewDelete().Model((*dbPackage)(nil)).Where("id = ?", pkgRow.ID).Exec(ctx)
			return err
		}

		tags := distTags
		if tags == nil {
			tags = make(map[string]string, len(pkgRow.DistTags))
			for tag, target := range pkgRow.DistTags {
				if target != version {
					tags[tag] = target
				}
			}
		}
		for _, target := range tags {
			if !remaining[target] {
				return npmpackage.ErrInvalidDistTag
			}
		}
		return saveDistTags(ctx, tx, &pkgRow, tags, true)
	})
	if err != nil {
		return npmpackage.Package{}, err
	}
	return pkgRow.toDomain(), nil
}

func (s *Store) UnpublishPackage(ctx context.Context, tenantID, registryID, name string, rev int64) error {
	return s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		var pkgRow dbPackage
		if err := lockPackage(ctx, tx, tenantID, registryID, name, &pkgRow); err != nil {
			return err
		}
		if err := checkRev(&pkgRow, rev); err != nil {
			return err
		}
		_, err := tx.NewDelete().Model((*dbPackage)(nil)).Where("id = ?", pkgRow.ID).Exec(ctx)
		return err
	})
}

func rowsAffectedOrNotFound(res sql.Result) error {
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return npmpackage.ErrNotFound
	}
	return nil
}

// isUniqueViolation reports whether err is a Postgres unique-violation
// (SQLSTATE 23505).
func isUniqueViolation(err error) bool {
	var pgErr pgdriver.Error
	return errors.As(err, &pgErr) && pgErr.Field('C') == "23505"
}

var _ npmpackage.Store = (*Store)(nil)
