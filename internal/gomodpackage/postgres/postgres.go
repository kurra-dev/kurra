// Package postgres is the PostgreSQL implementation of gomodpackage.Store,
// built on bun (github.com/uptrace/bun).
package postgres

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"time"

	"github.com/uptrace/bun"
	"golang.org/x/mod/module"

	"github.com/kurra-dev/kurra/internal/gomodpackage"
	"github.com/kurra-dev/kurra/internal/registries"
	tombstonespg "github.com/kurra-dev/kurra/internal/tombstones/postgres"
)

type dbPackage struct {
	bun.BaseModel `bun:"table:go_modules,alias:p"`

	ID            string    `bun:"id,pk,type:uuid,default:gen_random_uuid()"`
	TenantID      string    `bun:"tenant_id,notnull"`
	RegistryID    string    `bun:"registry_id,notnull"`
	EscapedModule string    `bun:"escaped_module,notnull"`
	CreatedAt     time.Time `bun:"created_at,notnull,default:now()"`
	UpdatedAt     time.Time `bun:"updated_at,notnull,default:now()"`
}

func (p dbPackage) toDomain() gomodpackage.Package {
	return gomodpackage.Package{
		ID: p.ID, TenantID: p.TenantID, RegistryID: p.RegistryID, EscapedModule: p.EscapedModule,
		CreatedAt: p.CreatedAt, UpdatedAt: p.UpdatedAt,
	}
}

type dbVersion struct {
	bun.BaseModel `bun:"table:go_module_versions,alias:v"`

	ID            string     `bun:"id,pk,type:uuid,default:gen_random_uuid()"`
	TenantID      string     `bun:"tenant_id,notnull"`
	RegistryID    string     `bun:"registry_id,notnull"`
	ModuleID      string     `bun:"module_id,notnull"`
	Version       string     `bun:"version,notnull"`
	VersionKey    string     `bun:"version_key,notnull"`
	GoModContent  string     `bun:"go_mod_content,notnull"`
	ContentDigest string     `bun:"content_digest,notnull"`
	SizeBytes     int64      `bun:"size_bytes,notnull"`
	PublishedBy   string     `bun:"published_by,notnull"`
	State         string     `bun:"state,notnull,default:'ready'"`
	PendingSince  *time.Time `bun:"pending_since"`
	RemovedAt     *time.Time `bun:"removed_at"`
	RemovedBy     string     `bun:"removed_by,notnull"`
	CreatedAt     time.Time  `bun:"created_at,notnull,default:now()"`
	PublishedAt   time.Time  `bun:"published_at,notnull,default:now()"`
	CommitTime    *time.Time `bun:"commit_time"`
}

func (v dbVersion) toDomain() gomodpackage.Version {
	return gomodpackage.Version{
		ID:            v.ID,
		Version:       v.Version,
		VersionKey:    v.VersionKey,
		GoModContent:  v.GoModContent,
		ContentDigest: v.ContentDigest,
		SizeBytes:     v.SizeBytes,
		PublishedBy:   v.PublishedBy,
		State:         v.State,
		PendingSince:  v.PendingSince,
		RemovedAt:     v.RemovedAt,
		RemovedBy:     v.RemovedBy,
		CreatedAt:     v.CreatedAt,
		PublishedAt:   v.PublishedAt,
		CommitTime:    v.CommitTime,
	}
}

// Store implements gomodpackage.Store against a *bun.DB opened with
// internal/db.Connect, after internal/db.Migrate has applied the schema.
type Store struct {
	db *bun.DB
}

// New wraps an already-connected, already-migrated database.
func New(database *bun.DB) *Store {
	return &Store{db: database}
}

