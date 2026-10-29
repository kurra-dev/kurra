// Package postgres is the PostgreSQL implementation of
// rubygemspackage.Store, built on bun.
package postgres

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"time"

	"github.com/uptrace/bun"

	"github.com/kurra-dev/kurra/internal/ecosystem"
	hosteddocpg "github.com/kurra-dev/kurra/internal/hosteddoc/postgres"
	"github.com/kurra-dev/kurra/internal/rubygemspackage"
	tombstonespg "github.com/kurra-dev/kurra/internal/tombstones/postgres"
)

type dbPackage struct {
	bun.BaseModel `bun:"table:rubygems_packages,alias:p"`

	ID         string    `bun:"id,pk,type:uuid,default:gen_random_uuid()"`
	TenantID   string    `bun:"tenant_id,notnull"`
	RegistryID string    `bun:"registry_id,notnull"`
	Name       string    `bun:"name,notnull"`
	NameKey    string    `bun:"name_key,notnull"`
	CreatedAt  time.Time `bun:"created_at,notnull,default:now()"`
	UpdatedAt  time.Time `bun:"updated_at,notnull,default:now()"`
}

func (p dbPackage) toDomain() rubygemspackage.Package {
	return rubygemspackage.Package{
		ID: p.ID, TenantID: p.TenantID, RegistryID: p.RegistryID, Name: p.Name,
		CreatedAt: p.CreatedAt, UpdatedAt: p.UpdatedAt,
	}
}

type dbVersion struct {
	bun.BaseModel `bun:"table:rubygems_package_versions,alias:v"`

	ID            string                       `bun:"id,pk,type:uuid,default:gen_random_uuid()"`
	TenantID      string                       `bun:"tenant_id,notnull"`
	RegistryID    string                       `bun:"registry_id,notnull"`
	PackageID     string                       `bun:"package_id,notnull"`
	Version       string                       `bun:"version,notnull"`
	Platform      string                       `bun:"platform,notnull"`
	Filename      string                       `bun:"filename,notnull"`
	VersionKey    string                       `bun:"version_key,notnull"`
	Dependencies  []rubygemspackage.Dependency `bun:"dependencies,type:jsonb,notnull"`
	RubyVersion   string                       `bun:"ruby_version,notnull"`
	ContentDigest string                       `bun:"content_digest,notnull"`
	SizeBytes     int64                        `bun:"size_bytes,notnull"`
	PublishedBy   string                       `bun:"published_by,notnull"`
	State         string                       `bun:"state,notnull,default:'ready'"`
	PendingSince  *time.Time                   `bun:"pending_since"`
	RemovedAt     *time.Time                   `bun:"removed_at"`
	RemovedBy     string                       `bun:"removed_by,notnull"`
	CreatedAt     time.Time                    `bun:"created_at,notnull,default:now()"`
}

func (v dbVersion) toDomain() rubygemspackage.Version {
	return rubygemspackage.Version{
		ID:            v.ID,
		Version:       v.Version,
		Platform:      v.Platform,
		VersionKey:    v.VersionKey,
		Dependencies:  v.Dependencies,
		RubyVersion:   v.RubyVersion,
		ContentDigest: v.ContentDigest,
		SizeBytes:     v.SizeBytes,
		PublishedBy:   v.PublishedBy,
		State:         v.State,
		PendingSince:  v.PendingSince,
		RemovedAt:     v.RemovedAt,
		RemovedBy:     v.RemovedBy,
		CreatedAt:     v.CreatedAt,
	}
}

// Store implements rubygemspackage.Store against a *bun.DB opened with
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
		Where("name_key = ?", rubygemspackage.NameKey(name)).
		Scan(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, rubygemspackage.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return row, nil
}

// lockPackage selects the gem row for update inside tx, so writes to one gem
// serialize.
func lockPackage(ctx context.Context, tx bun.Tx, tenantID, registryID, name string, row *dbPackage) error {
	err := tx.NewSelect().Model(row).
		Where("tenant_id = ?", tenantID).
		Where("registry_id = ?", registryID).
		Where("name_key = ?", rubygemspackage.NameKey(name)).
		For("UPDATE").
		Scan(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return rubygemspackage.ErrNotFound
	}
	return err
}

