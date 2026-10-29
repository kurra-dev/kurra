// Package postgres is the PostgreSQL implementation of
// composerpackage.Store, built on bun (github.com/uptrace/bun). Packages and
// versions are scoped by (registry_id, vendor, name).
package postgres

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"strings"
	"time"

	"github.com/uptrace/bun"

	"github.com/kurra-dev/kurra/internal/composerpackage"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	hosteddocpg "github.com/kurra-dev/kurra/internal/hosteddoc/postgres"
	tombstonespg "github.com/kurra-dev/kurra/internal/tombstones/postgres"
)

type dbPackage struct {
	bun.BaseModel `bun:"table:composer_packages,alias:p"`

	ID          string    `bun:"id,pk,type:uuid,default:gen_random_uuid()"`
	TenantID    string    `bun:"tenant_id,notnull"`
	RegistryID  string    `bun:"registry_id,notnull"`
	Vendor      string    `bun:"vendor,notnull"`
	Name        string    `bun:"name,notnull"`
	Revision    int64     `bun:"revision,notnull,default:1"`
	Abandoned   bool      `bun:"abandoned,notnull"`
	Replacement string    `bun:"replacement,notnull"`
	CreatedAt   time.Time `bun:"created_at,notnull,default:now()"`
	UpdatedAt   time.Time `bun:"updated_at,notnull,default:now()"`
}

func (p dbPackage) toDomain() composerpackage.Package {
	return composerpackage.Package{
		ID: p.ID, TenantID: p.TenantID, RegistryID: p.RegistryID, Vendor: p.Vendor, Name: p.Name,
		Revision: p.Revision, Abandoned: p.Abandoned, Replacement: p.Replacement,
		CreatedAt: p.CreatedAt, UpdatedAt: p.UpdatedAt,
	}
}

// bumpRevision records that what the package serves changed: the revision
// increases and updated_at moves forward by at least a second, so a client
// that revalidates by If-Modified-Since alone sees it. The registry's
// generation moves too, since its package list carries the newest
// updated_at. It is the last statement of its transaction.
func bumpRevision(ctx context.Context, tx bun.Tx, row *dbPackage) error {
	if _, err := tx.NewUpdate().Model(row).
		Set("revision = revision + 1").
		Set("updated_at = GREATEST(now(), updated_at + interval '1 second')").
		Where("id = ?", row.ID).
		Returning("*").
		Exec(ctx); err != nil {
		return err
	}
	return hosteddocpg.Bump(ctx, tx, row.TenantID, row.RegistryID)
}

func (s *Store) Generation(ctx context.Context, tenantID, registryID string) (string, error) {
	return hosteddocpg.Generation(ctx, s.db, tenantID, registryID)
}

type dbVersion struct {
	bun.BaseModel `bun:"table:composer_package_versions,alias:v"`

	ID            string         `bun:"id,pk,type:uuid,default:gen_random_uuid()"`
	TenantID      string         `bun:"tenant_id,notnull"`
	RegistryID    string         `bun:"registry_id,notnull"`
	PackageID     string         `bun:"package_id,notnull"`
	Version       string         `bun:"version,notnull"`
	VersionKey    string         `bun:"version_key,notnull"`
	Dev           bool           `bun:"dev,notnull"`
	ComposerJSON  map[string]any `bun:"composer_json,type:jsonb,notnull"`
	ContentDigest string         `bun:"content_digest,notnull"`
	ContentSHA1   string         `bun:"content_sha1,notnull"`
	SizeBytes     int64          `bun:"size_bytes,notnull"`
	PublishedBy   string         `bun:"published_by,notnull"`
	State         string         `bun:"state,notnull,default:'ready'"`
	PendingSince  *time.Time     `bun:"pending_since"`
	RemovedAt     *time.Time     `bun:"removed_at"`
	RemovedBy     string         `bun:"removed_by,notnull"`
	CreatedAt     time.Time      `bun:"created_at,notnull,default:now()"`
	PublishedAt   time.Time      `bun:"published_at,notnull,default:now()"`
}

func (v dbVersion) toDomain() composerpackage.Version {
	return composerpackage.Version{
		ID:            v.ID,
		Version:       v.Version,
		VersionKey:    v.VersionKey,
		Dev:           v.Dev,
		ComposerJSON:  v.ComposerJSON,
		ContentDigest: v.ContentDigest,
		ContentSHA1:   v.ContentSHA1,
		SizeBytes:     v.SizeBytes,
		PublishedBy:   v.PublishedBy,
		State:         v.State,
		PendingSince:  v.PendingSince,
		RemovedAt:     v.RemovedAt,
		RemovedBy:     v.RemovedBy,
		CreatedAt:     v.CreatedAt,
		PublishedAt:   v.PublishedAt,
	}
}

