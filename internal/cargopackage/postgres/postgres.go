// Package postgres is the PostgreSQL implementation of cargopackage.Store,
// built on bun (github.com/uptrace/bun).
package postgres

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"time"

	"github.com/uptrace/bun"

	"github.com/kurra-dev/kurra/internal/cargopackage"
	"github.com/kurra-dev/kurra/internal/registries"
	tombstonespg "github.com/kurra-dev/kurra/internal/tombstones/postgres"
)

type dbPackage struct {
	bun.BaseModel `bun:"table:cargo_packages,alias:p"`

	ID         string    `bun:"id,pk,type:uuid,default:gen_random_uuid()"`
	TenantID   string    `bun:"tenant_id,notnull"`
	RegistryID string    `bun:"registry_id,notnull"`
	Name       string    `bun:"name,notnull"`
	NameKey    string    `bun:"name_key,notnull"`
	Revision   int64     `bun:"revision,notnull,default:1"`
	CreatedAt  time.Time `bun:"created_at,notnull,default:now()"`
	UpdatedAt  time.Time `bun:"updated_at,notnull,default:now()"`
}

func (p dbPackage) toDomain() cargopackage.Package {
	return cargopackage.Package{
		ID: p.ID, TenantID: p.TenantID, RegistryID: p.RegistryID, Name: p.Name,
		Revision: p.Revision, CreatedAt: p.CreatedAt, UpdatedAt: p.UpdatedAt,
	}
}

type dbVersion struct {
	bun.BaseModel `bun:"table:cargo_package_versions,alias:v"`

	ID            string         `bun:"id,pk,type:uuid,default:gen_random_uuid()"`
	TenantID      string         `bun:"tenant_id,notnull"`
	RegistryID    string         `bun:"registry_id,notnull"`
	PackageID     string         `bun:"package_id,notnull"`
	Version       string         `bun:"version,notnull"`
	VersionKey    string         `bun:"version_key,notnull"`
	Metadata      map[string]any `bun:"metadata,type:jsonb"`
	ContentDigest string         `bun:"content_digest,notnull"`
	SizeBytes     int64          `bun:"size_bytes,notnull"`
	Yanked        bool           `bun:"yanked,notnull"`
	PublishedBy   string         `bun:"published_by,notnull"`
	State         string         `bun:"state,notnull,default:'ready'"`
	PendingSince  *time.Time     `bun:"pending_since"`
	RemovedAt     *time.Time     `bun:"removed_at"`
	RemovedBy     string         `bun:"removed_by,notnull"`
	CreatedAt     time.Time      `bun:"created_at,notnull,default:now()"`
	PublishedAt   time.Time      `bun:"published_at,notnull,default:now()"`
}

func (v dbVersion) toDomain() cargopackage.Version {
	return cargopackage.Version{
		ID:            v.ID,
		Version:       v.Version,
		VersionKey:    v.VersionKey,
		Metadata:      v.Metadata,
		ContentDigest: v.ContentDigest,
		SizeBytes:     v.SizeBytes,
		Yanked:        v.Yanked,
		PublishedBy:   v.PublishedBy,
		State:         v.State,
		PendingSince:  v.PendingSince,
		RemovedAt:     v.RemovedAt,
		RemovedBy:     v.RemovedBy,
		CreatedAt:     v.CreatedAt,
		PublishedAt:   v.PublishedAt,
	}
}

// Store implements cargopackage.Store against a *bun.DB opened with
// internal/db.Connect, after internal/db.Migrate has applied the schema.
type Store struct {
	db *bun.DB
}

// New wraps an already-connected, already-migrated database.
func New(database *bun.DB) *Store {
	return &Store{db: database}
}