// listedStates are the states the compact index shows: ready versions, and
// removed ones as "-" entries.
var listedStates = []string{rubygemspackage.StateReady, rubygemspackage.StateRemoved, rubygemspackage.StatePurged}

func (s *Store) ListVersions(ctx context.Context, tenantID, registryID, name string) (rubygemspackage.Package, []rubygemspackage.Version, error) {
	pkg, err := s.getPackageRow(ctx, tenantID, registryID, name)
	if err != nil {
		return rubygemspackage.Package{}, nil, err
	}
	var rows []dbVersion
	if err := s.db.NewSelect().Model(&rows).
		Where("package_id = ?", pkg.ID).
		Where("state IN (?)", bun.List(listedStates)).
		Order("created_at", "id").Scan(ctx); err != nil {
		return rubygemspackage.Package{}, nil, err
	}
	if len(rows) == 0 {
		return rubygemspackage.Package{}, nil, rubygemspackage.ErrNotFound
	}
	out := make([]rubygemspackage.Version, len(rows))
	for i, r := range rows {
		out[i] = r.toDomain()
	}
	return pkg.toDomain(), out, nil
}

type joinedRow struct {
	Name string `bun:"name"`
	dbVersion
}

func (s *Store) ListAllVersions(ctx context.Context, tenantID, registryID string) ([]rubygemspackage.NamedVersion, error) {
	var rows []joinedRow
	err := s.db.NewSelect().
		TableExpr("rubygems_package_versions AS v").
		ColumnExpr("p.name AS name, v.*").
		Join("JOIN rubygems_packages AS p ON p.id = v.package_id").
		Where("p.tenant_id = ?", tenantID).
		Where("p.registry_id = ?", registryID).
		Where("v.state IN (?)", bun.List(listedStates)).
		OrderExpr("p.name_key, v.created_at, v.id").
		Scan(ctx, &rows)
	if err != nil {
		return nil, err
	}
	out := make([]rubygemspackage.NamedVersion, len(rows))
	for i, r := range rows {
		out[i] = rubygemspackage.NamedVersion{Name: r.Name, Version: r.toDomain()}
	}
	return out, nil
}

// indexRow is what the compact index shows of a version.
type indexRow struct {
	Name          string                       `bun:"name"`
	Version       string                       `bun:"version"`
	Platform      string                       `bun:"platform"`
	Dependencies  []rubygemspackage.Dependency `bun:"dependencies,type:jsonb"`
	RubyVersion   string                       `bun:"ruby_version"`
	ContentDigest string                       `bun:"content_digest"`
	State         string                       `bun:"state"`
	CreatedAt     time.Time                    `bun:"created_at"`
}

func (s *Store) WalkIndex(ctx context.Context, tenantID, registryID string, fn func(rubygemspackage.NamedVersion) error) error {
	rows, err := s.db.QueryContext(ctx, `SELECT p.name, v.version, v.platform, v.dependencies, v.ruby_version, v.content_digest, v.state, v.created_at
		FROM rubygems_package_versions AS v
		JOIN rubygems_packages AS p ON p.id = v.package_id
		WHERE p.tenant_id = ? AND p.registry_id = ? AND v.state IN (?)
		ORDER BY p.name_key, v.created_at, v.id`,
		tenantID, registryID, bun.List(listedStates))
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var r indexRow
		if err := s.db.ScanRow(ctx, rows, &r); err != nil {
			return err
		}
		if err := fn(rubygemspackage.NamedVersion{Name: r.Name, Version: rubygemspackage.Version{
			Version: r.Version, Platform: r.Platform, Dependencies: r.Dependencies, RubyVersion: r.RubyVersion,
			ContentDigest: r.ContentDigest, State: r.State, CreatedAt: r.CreatedAt,
		}}); err != nil {
			return err
		}
	}
	return rows.Err()
}

func (s *Store) Generation(ctx context.Context, tenantID, registryID string) (string, error) {
	return hosteddocpg.Generation(ctx, s.db, tenantID, registryID)
}