// Store implements composerpackage.Store against a *bun.DB opened with
// internal/db.Connect, after internal/db.Migrate has applied the schema.
type Store struct {
	db *bun.DB
}

// New wraps an already-connected, already-migrated database.
func New(database *bun.DB) *Store {
	return &Store{db: database}
}

func (s *Store) getPackageRow(ctx context.Context, tenantID, registryID, vendor, name string) (*dbPackage, error) {
	row := new(dbPackage)
	err := s.db.NewSelect().Model(row).
		Where("tenant_id = ?", tenantID).
		Where("registry_id = ?", registryID).
		Where("vendor = ?", vendor).
		Where("name = ?", name).
		Scan(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, composerpackage.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return row, nil
}

func (s *Store) GetPackage(ctx context.Context, tenantID, registryID, vendor, name string) (composerpackage.Package, error) {
	row, err := s.getPackageRow(ctx, tenantID, registryID, vendor, name)
	if err != nil {
		return composerpackage.Package{}, err
	}
	return row.toDomain(), nil
}

// lockPackage selects the package row for update inside tx, so writes to one
// package serialize.
func lockPackage(ctx context.Context, tx bun.Tx, tenantID, registryID, vendor, name string, row *dbPackage) error {
	err := tx.NewSelect().Model(row).
		Where("tenant_id = ?", tenantID).
		Where("registry_id = ?", registryID).
		Where("vendor = ?", vendor).
		Where("name = ?", name).
		For("UPDATE").
		Scan(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return composerpackage.ErrNotFound
	}
	return err
}

func (s *Store) ListVersions(ctx context.Context, tenantID, registryID, vendor, name string) (composerpackage.Package, []composerpackage.Version, error) {
	pkg, err := s.getPackageRow(ctx, tenantID, registryID, vendor, name)
	if err != nil {
		return composerpackage.Package{}, nil, err
	}
	var rows []dbVersion
	if err := s.db.NewSelect().Model(&rows).
		Where("package_id = ?", pkg.ID).
		Where("state = ?", composerpackage.StateReady).
		Order("published_at", "id").Scan(ctx); err != nil {
		return composerpackage.Package{}, nil, err
	}
	if len(rows) == 0 {
		// Only a package with nothing but a pending upload is unknown.
		known, err := s.db.NewSelect().Model((*dbVersion)(nil)).
			Where("package_id = ?", pkg.ID).
			Where("state <> ?", composerpackage.StatePending).
			Exists(ctx)
		if err != nil {
			return composerpackage.Package{}, nil, err
		}
		if !known {
			return composerpackage.Package{}, nil, composerpackage.ErrNotFound
		}
	}
	out := make([]composerpackage.Version, len(rows))
	for i, r := range rows {
		out[i] = r.toDomain()
	}
	return pkg.toDomain(), out, nil
}

func (s *Store) GetVersion(ctx context.Context, tenantID, registryID, vendor, name, version string) (composerpackage.Version, error) {
	pkg, err := s.getPackageRow(ctx, tenantID, registryID, vendor, name)
	if err != nil {
		return composerpackage.Version{}, err
	}
	row := new(dbVersion)
	err = s.db.NewSelect().Model(row).
		Where("package_id = ?", pkg.ID).
		Where("version = ?", version).
		Where("state = ?", composerpackage.StateReady).
		Scan(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return composerpackage.Version{}, composerpackage.ErrNotFound
	}
	if err != nil {
		return composerpackage.Version{}, err
	}
	return row.toDomain(), nil
}

// GetVersionByReference implements composerpackage.Store. When two uploads of
// a dev version have identical bytes (so one reference), the ready one wins,
// else the most recently superseded.
func (s *Store) GetVersionByReference(ctx context.Context, tenantID, registryID, vendor, name, version, reference string) (composerpackage.Version, error) {
	if len(reference) != composerpackage.ReferenceLen {
		return composerpackage.Version{}, composerpackage.ErrNotFound
	}
	pkg, err := s.getPackageRow(ctx, tenantID, registryID, vendor, name)
	if err != nil {
		return composerpackage.Version{}, err
	}
	row := new(dbVersion)
	err = s.db.NewSelect().Model(row).
		Where("package_id = ?", pkg.ID).
		Where("version = ?", version).
		Where("state IN (?)", bun.List([]string{composerpackage.StateReady, composerpackage.StateSuperseded})).
		Where("left(content_digest, ?) = ?", composerpackage.ReferenceLen, reference).
		OrderExpr("(state = 'ready') DESC, removed_at DESC NULLS LAST").
		Limit(1).
		Scan(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return composerpackage.Version{}, composerpackage.ErrNotFound
	}
	if err != nil {
		return composerpackage.Version{}, err
	}
	return row.toDomain(), nil
}

// ListNames implements composerpackage.Store.
func (s *Store) ListNames(ctx context.Context, tenantID, registryID string) ([]string, time.Time, error) {
	var rows []struct {
		Name      string    `bun:"name"`
		UpdatedAt time.Time `bun:"updated_at"`
	}
	err := s.db.NewSelect().Model((*dbPackage)(nil)).
		ColumnExpr("p.vendor || '/' || p.name AS name").
		ColumnExpr("p.updated_at AS updated_at").
		Where("p.tenant_id = ?", tenantID).
		Where("p.registry_id = ?", registryID).
		Where("EXISTS (SELECT 1 FROM composer_package_versions v WHERE v.package_id = p.id AND v.state <> 'pending')").
		OrderExpr("p.vendor, p.name").
		Scan(ctx, &rows)
	if err != nil {
		return nil, time.Time{}, err
	}
	names := make([]string, len(rows))
	var modified time.Time
	for i, r := range rows {
		names[i] = r.Name
		if r.UpdatedAt.After(modified) {
			modified = r.UpdatedAt
		}
	}
	return names, modified, nil
}

// SetAbandoned implements composerpackage.Store.
func (s *Store) SetAbandoned(ctx context.Context, tenantID, registryID, vendor, name string, abandoned bool, replacement string) (composerpackage.Package, bool, error) {
	if !abandoned {
		replacement = ""
	}
	var row dbPackage
	changed := false
	err := s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		if err := lockPackage(ctx, tx, tenantID, registryID, vendor, name, &row); err != nil {
			return err
		}
		if row.Abandoned == abandoned && row.Replacement == replacement {
			return nil
		}
		changed = true
		if _, err := tx.NewUpdate().Model(&row).
			Set("abandoned = ?", abandoned).
			Set("replacement = ?", replacement).
			Where("id = ?", row.ID).
			Returning("*").
			Exec(ctx); err != nil {
			return err
		}
		return bumpRevision(ctx, tx, &row)
	})
	if err != nil {
		return composerpackage.Package{}, false, err
	}
	return row.toDomain(), changed, nil
}

