// Package postgres is the PostgreSQL implementation of
// nugetpackage.Store, built on bun.
package postgres

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"reflect"
	"strings"
	"time"

	"github.com/uptrace/bun"

	"github.com/kurra-dev/kurra/internal/nugetpackage"
	"github.com/kurra-dev/kurra/internal/registries"
	tombstonespg "github.com/kurra-dev/kurra/internal/tombstones/postgres"
)

type dbPackage struct {
	bun.BaseModel `bun:"table:nuget_packages,alias:p"`

	ID         string    `bun:"id,pk,type:uuid,default:gen_random_uuid()"`
	TenantID   string    `bun:"tenant_id,notnull"`
	RegistryID string    `bun:"registry_id,notnull"`
	PackageKey string    `bun:"package_key,notnull"`
	DisplayID  string    `bun:"display_id,notnull"`
	Revision   int64     `bun:"revision,notnull,default:1"`
	CreatedAt  time.Time `bun:"created_at,notnull,default:now()"`
	UpdatedAt  time.Time `bun:"updated_at,notnull,default:now()"`
}

func (p dbPackage) toDomain() nugetpackage.Package {
	return nugetpackage.Package{
		ID: p.ID, TenantID: p.TenantID, RegistryID: p.RegistryID, Key: p.PackageKey, DisplayID: p.DisplayID,
		Revision: p.Revision, CreatedAt: p.CreatedAt, UpdatedAt: p.UpdatedAt,
	}
}

// bumpPackage records a change to the package: its revision counts it and
// updated_at moves forward by at least a second, so a client revalidating
// with If-Modified-Since alone sees it.
func bumpPackage(ctx context.Context, tx bun.Tx, row *dbPackage) error {
	_, err := tx.NewUpdate().Model(row).
		Set("updated_at = GREATEST(now(), updated_at + interval '1 second')").
		Set("revision = revision + 1").
		Where("id = ?", row.ID).
		Returning("*").
		Exec(ctx)
	return err
}

type dbVersion struct {
	bun.BaseModel `bun:"table:nuget_package_versions,alias:v"`

	ID            string                    `bun:"id,pk,type:uuid,default:gen_random_uuid()"`
	TenantID      string                    `bun:"tenant_id,notnull"`
	RegistryID    string                    `bun:"registry_id,notnull"`
	PackageID     string                    `bun:"package_id,notnull"`
	Version       string                    `bun:"version,notnull"`
	VersionKey    string                    `bun:"version_key,notnull"`
	IsSemVer2     bool                      `bun:"is_semver2,notnull"`
	Listed        bool                      `bun:"listed,notnull"`
	NuspecXML     string                    `bun:"nuspec_xml,notnull"`
	Metadata      nugetpackage.Metadata     `bun:"metadata,type:jsonb,notnull"`
	ContentDigest string                    `bun:"content_digest,notnull"`
	PackageHash   string                    `bun:"package_hash,notnull"`
	SizeBytes     int64                     `bun:"size_bytes,notnull"`
	PublishedBy   string                    `bun:"published_by,notnull"`
	Deprecation   *nugetpackage.Deprecation `bun:"deprecation,type:jsonb"`
	State         string                    `bun:"state,notnull,default:'ready'"`
	PendingSince  *time.Time                `bun:"pending_since"`
	RemovedAt     *time.Time                `bun:"removed_at"`
	RemovedBy     string                    `bun:"removed_by,notnull"`
	CreatedAt     time.Time                 `bun:"created_at,notnull,default:now()"`
	PublishedAt   time.Time                 `bun:"published_at,notnull,default:now()"`
}

func (v dbVersion) toDomain() nugetpackage.Version {
	return nugetpackage.Version{
		ID:            v.ID,
		Version:       v.Version,
		VersionKey:    v.VersionKey,
		IsSemVer2:     v.IsSemVer2,
		Listed:        v.Listed,
		NuspecXML:     v.NuspecXML,
		Metadata:      v.Metadata,
		ContentDigest: v.ContentDigest,
		PackageHash:   v.PackageHash,
		SizeBytes:     v.SizeBytes,
		PublishedBy:   v.PublishedBy,
		Deprecation:   v.Deprecation,
		State:         v.State,
		PendingSince:  v.PendingSince,
		RemovedAt:     v.RemovedAt,
		RemovedBy:     v.RemovedBy,
		CreatedAt:     v.CreatedAt,
		PublishedAt:   v.PublishedAt,
	}
}