func (s *Store) GetByFilename(ctx context.Context, tenantID, registryID, filename string) (rubygemspackage.NamedVersion, error) {
	var row joinedRow
	err := s.db.NewSelect().
		TableExpr("rubygems_package_versions AS v").
		ColumnExpr("p.name AS name, v.*").
		Join("JOIN rubygems_packages AS p ON p.id = v.package_id").
		Where("p.tenant_id = ?", tenantID).
		Where("v.registry_id = ?", registryID).
		// The lower() condition is the unique index's; the exact one keeps the
		// lookup case-sensitive.
		Where("lower(v.filename) = lower(?)", filename).
		Where("v.filename = ?", filename).
		Where("v.state = ?", rubygemspackage.StateReady).
		Limit(1).
		Scan(ctx, &row)
	if errors.Is(err, sql.ErrNoRows) {
		return rubygemspackage.NamedVersion{}, rubygemspackage.ErrNotFound
	}
	if err != nil {
		return rubygemspackage.NamedVersion{}, err
	}
	return rubygemspackage.NamedVersion{Name: row.Name, Version: row.toDomain()}, nil
}

// PublishVersion find-or-creates the gem row, inserts v as a pending claim,
// runs store with no transaction open and turns the claim ready — see
// rubygemspackage.Store.
func (s *Store) PublishVersion(ctx context.Context, tenantID, registryID, name string, v rubygemspackage.Version, store func(ctx context.Context) error) (rubygemspackage.Package, rubygemspackage.Version, error) {
	claim, err := s.claimVersion(ctx, tenantID, registryID, name, v)
	if err != nil {
		return rubygemspackage.Package{}, rubygemspackage.Version{}, err
	}
	if err := store(ctx); err != nil {
		s.abandonClaim(context.WithoutCancel(ctx), claim)
		return rubygemspackage.Package{}, rubygemspackage.Version{}, err
	}

	var pkgRow dbPackage
	var verRow dbVersion
	err = s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		if err := lockPackage(ctx, tx, tenantID, registryID, name, &pkgRow); err != nil {
			if errors.Is(err, rubygemspackage.ErrNotFound) {
				// The reaper took the claim and, with nothing else in it, the gem.
				return rubygemspackage.ErrClaimLost
			}
			return err
		}
		res, err := tx.NewUpdate().Model(&verRow).
			Set("state = ?", rubygemspackage.StateReady).
			Set("pending_since = NULL").
			Where("id = ?", claim.ID).
			Where("state = ?", rubygemspackage.StatePending).
			Returning("*").
			Exec(ctx)
		if err != nil {
			return err
		}
		if n, err := res.RowsAffected(); err != nil {
			return err
		} else if n == 0 {
			return rubygemspackage.ErrClaimLost
		}
		if _, err = tx.NewUpdate().Model(&pkgRow).
			Set("updated_at = now()").
			Where("id = ?", pkgRow.ID).
			Returning("*").
			Exec(ctx); err != nil {
			return err
		}
		return hosteddocpg.Bump(ctx, tx, tenantID, registryID)
	})
	if err != nil {
		return rubygemspackage.Package{}, rubygemspackage.Version{}, err
	}
	return pkgRow.toDomain(), verRow.toDomain(), nil
}

// claimVersion is the first step of PublishVersion: find-or-create the gem row
// and insert v as pending, in one short transaction. ON CONFLICT DO NOTHING
// makes concurrent first pushes wait for each other instead of failing, and a
// conflict on the version insert means another push holds the claim or the
// version exists in some state.
func (s *Store) claimVersion(ctx context.Context, tenantID, registryID, name string, v rubygemspackage.Version) (claim dbVersion, err error) {
	// A failed push deleting its empty gem row can remove the row this claim
	// just found; the gem row is then created again.
	for range 3 {
		claim, err = s.claimOnce(ctx, tenantID, registryID, name, v)
		if !errors.Is(err, rubygemspackage.ErrNotFound) {
			break
		}
	}
	return claim, err
}