// PublishVersion find-or-creates the package row, inserts v as a pending
// claim, runs store with no transaction open and turns the claim ready — see
// composerpackage.Store.
func (s *Store) PublishVersion(ctx context.Context, tenantID, registryID, vendor, name string, v composerpackage.Version, store func(ctx context.Context) error) (composerpackage.Package, composerpackage.Version, error) {
	claim, err := s.claimVersion(ctx, tenantID, registryID, vendor, name, v)
	if err != nil {
		return composerpackage.Package{}, composerpackage.Version{}, err
	}
	if err := store(ctx); err != nil {
		s.abandonClaim(context.WithoutCancel(ctx), claim)
		return composerpackage.Package{}, composerpackage.Version{}, err
	}

	var pkgRow dbPackage
	var verRow dbVersion
	var superseded []string
	err = s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		if err := lockPackage(ctx, tx, tenantID, registryID, vendor, name, &pkgRow); err != nil {
			return err
		}
		held, err := tx.NewSelect().Model((*dbVersion)(nil)).
			Where("id = ?", claim.ID).Where("state = ?", composerpackage.StatePending).
			Exists(ctx)
		if err != nil {
			return err
		}
		if !held {
			return composerpackage.ErrClaimLost
		}
		// A dev version moves: the ready upload it replaces is kept as
		// superseded, and its retention window starts now.
		if v.Dev {
			if err := tx.NewUpdate().Model((*dbVersion)(nil)).
				Set("state = ?", composerpackage.StateSuperseded).
				Set("removed_at = now()").
				Where("package_id = ?", pkgRow.ID).
				Where("version_key = ?", v.VersionKey).
				Where("dev").
				Where("state = ?", composerpackage.StateReady).
				Returning("content_digest").
				Scan(ctx, &superseded); err != nil && !errors.Is(err, sql.ErrNoRows) {
				return err
			}
		}
		if _, err := tx.NewUpdate().Model(&verRow).
			Set("state = ?", composerpackage.StateReady).
			Set("pending_since = NULL").
			Set("published_at = now()").
			Where("id = ?", claim.ID).
			Returning("*").
			Exec(ctx); err != nil {
			return err
		}
		return bumpRevision(ctx, tx, &pkgRow)
	})
	if err != nil {
		return composerpackage.Package{}, composerpackage.Version{}, err
	}
	out := verRow.toDomain()
	if len(superseded) > 0 {
		out.Supersedes = superseded[0]
	}
	return pkgRow.toDomain(), out, nil
}