// Store implements nugetpackage.Store against a *bun.DB opened with
// internal/db.Connect, after internal/db.Migrate has applied the schema.
type Store struct {
	db *bun.DB
}

// New wraps an already-connected, already-migrated database.
func New(database *bun.DB) *Store {
	return &Store{db: database}
}

func (s *Store) getPackageRow(ctx context.Context, tenantID, registryID, id string) (*dbPackage, error) {
	row := new(dbPackage)
	err := s.db.NewSelect().Model(row).
		Where("tenant_id = ?", tenantID).
		Where("registry_id = ?", registryID).
		Where("package_key = ?", nugetpackage.IDKey(id)).
		Scan(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nugetpackage.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return row, nil
}

// lockPackage selects the package row for update inside tx, so writes to one
// package serialize.
func lockPackage(ctx context.Context, tx bun.Tx, tenantID, registryID, id string, row *dbPackage) error {
	err := tx.NewSelect().Model(row).
		Where("tenant_id = ?", tenantID).
		Where("registry_id = ?", registryID).
		Where("package_key = ?", nugetpackage.IDKey(id)).
		For("UPDATE").
		Scan(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return nugetpackage.ErrNotFound
	}
	return err
}

func (s *Store) GetPackage(ctx context.Context, tenantID, registryID, id string) (nugetpackage.Package, error) {
	pkg, err := s.getPackageRow(ctx, tenantID, registryID, id)
	if err != nil {
		return nugetpackage.Package{}, err
	}
	return pkg.toDomain(), nil
}

func (s *Store) ListVersions(ctx context.Context, tenantID, registryID, id string) (nugetpackage.Package, []nugetpackage.Version, error) {
	pkg, err := s.getPackageRow(ctx, tenantID, registryID, id)
	if err != nil {
		return nugetpackage.Package{}, nil, err
	}
	var rows []dbVersion
	if err := s.db.NewSelect().Model(&rows).
		Where("package_id = ?", pkg.ID).
		Where("state = ?", nugetpackage.StateReady).
		Order("created_at", "id").Scan(ctx); err != nil {
		return nugetpackage.Package{}, nil, err
	}
	if len(rows) == 0 {
		return nugetpackage.Package{}, nil, nugetpackage.ErrNotFound
	}
	out := make([]nugetpackage.Version, len(rows))
	for i, r := range rows {
		out[i] = r.toDomain()
	}
	return pkg.toDomain(), out, nil
}

func (s *Store) GetVersion(ctx context.Context, tenantID, registryID, id, version string) (nugetpackage.Package, nugetpackage.Version, error) {
	key, err := nugetpackage.ParseVersion(version)
	if err != nil {
		return nugetpackage.Package{}, nugetpackage.Version{}, nugetpackage.ErrNotFound
	}
	pkg, err := s.getPackageRow(ctx, tenantID, registryID, id)
	if err != nil {
		return nugetpackage.Package{}, nugetpackage.Version{}, err
	}
	row := new(dbVersion)
	err = s.db.NewSelect().Model(row).
		Where("package_id = ?", pkg.ID).
		Where("version_key = ?", key).
		Where("state = ?", nugetpackage.StateReady).
		Scan(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return nugetpackage.Package{}, nugetpackage.Version{}, nugetpackage.ErrNotFound
	}
	if err != nil {
		return nugetpackage.Package{}, nugetpackage.Version{}, err
	}
	return pkg.toDomain(), row.toDomain(), nil
}

type joinedRow struct {
	PackageKey string `bun:"package_key"`
	DisplayID  string `bun:"display_id"`
	dbVersion
}

// likeEscaper escapes the wildcards of a LIKE pattern.
var likeEscaper = strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)