func (s *Store) claimOnce(ctx context.Context, tenantID, registryID, name string, v rubygemspackage.Version) (claim dbVersion, err error) {
	err = s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		if err := lockBlobs(ctx, tx, registryID, false); err != nil {
			return err
		}
		newPkg := dbPackage{TenantID: tenantID, RegistryID: registryID, Name: name, NameKey: rubygemspackage.NameKey(name)}
		if _, err := tx.NewInsert().Model(&newPkg).On("CONFLICT (registry_id, name_key) DO NOTHING").Exec(ctx); err != nil {
			return err
		}
		var pkgRow dbPackage
		if err := lockPackage(ctx, tx, tenantID, registryID, name, &pkgRow); err != nil {
			return err
		}
		if pkgRow.Name != name {
			return rubygemspackage.ErrNameTaken
		}
		tombstoned, err := tombstonespg.IsTombstoned(ctx, tx, tenantID, registryID, ecosystem.RubyGems, name, rubygemspackage.TombstoneVersion(v.Version, v.Platform))
		if err != nil {
			return err
		}
		if tombstoned {
			return rubygemspackage.ErrVersionRemoved
		}

		if v.Dependencies == nil {
			v.Dependencies = []rubygemspackage.Dependency{}
		}
		now := time.Now()
		filename := v.Filename(pkgRow.Name)
		claim = dbVersion{
			TenantID:      tenantID,
			RegistryID:    registryID,
			PackageID:     pkgRow.ID,
			Version:       v.Version,
			Platform:      rubygemspackage.NormalizePlatform(v.Platform),
			Filename:      filename,
			VersionKey:    v.VersionKey,
			Dependencies:  v.Dependencies,
			RubyVersion:   v.RubyVersion,
			ContentDigest: v.ContentDigest,
			SizeBytes:     v.SizeBytes,
			PublishedBy:   v.PublishedBy,
			State:         rubygemspackage.StatePending,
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
			Where("version_key = ? OR (version = ? AND platform = ?)", v.VersionKey, v.Version, rubygemspackage.NormalizePlatform(v.Platform)).
			Limit(1).Scan(ctx, &state)
		switch {
		case err != nil && !errors.Is(err, sql.ErrNoRows):
			return err
		case state == rubygemspackage.StatePending:
			return rubygemspackage.ErrVersionPending
		case state == rubygemspackage.StateRemoved, state == rubygemspackage.StatePurged:
			return rubygemspackage.ErrVersionRemoved
		case errors.Is(err, sql.ErrNoRows):
			// No row for this version: the file name is what collided.
			taken, qerr := tx.NewSelect().Model((*dbVersion)(nil)).
				Where("registry_id = ?", registryID).
				Where("lower(filename) = lower(?)", filename).
				Exists(ctx)
			if qerr != nil {
				return qerr
			}
			if taken {
				return rubygemspackage.ErrFilenameTaken
			}
		}
		return rubygemspackage.ErrVersionExists
	})
	return claim, err
}

// abandonClaim deletes the pending row of a push whose .gem could not be
// written, and the gem row too when it has no other version, so a failed first
// push does not leave the name owned.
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
		slog.WarnContext(ctx, "rubygems push: abandon claim failed", "version_id", claim.ID, "err", err)
	}
}

// deleteClaim deletes a pending version row, and its gem row when nothing else
// is left in it. The caller holds the gem lock.
func deleteClaim(ctx context.Context, tx bun.Tx, claim dbVersion) error {
	if _, err := tx.NewDelete().Model((*dbVersion)(nil)).
		Where("id = ?", claim.ID).Where("state = ?", rubygemspackage.StatePending).Exec(ctx); err != nil {
		return err
	}
	_, err := tx.NewDelete().Model((*dbPackage)(nil)).
		Where("id = ?", claim.PackageID).
		Where("NOT EXISTS (SELECT 1 FROM rubygems_package_versions WHERE package_id = ?)", claim.PackageID).
		Exec(ctx)
	return err
}

// DeleteRegistryRows leaves the generation alone: a purged registry serves
// nothing again.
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

var _ rubygemspackage.Store = (*Store)(nil)