// claimVersion is the first step of PublishVersion: find-or-create the
// package row and insert v as pending, in one short transaction. ON CONFLICT
// DO NOTHING makes concurrent first uploads wait for each other instead of
// failing, and a conflict on the version insert means another upload holds
// the claim or the version exists in some state.
func (s *Store) claimVersion(ctx context.Context, tenantID, registryID, vendor, name string, v composerpackage.Version) (claim dbVersion, err error) {
	err = s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		if err := lockBlobs(ctx, tx, registryID, false); err != nil {
			return err
		}
		newPkg := dbPackage{TenantID: tenantID, RegistryID: registryID, Vendor: vendor, Name: name}
		if _, err := tx.NewInsert().Model(&newPkg).On("CONFLICT (registry_id, vendor, name) DO NOTHING").Exec(ctx); err != nil {
			return err
		}
		var pkgRow dbPackage
		if err := lockPackage(ctx, tx, tenantID, registryID, vendor, name, &pkgRow); err != nil {
			return err
		}
		tombstoned, err := tombstonespg.IsTombstoned(ctx, tx, tenantID, registryID, ecosystem.Composer, vendor+"/"+name, v.Version)
		if err != nil {
			return err
		}
		if tombstoned {
			return composerpackage.ErrVersionRemoved
		}

		now := time.Now()
		claim = dbVersion{
			TenantID:      tenantID,
			RegistryID:    registryID,
			PackageID:     pkgRow.ID,
			Version:       v.Version,
			VersionKey:    v.VersionKey,
			Dev:           v.Dev,
			ComposerJSON:  v.ComposerJSON,
			ContentDigest: v.ContentDigest,
			ContentSHA1:   v.ContentSHA1,
			SizeBytes:     v.SizeBytes,
			PublishedBy:   v.PublishedBy,
			State:         composerpackage.StatePending,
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
		// A dev version conflicts only with another pending upload of it: a
		// ready one is superseded when this upload turns ready.
		if v.Dev {
			return composerpackage.ErrVersionPending
		}
		var state string
		err = tx.NewSelect().Model((*dbVersion)(nil)).Column("state").
			Where("package_id = ?", pkgRow.ID).
			Where("NOT dev").
			Where("version_key = ?", v.VersionKey).
			Limit(1).Scan(ctx, &state)
		switch {
		case err != nil && !errors.Is(err, sql.ErrNoRows):
			return err
		case state == composerpackage.StatePending:
			return composerpackage.ErrVersionPending
		case state == composerpackage.StateRemoved, state == composerpackage.StatePurged:
			return composerpackage.ErrVersionRemoved
		}
		return composerpackage.ErrVersionExists
	})
	return claim, err
}

// abandonClaim deletes the pending row of an upload whose zip could not be
// written, and the package row too when it has no other version, so a failed
// first upload does not leave the name owned.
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
		slog.WarnContext(ctx, "composer upload: abandon claim failed", "version_id", claim.ID, "err", err)
	}
}

// deleteClaim deletes a pending version row, and its package row when nothing
// else is left in it. The caller holds the package lock.
func deleteClaim(ctx context.Context, tx bun.Tx, claim dbVersion) error {
	if _, err := tx.NewDelete().Model((*dbVersion)(nil)).
		Where("id = ?", claim.ID).Where("state = ?", composerpackage.StatePending).Exec(ctx); err != nil {
		return err
	}
	_, err := tx.NewDelete().Model((*dbPackage)(nil)).
		Where("id = ?", claim.PackageID).
		Where("NOT EXISTS (SELECT 1 FROM composer_package_versions WHERE package_id = ?)", claim.PackageID).
		Exec(ctx)
	return err
}

// HostedNames implements composerpackage.Store.
func (s *Store) HostedNames(ctx context.Context, tenantID string, names []string) (map[string]bool, error) {
	out := make(map[string]bool)
	if len(names) == 0 {
		return out, nil
	}
	lowered := make([]string, len(names))
	for i, name := range names {
		lowered[i] = strings.ToLower(name)
	}
	var found []string
	err := s.db.NewSelect().Model((*dbPackage)(nil)).
		ColumnExpr("DISTINCT lower(p.vendor || '/' || p.name)").
		Where("p.tenant_id = ?", tenantID).
		Where("lower(p.vendor || '/' || p.name) IN (?)", bun.List(lowered)).
		Scan(ctx, &found)
	if err != nil {
		return nil, err
	}
	hosted := make(map[string]bool, len(found))
	for _, name := range found {
		hosted[name] = true
	}
	for i, name := range names {
		if hosted[lowered[i]] {
			out[name] = true
		}
	}
	return out, nil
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

var _ composerpackage.Store = (*Store)(nil)