func (s *Store) Search(ctx context.Context, tenantID, registryID, q string) ([]nugetpackage.NamedVersion, error) {
	var rows []joinedRow
	query := s.db.NewSelect().
		TableExpr("nuget_package_versions AS v").
		ColumnExpr("p.package_key AS package_key, p.display_id AS display_id, v.*").
		Join("JOIN nuget_packages AS p ON p.id = v.package_id").
		Where("p.tenant_id = ?", tenantID).
		Where("p.registry_id = ?", registryID).
		Where("v.state = ?", nugetpackage.StateReady).
		Where("v.listed")
	for _, word := range strings.Fields(strings.ToLower(q)) {
		pattern := "%" + likeEscaper.Replace(word) + "%"
		query = query.Where(`p.id IN (
			SELECT pp.id FROM nuget_packages pp
			LEFT JOIN nuget_package_versions vv ON vv.package_id = pp.id AND vv.state = 'ready' AND vv.listed
			WHERE pp.registry_id = ?
			AND (pp.package_key LIKE ? OR lower(vv.metadata->>'title') LIKE ? OR lower(vv.metadata->>'tags') LIKE ?))`,
			registryID, pattern, pattern, pattern)
	}
	if err := query.OrderExpr("p.package_key, v.created_at, v.id").Scan(ctx, &rows); err != nil {
		return nil, err
	}
	out := make([]nugetpackage.NamedVersion, len(rows))
	for i, r := range rows {
		out[i] = nugetpackage.NamedVersion{Key: r.PackageKey, DisplayID: r.DisplayID, Version: r.toDomain()}
	}
	return out, nil
}

// PublishVersion find-or-creates the package row, inserts v as a pending
// claim, runs store with no transaction open and turns the claim ready — see
// nugetpackage.Store.
func (s *Store) PublishVersion(ctx context.Context, tenantID, registryID, id string, v nugetpackage.Version, store func(ctx context.Context) error) (nugetpackage.Package, nugetpackage.Version, error) {
	claim, err := s.claimVersion(ctx, tenantID, registryID, id, v)
	if err != nil {
		return nugetpackage.Package{}, nugetpackage.Version{}, err
	}
	if err := store(ctx); err != nil {
		s.abandonClaim(context.WithoutCancel(ctx), claim)
		return nugetpackage.Package{}, nugetpackage.Version{}, err
	}

	var pkgRow dbPackage
	var verRow dbVersion
	err = s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		if err := lockPackage(ctx, tx, tenantID, registryID, id, &pkgRow); err != nil {
			// The reaper deletes a package row that only the stale claim kept.
			if errors.Is(err, nugetpackage.ErrNotFound) {
				return nugetpackage.ErrClaimLost
			}
			return err
		}
		res, err := tx.NewUpdate().Model(&verRow).
			Set("state = ?", nugetpackage.StateReady).
			Set("pending_since = NULL").
			Set("published_at = now()").
			Where("id = ?", claim.ID).
			Where("state = ?", nugetpackage.StatePending).
			Returning("*").
			Exec(ctx)
		if err != nil {
			return err
		}
		if n, err := res.RowsAffected(); err != nil {
			return err
		} else if n == 0 {
			return nugetpackage.ErrClaimLost
		}
		return bumpPackage(ctx, tx, &pkgRow)
	})
	if err != nil {
		return nugetpackage.Package{}, nugetpackage.Version{}, err
	}
	return pkgRow.toDomain(), verRow.toDomain(), nil
}

// claimVersion is the first step of PublishVersion: find-or-create the
// package row and insert v as pending, in one short transaction. ON CONFLICT
// DO NOTHING makes concurrent first pushes wait for each other instead of
// failing, and a conflict on the version insert means another push holds the
// claim or the version exists in some state.
func (s *Store) claimVersion(ctx context.Context, tenantID, registryID, id string, v nugetpackage.Version) (claim dbVersion, err error) {
	// A failed push deleting its empty package row can remove the row this
	// claim just found; the package row is then created again.
	for range 3 {
		claim, err = s.claimOnce(ctx, tenantID, registryID, id, v)
		if !errors.Is(err, nugetpackage.ErrNotFound) {
			break
		}
	}
	return claim, err
}