func (s *Store) getPackageRow(ctx context.Context, tenantID, registryID, escapedModule string) (*dbPackage, error) {
	row := new(dbPackage)
	err := s.db.NewSelect().Model(row).
		Where("tenant_id = ?", tenantID).
		Where("registry_id = ?", registryID).
		Where("escaped_module = ?", escapedModule).
		Scan(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, gomodpackage.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return row, nil
}

// lockPackage selects the module row for update inside tx, so writes to one
// module serialize.
func lockPackage(ctx context.Context, tx bun.Tx, tenantID, registryID, escapedModule string, row *dbPackage) error {
	err := tx.NewSelect().Model(row).
		Where("tenant_id = ?", tenantID).
		Where("registry_id = ?", registryID).
		Where("escaped_module = ?", escapedModule).
		For("UPDATE").
		Scan(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return gomodpackage.ErrNotFound
	}
	return err
}

func (s *Store) ListVersions(ctx context.Context, tenantID, registryID, escapedModule string) (gomodpackage.Package, []gomodpackage.Version, error) {
	pkg, err := s.getPackageRow(ctx, tenantID, registryID, escapedModule)
	if err != nil {
		return gomodpackage.Package{}, nil, err
	}
	var rows []dbVersion
	if err := s.db.NewSelect().Model(&rows).
		Where("module_id = ?", pkg.ID).
		Where("state = ?", gomodpackage.StateReady).
		Order("created_at", "id").Scan(ctx); err != nil {
		return gomodpackage.Package{}, nil, err
	}
	if len(rows) == 0 {
		return gomodpackage.Package{}, nil, gomodpackage.ErrNotFound
	}
	out := make([]gomodpackage.Version, len(rows))
	for i, r := range rows {
		out[i] = r.toDomain()
	}
	return pkg.toDomain(), out, nil
}

func (s *Store) GetVersion(ctx context.Context, tenantID, registryID, escapedModule, version string) (gomodpackage.Version, error) {
	pkg, err := s.getPackageRow(ctx, tenantID, registryID, escapedModule)
	if err != nil {
		return gomodpackage.Version{}, err
	}
	var row dbVersion
	err = s.db.NewSelect().Model(&row).
		Where("module_id = ?", pkg.ID).
		Where("version = ?", version).
		Where("state = ?", gomodpackage.StateReady).
		Scan(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return gomodpackage.Version{}, gomodpackage.ErrNotFound
	}
	if err != nil {
		return gomodpackage.Version{}, err
	}
	return row.toDomain(), nil
}

// PublishVersion find-or-creates the module row, inserts v as a pending claim,
// runs store with no transaction open and turns the claim ready — see
// gomodpackage.Store.
func (s *Store) PublishVersion(ctx context.Context, tenantID, registryID, escapedModule string, v gomodpackage.Version, store func(ctx context.Context) error) (gomodpackage.Package, gomodpackage.Version, error) {
	claim, err := s.claimVersion(ctx, tenantID, registryID, escapedModule, v)
	if err != nil {
		return gomodpackage.Package{}, gomodpackage.Version{}, err
	}
	if err := store(ctx); err != nil {
		s.abandonClaim(context.WithoutCancel(ctx), claim)
		return gomodpackage.Package{}, gomodpackage.Version{}, err
	}

	var pkgRow dbPackage
	var verRow dbVersion
	err = s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		if err := lockPackage(ctx, tx, tenantID, registryID, escapedModule, &pkgRow); err != nil {
			if errors.Is(err, gomodpackage.ErrNotFound) {
				// The claim and, with nothing else in it, the module were reaped.
				return gomodpackage.ErrClaimLost
			}
			return err
		}
		res, err := tx.NewUpdate().Model(&verRow).
			Set("state = ?", gomodpackage.StateReady).
			Set("pending_since = NULL").
			Set("published_at = now()").
			Where("id = ?", claim.ID).
			Where("state = ?", gomodpackage.StatePending).
			Returning("*").
			Exec(ctx)
		if err != nil {
			return err
		}
		if n, err := res.RowsAffected(); err != nil {
			return err
		} else if n == 0 {
			return gomodpackage.ErrClaimLost
		}
		_, err = tx.NewUpdate().Model(&pkgRow).
			Set("updated_at = now()").
			Where("id = ?", pkgRow.ID).
			Returning("*").
			Exec(ctx)
		return err
	})
	if err != nil {
		return gomodpackage.Package{}, gomodpackage.Version{}, err
	}
	return pkgRow.toDomain(), verRow.toDomain(), nil
}