func (s *Store) getPackageRow(ctx context.Context, tenantID, registryID, name string) (*dbPackage, error) {
	row := new(dbPackage)
	err := s.db.NewSelect().Model(row).
		Where("tenant_id = ?", tenantID).
		Where("registry_id = ?", registryID).
		Where("name_key = ?", cargopackage.NameKey(name)).
		Scan(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, cargopackage.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return row, nil
}

func (s *Store) GetPackage(ctx context.Context, tenantID, registryID, name string) (cargopackage.Package, error) {
	row, err := s.getPackageRow(ctx, tenantID, registryID, name)
	if err != nil {
		return cargopackage.Package{}, err
	}
	return row.toDomain(), nil
}

// lockPackage selects the crate row for update inside tx, so writes to one
// crate serialize.
func lockPackage(ctx context.Context, tx bun.Tx, tenantID, registryID, name string, row *dbPackage) error {
	err := tx.NewSelect().Model(row).
		Where("tenant_id = ?", tenantID).
		Where("registry_id = ?", registryID).
		Where("name_key = ?", cargopackage.NameKey(name)).
		For("UPDATE").
		Scan(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return cargopackage.ErrNotFound
	}
	return err
}

// PublishVersion find-or-creates the crate row, inserts v as a pending claim,
// runs store with no transaction open and turns the claim ready — see
// cargopackage.Store.
func (s *Store) PublishVersion(ctx context.Context, tenantID, registryID, name string, v cargopackage.Version, store func(ctx context.Context) error) (cargopackage.Package, cargopackage.Version, error) {
	claim, err := s.claimVersion(ctx, tenantID, registryID, name, v)
	if err != nil {
		return cargopackage.Package{}, cargopackage.Version{}, err
	}
	if err := store(ctx); err != nil {
		s.abandonClaim(context.WithoutCancel(ctx), claim)
		return cargopackage.Package{}, cargopackage.Version{}, err
	}

	var pkgRow dbPackage
	var verRow dbVersion
	err = s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		if err := lockPackage(ctx, tx, tenantID, registryID, name, &pkgRow); err != nil {
			if errors.Is(err, cargopackage.ErrNotFound) {
				// The reaper took the claim and, with nothing else in it, the crate.
				return cargopackage.ErrClaimLost
			}
			return err
		}
		res, err := tx.NewUpdate().Model(&verRow).
			Set("state = ?", cargopackage.StateReady).
			Set("pending_since = NULL").
			Set("published_at = now()").
			Where("id = ?", claim.ID).
			Where("state = ?", cargopackage.StatePending).
			Returning("*").
			Exec(ctx)
		if err != nil {
			return err
		}
		if n, err := res.RowsAffected(); err != nil {
			return err
		} else if n == 0 {
			return cargopackage.ErrClaimLost
		}
		_, err = tx.NewUpdate().Model(&pkgRow).
			Set("updated_at = now()").
			Set("revision = revision + 1").
			Where("id = ?", pkgRow.ID).
			Returning("*").
			Exec(ctx)
		return err
	})
	if err != nil {
		return cargopackage.Package{}, cargopackage.Version{}, err
	}
	return pkgRow.toDomain(), verRow.toDomain(), nil
}

// claimVersion is the first step of PublishVersion: find-or-create the crate
// row and insert v as pending, in one short transaction. ON CONFLICT DO
// NOTHING makes concurrent first publishes wait for each other instead of
// failing, and a conflict on the version insert means another publish holds
// the claim or the version exists in some state.
func (s *Store) claimVersion(ctx context.Context, tenantID, registryID, name string, v cargopackage.Version) (claim dbVersion, err error) {
	err = s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		if err := lockBlobs(ctx, tx, registryID, false); err != nil {
			return err
		}
		newPkg := dbPackage{TenantID: tenantID, RegistryID: registryID, Name: name, NameKey: cargopackage.NameKey(name)}
		if _, err := tx.NewInsert().Model(&newPkg).On("CONFLICT (registry_id, name_key) DO NOTHING").Exec(ctx); err != nil {
			return err
		}
		var pkgRow dbPackage
		if err := lockPackage(ctx, tx, tenantID, registryID, name, &pkgRow); err != nil {
			return err
		}
		tombstoned, err := tombstonespg.IsTombstoned(ctx, tx, tenantID, registryID, registries.Cargo, name, v.Version)
		if err != nil {
			return err
		}
		if tombstoned {
			return cargopackage.ErrVersionRemoved
		}

		if v.Metadata == nil {
			v.Metadata = map[string]any{}
		}
		now := time.Now()
		claim = dbVersion{
			TenantID:      tenantID,
			RegistryID:    registryID,
			PackageID:     pkgRow.ID,
			Version:       v.Version,
			VersionKey:    v.VersionKey,
			Metadata:      v.Metadata,
			ContentDigest: v.ContentDigest,
			SizeBytes:     v.SizeBytes,
			PublishedBy:   v.PublishedBy,
			State:         cargopackage.StatePending,
			PendingSince:  &now,
		}
		inserted, err := tx.NewInsert().Model(&claim).On("CONFLICT DO NOTHING").Returning("*").Exec(ctx)
		if err != nil {
			return err
		}
		n, err := inserted.RowsAffected()
		if err != nil {
			return err
		}
		if n > 0 {
			return nil
		}
		var state string
		err = tx.NewSelect().Model((*dbVersion)(nil)).Column("state").
			Where("package_id = ?", pkgRow.ID).
			Where("version_key = ? OR version = ?", v.VersionKey, v.Version).
			Limit(1).Scan(ctx, &state)
		switch {
		case err != nil && !errors.Is(err, sql.ErrNoRows):
			return err
		case state == cargopackage.StatePending:
			return cargopackage.ErrVersionPending
		case state == cargopackage.StateRemoved, state == cargopackage.StatePurged:
			return cargopackage.ErrVersionRemoved
		}
		return cargopackage.ErrVersionExists
	})
	return claim, err
}