func (s *Store) claimOnce(ctx context.Context, tenantID, registryID, id string, v nugetpackage.Version) (claim dbVersion, err error) {
	err = s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		if err := lockBlobs(ctx, tx, registryID, false); err != nil {
			return err
		}
		newPkg := dbPackage{TenantID: tenantID, RegistryID: registryID, PackageKey: nugetpackage.IDKey(id), DisplayID: id}
		if _, err := tx.NewInsert().Model(&newPkg).On("CONFLICT (registry_id, package_key) DO NOTHING").Exec(ctx); err != nil {
			return err
		}
		var pkgRow dbPackage
		if err := lockPackage(ctx, tx, tenantID, registryID, id, &pkgRow); err != nil {
			return err
		}
		tombstoned, err := tombstonespg.IsTombstoned(ctx, tx, tenantID, registryID, registries.NuGet, id, v.Version)
		if err != nil {
			return err
		}
		if tombstoned {
			return nugetpackage.ErrVersionRemoved
		}

		now := time.Now()
		claim = dbVersion{
			TenantID:      tenantID,
			RegistryID:    registryID,
			PackageID:     pkgRow.ID,
			Version:       v.Version,
			VersionKey:    v.VersionKey,
			IsSemVer2:     v.IsSemVer2,
			Listed:        true,
			NuspecXML:     v.NuspecXML,
			Metadata:      v.Metadata,
			ContentDigest: v.ContentDigest,
			PackageHash:   v.PackageHash,
			SizeBytes:     v.SizeBytes,
			PublishedBy:   v.PublishedBy,
			State:         nugetpackage.StatePending,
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
			Where("version_key = ?", v.VersionKey).
			Limit(1).Scan(ctx, &state)
		switch {
		case err != nil && !errors.Is(err, sql.ErrNoRows):
			return err
		case state == nugetpackage.StatePending:
			return nugetpackage.ErrVersionPending
		case state == nugetpackage.StateRemoved, state == nugetpackage.StatePurged:
			return nugetpackage.ErrVersionRemoved
		}
		return nugetpackage.ErrVersionExists
	})
	return claim, err
}

// abandonClaim deletes the pending row of a push whose .nupkg could not be
// written, and the package row too when it has no other version, so a failed
// first push does not leave the id owned.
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
		slog.WarnContext(ctx, "nuget push: abandon claim failed", "version_id", claim.ID, "err", err)
	}
}

// deleteClaim deletes a pending version row, and its package row when nothing
// else is left in it. The caller holds the package lock.
func deleteClaim(ctx context.Context, tx bun.Tx, claim dbVersion) error {
	if _, err := tx.NewDelete().Model((*dbVersion)(nil)).
		Where("id = ?", claim.ID).Where("state = ?", nugetpackage.StatePending).Exec(ctx); err != nil {
		return err
	}
	_, err := tx.NewDelete().Model((*dbPackage)(nil)).
		Where("id = ?", claim.PackageID).
		Where("NOT EXISTS (SELECT 1 FROM nuget_package_versions WHERE package_id = ?)", claim.PackageID).
		Exec(ctx)
	return err
}

func (s *Store) SetListed(ctx context.Context, tenantID, registryID, id, version string, listed bool) (nugetpackage.Version, bool, error) {
	return s.updateReady(ctx, tenantID, registryID, id, version, "listed", func(row *dbVersion) bool {
		if row.Listed == listed {
			return false
		}
		row.Listed = listed
		return true
	})
}

func (s *Store) SetDeprecation(ctx context.Context, tenantID, registryID, id, version string, d *nugetpackage.Deprecation) (nugetpackage.Version, bool, error) {
	return s.updateReady(ctx, tenantID, registryID, id, version, "deprecation", func(row *dbVersion) bool {
		if reflect.DeepEqual(row.Deprecation, d) {
			return false
		}
		row.Deprecation = d
		return true
	})
}

// updateReady changes one column of the ready version of id whose canonical
// key equals that of version. apply edits the locked row and reports whether
// it changed anything; only then is the row written and the package's
// revision bumped, in the same transaction.
func (s *Store) updateReady(ctx context.Context, tenantID, registryID, id, version, column string, apply func(*dbVersion) bool) (out nugetpackage.Version, changed bool, err error) {
	key, err := nugetpackage.ParseVersion(version)
	if err != nil {
		return nugetpackage.Version{}, false, nugetpackage.ErrNotFound
	}
	err = s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		var pkg dbPackage
		if err := lockPackage(ctx, tx, tenantID, registryID, id, &pkg); err != nil {
			return err
		}
		var row dbVersion
		err := tx.NewSelect().Model(&row).
			Where("package_id = ?", pkg.ID).
			Where("version_key = ?", key).
			Where("state = ?", nugetpackage.StateReady).
			Scan(ctx)
		if errors.Is(err, sql.ErrNoRows) {
			return nugetpackage.ErrNotFound
		}
		if err != nil {
			return err
		}
		out = row.toDomain()
		if !apply(&row) {
			return nil
		}
		if _, err := tx.NewUpdate().Model(&row).Column(column).WherePK().Exec(ctx); err != nil {
			return err
		}
		changed = true
		out = row.toDomain()
		return bumpPackage(ctx, tx, &pkg)
	})
	if err != nil {
		return nugetpackage.Version{}, false, err
	}
	return out, changed, nil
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

var _ nugetpackage.Store = (*Store)(nil)