// claimVersion is the first step of PublishVersion: find-or-create the module
// row and insert v as pending, in one short transaction. ON CONFLICT DO
// NOTHING makes concurrent first uploads wait for each other instead of
// failing, and a conflict on the version insert means another upload holds
// the claim or the version exists in some state.
func (s *Store) claimVersion(ctx context.Context, tenantID, registryID, escapedModule string, v gomodpackage.Version) (claim dbVersion, err error) {
	// A failed upload deleting its empty module row can remove the row this
	// claim just found; the module row is then created again.
	for range 3 {
		claim, err = s.claimOnce(ctx, tenantID, registryID, escapedModule, v)
		if !errors.Is(err, gomodpackage.ErrNotFound) {
			break
		}
	}
	return claim, err
}

func (s *Store) claimOnce(ctx context.Context, tenantID, registryID, escapedModule string, v gomodpackage.Version) (claim dbVersion, err error) {
	modulePath, err := module.UnescapePath(escapedModule)
	if err != nil {
		return dbVersion{}, err
	}
	err = s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		if err := lockBlobs(ctx, tx, registryID, false); err != nil {
			return err
		}
		newPkg := dbPackage{TenantID: tenantID, RegistryID: registryID, EscapedModule: escapedModule}
		if _, err := tx.NewInsert().Model(&newPkg).On("CONFLICT (registry_id, escaped_module) DO NOTHING").Exec(ctx); err != nil {
			return err
		}
		var pkgRow dbPackage
		if err := lockPackage(ctx, tx, tenantID, registryID, escapedModule, &pkgRow); err != nil {
			return err
		}
		tombstoned, err := tombstonespg.IsTombstoned(ctx, tx, tenantID, registryID, registries.Go, modulePath, v.Version)
		if err != nil {
			return err
		}
		if tombstoned {
			return gomodpackage.ErrVersionRemoved
		}

		now := time.Now()
		claim = dbVersion{
			TenantID:      tenantID,
			RegistryID:    registryID,
			ModuleID:      pkgRow.ID,
			Version:       v.Version,
			VersionKey:    v.VersionKey,
			GoModContent:  v.GoModContent,
			ContentDigest: v.ContentDigest,
			SizeBytes:     v.SizeBytes,
			PublishedBy:   v.PublishedBy,
			CommitTime:    v.CommitTime,
			State:         gomodpackage.StatePending,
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
			Where("module_id = ?", pkgRow.ID).
			Where("version_key = ? OR version = ?", v.VersionKey, v.Version).
			Limit(1).Scan(ctx, &state)
		switch {
		case err != nil && !errors.Is(err, sql.ErrNoRows):
			return err
		case state == gomodpackage.StatePending:
			return gomodpackage.ErrVersionPending
		case state == gomodpackage.StateRemoved, state == gomodpackage.StatePurged:
			return gomodpackage.ErrVersionRemoved
		}
		return gomodpackage.ErrVersionExists
	})
	return claim, err
}

// abandonClaim deletes the pending row of an upload whose zip could not be
// written, and the module row too when it has no other version, so a failed
// first upload does not leave the path owned.
func (s *Store) abandonClaim(ctx context.Context, claim dbVersion) {
	err := s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		var pkgRow dbPackage
		err := tx.NewSelect().Model(&pkgRow).Where("id = ?", claim.ModuleID).For("UPDATE").Scan(ctx)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		return deleteClaim(ctx, tx, claim)
	})
	if err != nil {
		slog.WarnContext(ctx, "go module upload: abandon claim failed", "version_id", claim.ID, "err", err)
	}
}

// deleteClaim deletes a pending version row, and its module row when nothing
// else is left in it. The caller holds the module lock.
func deleteClaim(ctx context.Context, tx bun.Tx, claim dbVersion) error {
	if _, err := tx.NewDelete().Model((*dbVersion)(nil)).
		Where("id = ?", claim.ID).Where("state = ?", gomodpackage.StatePending).Exec(ctx); err != nil {
		return err
	}
	_, err := tx.NewDelete().Model((*dbPackage)(nil)).
		Where("id = ?", claim.ModuleID).
		Where("NOT EXISTS (SELECT 1 FROM go_module_versions WHERE module_id = ?)", claim.ModuleID).
		Exec(ctx)
	return err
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

var _ gomodpackage.Store = (*Store)(nil)