// abandonClaim deletes the pending row of a publish whose .crate could not be
// written, and the crate row too when it has no other version, so a failed
// first publish does not leave the name owned.
func (s *Store) abandonClaim(ctx context.Context, claim dbVersion) {
	err := s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		var pkgRow dbPackage
		err := tx.NewSelect().Model(&pkgRow).Where("id = ?", claim.PackageID).For("UPDATE").Scan(ctx)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		return deleteClaim(ctx, tx, claim)
	})
	if err != nil {
		slog.WarnContext(ctx, "cargo publish: abandon claim failed", "version_id", claim.ID, "err", err)
	}
}

// deleteClaim deletes a pending version row, and its crate row when nothing
// else is left in it. The caller holds the crate lock.
func deleteClaim(ctx context.Context, tx bun.Tx, claim dbVersion) error {
	if _, err := tx.NewDelete().Model((*dbVersion)(nil)).
		Where("id = ?", claim.ID).Where("state = ?", cargopackage.StatePending).Exec(ctx); err != nil {
		return err
	}
	_, err := tx.NewDelete().Model((*dbPackage)(nil)).
		Where("id = ?", claim.PackageID).
		Where("NOT EXISTS (SELECT 1 FROM cargo_package_versions WHERE package_id = ?)", claim.PackageID).
		Exec(ctx)
	return err
}

func (s *Store) GetVersion(ctx context.Context, tenantID, registryID, name, version string) (cargopackage.Version, error) {
	pkg, err := s.getPackageRow(ctx, tenantID, registryID, name)
	if err != nil {
		return cargopackage.Version{}, err
	}
	row := new(dbVersion)
	err = s.db.NewSelect().Model(row).
		Where("package_id = ?", pkg.ID).
		Where("version = ?", version).
		Where("state <> ?", cargopackage.StatePending).
		Scan(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return cargopackage.Version{}, cargopackage.ErrNotFound
	}
	if err != nil {
		return cargopackage.Version{}, err
	}
	if v := row.toDomain(); v.IsGone() {
		return cargopackage.Version{}, cargopackage.ErrRemoved
	}
	return row.toDomain(), nil
}

func (s *Store) ListVersions(ctx context.Context, tenantID, registryID, name string) (cargopackage.Package, []cargopackage.Version, error) {
	pkg, err := s.getPackageRow(ctx, tenantID, registryID, name)
	if err != nil {
		return cargopackage.Package{}, nil, err
	}
	var rows []dbVersion
	if err := s.db.NewSelect().Model(&rows).
		Where("package_id = ?", pkg.ID).
		Where("state <> ?", cargopackage.StatePending).
		Order("published_at", "id").Scan(ctx); err != nil {
		return cargopackage.Package{}, nil, err
	}
	if len(rows) == 0 {
		return cargopackage.Package{}, nil, cargopackage.ErrNotFound
	}
	out := make([]cargopackage.Version, len(rows))
	for i, r := range rows {
		out[i] = r.toDomain()
	}
	return pkg.toDomain(), out, nil
}

func (s *Store) SetYanked(ctx context.Context, tenantID, registryID, name, version string, yanked bool) (cargopackage.Version, bool, error) {
	var out dbVersion
	changed := false
	err := s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		var pkg dbPackage
		if err := lockPackage(ctx, tx, tenantID, registryID, name, &pkg); err != nil {
			return err
		}
		err := tx.NewSelect().Model(&out).
			Where("package_id = ?", pkg.ID).
			Where("version = ?", version).
			Where("state <> ?", cargopackage.StatePending).
			Scan(ctx)
		if errors.Is(err, sql.ErrNoRows) {
			return cargopackage.ErrNotFound
		}
		if err != nil {
			return err
		}
		if out.toDomain().IsGone() {
			return cargopackage.ErrRemoved
		}
		if out.Yanked == yanked {
			return nil
		}
		if _, err := tx.NewUpdate().Model(&out).
			Set("yanked = ?", yanked).
			Where("id = ?", out.ID).
			Returning("*").
			Exec(ctx); err != nil {
			return err
		}
		changed = true
		_, err = tx.NewUpdate().Model(&pkg).
			Set("updated_at = now()").
			Set("revision = revision + 1").
			Where("id = ?", pkg.ID).
			Exec(ctx)
		return err
	})
	if err != nil {
		return cargopackage.Version{}, false, err
	}
	return out.toDomain(), changed, nil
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

var _ cargopackage.Store = (*Store)(nil)
