// Package postgres is the PostgreSQL implementation of
// pypipackage.Store, built on bun (github.com/uptrace/bun).
package postgres

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"time"

	"github.com/uptrace/bun"

	"github.com/kurra-dev/kurra/internal/pypipackage"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/tombstones"
	tombstonespg "github.com/kurra-dev/kurra/internal/tombstones/postgres"
)

type dbPackage struct {
	bun.BaseModel `bun:"table:pypi_packages,alias:p"`

	ID             string    `bun:"id,pk,type:uuid,default:gen_random_uuid()"`
	TenantID       string    `bun:"tenant_id,notnull"`
	RegistryID     string    `bun:"registry_id,notnull"`
	NormalizedName string    `bun:"normalized_name,notnull"`
	DisplayName    string    `bun:"display_name,notnull"`
	Revision       int64     `bun:"revision,notnull,default:1"`
	CreatedAt      time.Time `bun:"created_at,notnull,default:now()"`
	UpdatedAt      time.Time `bun:"updated_at,notnull,default:now()"`
}

func (p dbPackage) toDomain() pypipackage.Package {
	return pypipackage.Package{
		ID:             p.ID,
		TenantID:       p.TenantID,
		RegistryID:     p.RegistryID,
		NormalizedName: p.NormalizedName,
		DisplayName:    p.DisplayName,
		Revision:       p.Revision,
		CreatedAt:      p.CreatedAt,
		UpdatedAt:      p.UpdatedAt,
	}
}

type dbRelease struct {
	bun.BaseModel `bun:"table:pypi_releases,alias:r"`

	ID               string     `bun:"id,pk,type:uuid,default:gen_random_uuid()"`
	TenantID         string     `bun:"tenant_id,notnull"`
	RegistryID       string     `bun:"registry_id,notnull"`
	PackageID        string     `bun:"package_id,notnull"`
	Version          string     `bun:"version,notnull"`
	CanonicalVersion string     `bun:"canonical_version,notnull"`
	State            string     `bun:"state,notnull,default:'active'"`
	Yanked           bool       `bun:"yanked,notnull,default:false"`
	YankedReason     string     `bun:"yanked_reason,notnull,default:''"`
	YankedAt         *time.Time `bun:"yanked_at"`
	YankedBy         string     `bun:"yanked_by,notnull,default:''"`
	RemovedAt        *time.Time `bun:"removed_at"`
	RemovedBy        string     `bun:"removed_by,notnull,default:''"`
	CreatedAt        time.Time  `bun:"created_at,notnull,default:now()"`
	UpdatedAt        time.Time  `bun:"updated_at,notnull,default:now()"`
}

func (r dbRelease) toDomain() pypipackage.Release {
	return pypipackage.Release{
		ID: r.ID, PackageID: r.PackageID, Version: r.Version, CanonicalVersion: r.CanonicalVersion,
		State: r.State, Yanked: r.Yanked, YankedReason: r.YankedReason, YankedAt: r.YankedAt, YankedBy: r.YankedBy,
		RemovedAt: r.RemovedAt, RemovedBy: r.RemovedBy, CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt,
	}
}

type dbFile struct {
	bun.BaseModel `bun:"table:pypi_package_files,alias:f"`

	ID             string         `bun:"id,pk,type:uuid,default:gen_random_uuid()"`
	TenantID       string         `bun:"tenant_id,notnull"`
	RegistryID     string         `bun:"registry_id,notnull"`
	PackageID      string         `bun:"package_id,notnull"`
	ReleaseID      string         `bun:"release_id,notnull"`
	Version        string         `bun:"version,notnull"`
	Filename       string         `bun:"filename,notnull"`
	FileType       string         `bun:"filetype,notnull"`
	PyVersion      string         `bun:"pyversion,notnull,default:''"`
	Metadata       map[string]any `bun:"metadata,type:jsonb"`
	SHA256         string         `bun:"sha256,notnull"`
	MD5            string         `bun:"md5,notnull"`
	Blake2b256     string         `bun:"blake2b_256,notnull"`
	SizeBytes      int64          `bun:"size_bytes,notnull"`
	RequiresPython string         `bun:"requires_python,notnull,default:''"`
	UploadTime     time.Time      `bun:"upload_time,notnull,default:now()"`
	HasMetadata    bool           `bun:"has_metadata,notnull,default:false"`
	MetadataSHA256 string         `bun:"metadata_sha256,notnull,default:''"`
	// ProvenanceSHA256 is the key of the stored attestations, "" for none.
	ProvenanceSHA256 string     `bun:"provenance_sha256,notnull,default:''"`
	UploadedBy       string     `bun:"uploaded_by,notnull,default:''"`
	State            string     `bun:"state,notnull"`
	PendingSince     *time.Time `bun:"pending_since"`
	RemovedAt        *time.Time `bun:"removed_at"`
	RemovedBy        string     `bun:"removed_by,notnull,default:''"`
	CreatedAt        time.Time  `bun:"created_at,notnull,default:now()"`
}

func (f dbFile) toDomain(canonicalVersion string) pypipackage.File {
	return pypipackage.File{
		ID:               f.ID,
		ReleaseID:        f.ReleaseID,
		Version:          f.Version,
		CanonicalVersion: canonicalVersion,
		Filename:         f.Filename,
		FileType:         f.FileType,
		PyVersion:        f.PyVersion,
		Metadata:         f.Metadata,
		SHA256:           f.SHA256,
		MD5:              f.MD5,
		Blake2b256:       f.Blake2b256,
		SizeBytes:        f.SizeBytes,
		RequiresPython:   f.RequiresPython,
		UploadTime:       f.UploadTime,
		HasMetadata:      f.HasMetadata,
		MetadataSHA256:   f.MetadataSHA256,
		ProvenanceSHA256: f.ProvenanceSHA256,
		UploadedBy:       f.UploadedBy,
		State:            f.State,
		PendingSince:     f.PendingSince,
		RemovedAt:        f.RemovedAt,
		RemovedBy:        f.RemovedBy,
		CreatedAt:        f.CreatedAt,
	}
}

// fileRow is a file joined with its release's canonical version and yank
// flag.
type fileRow struct {
	dbFile       `bun:",extend"`
	Canonical    string `bun:"canonical_version"`
	Yanked       bool   `bun:"yanked"`
	YankedReason string `bun:"yanked_reason"`
}

func (r fileRow) toDomain() pypipackage.File {
	f := r.dbFile.toDomain(r.Canonical)
	f.Yanked, f.YankedReason = r.Yanked, r.YankedReason
	return f
}

// Store implements pypipackage.Store against a *bun.DB opened with
// internal/db.Connect, after internal/db.Migrate has applied the schema.
type Store struct {
	db *bun.DB
}

// New wraps an already-connected, already-migrated database.
func New(database *bun.DB) *Store {
	return &Store{db: database}
}

func (s *Store) getPackageRow(ctx context.Context, db bun.IDB, tenantID, registryID, normalizedName string) (dbPackage, error) {
	var row dbPackage
	err := db.NewSelect().Model(&row).
		Where("tenant_id = ?", tenantID).
		Where("registry_id = ?", registryID).
		Where("normalized_name = ?", normalizedName).
		Scan(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return dbPackage{}, pypipackage.ErrNotFound
	}
	return row, err
}

func (s *Store) GetPackage(ctx context.Context, tenantID, registryID, normalizedName string) (pypipackage.Package, error) {
	row, err := s.getPackageRow(ctx, s.db, tenantID, registryID, normalizedName)
	if err != nil {
		return pypipackage.Package{}, err
	}
	return row.toDomain(), nil
}

// fileSelect selects files joined with their release's canonical version.
func fileSelect(db bun.IDB, rows *[]fileRow) *bun.SelectQuery {
	return db.NewSelect().Model(rows).
		ColumnExpr("f.*").
		ColumnExpr("r.canonical_version AS canonical_version").
		ColumnExpr("r.yanked AS yanked").
		ColumnExpr("r.yanked_reason AS yanked_reason").
		Join("JOIN pypi_releases AS r ON r.id = f.release_id")
}

func (s *Store) ListFiles(ctx context.Context, tenantID, registryID, normalizedName string) ([]pypipackage.File, error) {
	pkg, err := s.getPackageRow(ctx, s.db, tenantID, registryID, normalizedName)
	if err != nil {
		return nil, err
	}
	var rows []fileRow
	err = fileSelect(s.db, &rows).
		Where("f.package_id = ?", pkg.ID).
		Where("f.state = ?", pypipackage.StateReady).
		Order("f.created_at", "f.filename").
		Scan(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]pypipackage.File, len(rows))
	for i, r := range rows {
		out[i] = r.toDomain()
	}
	return out, nil
}

func (s *Store) GetFile(ctx context.Context, tenantID, registryID, normalizedName, filename string) (pypipackage.File, error) {
	pkg, err := s.getPackageRow(ctx, s.db, tenantID, registryID, normalizedName)
	if err != nil {
		return pypipackage.File{}, err
	}
	var rows []fileRow
	err = fileSelect(s.db, &rows).
		Where("f.package_id = ?", pkg.ID).
		Where("f.filename = ?", filename).
		Where("f.state = ?", pypipackage.StateReady).
		Limit(1).
		Scan(ctx)
	if err != nil {
		return pypipackage.File{}, err
	}
	if len(rows) == 0 {
		return pypipackage.File{}, pypipackage.ErrNotFound
	}
	return rows[0].toDomain(), nil
}

// lockPackage selects the package row for update inside tx, so every write to
// one project serializes. Every write takes it first, then the release row.
func lockPackage(ctx context.Context, tx bun.Tx, where func(*bun.SelectQuery) *bun.SelectQuery) (dbPackage, error) {
	var row dbPackage
	err := where(tx.NewSelect().Model(&row)).For("UPDATE").Scan(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return dbPackage{}, pypipackage.ErrNotFound
	}
	return row, err
}

func lockPackageByName(ctx context.Context, tx bun.Tx, tenantID, registryID, normalizedName string) (dbPackage, error) {
	return lockPackage(ctx, tx, func(q *bun.SelectQuery) *bun.SelectQuery {
		return q.Where("tenant_id = ?", tenantID).
			Where("registry_id = ?", registryID).
			Where("normalized_name = ?", normalizedName)
	})
}

func lockPackageByID(ctx context.Context, tx bun.Tx, id string) (dbPackage, error) {
	return lockPackage(ctx, tx, func(q *bun.SelectQuery) *bun.SelectQuery { return q.Where("id = ?", id) })
}

// PutFile claims, writes and publishes in three steps — see
// pypipackage.Store.
func (s *Store) PutFile(ctx context.Context, tenantID, registryID, normalizedName, displayName string, f pypipackage.File, store func(ctx context.Context) error) (pypipackage.Package, pypipackage.File, error) {
	claim, pkg, existing, err := s.claimFile(ctx, tenantID, registryID, normalizedName, displayName, f)
	if err != nil {
		if existing != nil {
			return pypipackage.Package{}, existing.toDomain(f.CanonicalVersion), err
		}
		return pypipackage.Package{}, pypipackage.File{}, err
	}
	if err := store(ctx); err != nil {
		s.abandonClaim(context.WithoutCancel(ctx), claim)
		return pypipackage.Package{}, pypipackage.File{}, err
	}
	// A failure from here on leaves the pending claim and the content.
	var ready dbFile
	releaseRemoved := false
	err = s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		releaseRemoved = false
		pkgRow, err := lockPackageByID(ctx, tx, claim.PackageID)
		if err != nil {
			return err
		}
		pkg = pkgRow
		var rel dbRelease
		if err := tx.NewSelect().Model(&rel).Where("id = ?", claim.ReleaseID).For("UPDATE").Scan(ctx); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return pypipackage.ErrClaimLost
			}
			return err
		}
		next := pypipackage.StateReady
		if rel.State != pypipackage.ReleaseActive {
			// The release was removed while the content was being written:
			// the file must not appear behind the removal.
			next = pypipackage.StateRemoved
			releaseRemoved = true
		}
		q := tx.NewUpdate().Model(&ready).
			Set("state = ?", next).
			Set("pending_since = NULL").
			Where("id = ?", claim.ID).
			Where("state = ?", pypipackage.StatePending).
			Returning("*")
		if releaseRemoved {
			q = q.Set("removed_at = now()").Set("removed_by = ?", "release removed during upload")
		}
		res, err := q.Exec(ctx)
		if err != nil {
			return err
		}
		if n, err := res.RowsAffected(); err != nil {
			return err
		} else if n == 0 {
			return pypipackage.ErrClaimLost
		}
		return bumpRevision(ctx, tx, pkg.ID)
	})
	if err != nil {
		return pypipackage.Package{}, pypipackage.File{}, err
	}
	if releaseRemoved {
		return pypipackage.Package{}, pypipackage.File{}, pypipackage.ErrReleaseRemoved
	}
	return pkg.toDomain(), ready.toDomain(f.CanonicalVersion), nil
}

// claimFile is the first step of PutFile: find-or-create the project and
// release rows, lock them, decide what an existing row of the same
// filename means, and insert f as pending, all in one short transaction.
// When the answer is ErrFileIdentical, existing is the file already there.
func (s *Store) claimFile(ctx context.Context, tenantID, registryID, normalizedName, displayName string, f pypipackage.File) (claim dbFile, pkg dbPackage, existing *dbFile, err error) {
	err = s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		existing = nil
		newPkg := dbPackage{TenantID: tenantID, RegistryID: registryID, NormalizedName: normalizedName, DisplayName: displayName}
		if _, err := tx.NewInsert().Model(&newPkg).On("CONFLICT (registry_id, normalized_name) DO NOTHING").Exec(ctx); err != nil {
			return err
		}
		var err error
		if pkg, err = lockPackageByName(ctx, tx, tenantID, registryID, normalizedName); err != nil {
			return err
		}

		// An existing row of this filename decides first, whatever state its
		// release is in: a removed file's name is never reused.
		var prev dbFile
		err = tx.NewSelect().Model(&prev).
			Where("package_id = ?", pkg.ID).
			Where("filename = ?", f.Filename).
			Scan(ctx)
		switch {
		case err == nil:
			switch prev.State {
			case pypipackage.StateReady:
				existing = &prev
				if prev.SHA256 == f.SHA256 {
					return pypipackage.ErrFileIdentical
				}
				return pypipackage.ErrFileExists
			case pypipackage.StatePending:
				return pypipackage.ErrFilePending
			default:
				return pypipackage.ErrFileRemoved
			}
		case !errors.Is(err, sql.ErrNoRows):
			return err
		}

		newRel := dbRelease{
			TenantID: tenantID, RegistryID: registryID, PackageID: pkg.ID,
			Version: f.Version, CanonicalVersion: f.CanonicalVersion, State: pypipackage.ReleaseActive,
		}
		if _, err := tx.NewInsert().Model(&newRel).On("CONFLICT (package_id, canonical_version) DO NOTHING").Exec(ctx); err != nil {
			return err
		}
		var rel dbRelease
		if err := tx.NewSelect().Model(&rel).
			Where("package_id = ?", pkg.ID).
			Where("canonical_version = ?", f.CanonicalVersion).
			For("UPDATE").Scan(ctx); err != nil {
			return err
		}
		if rel.State != pypipackage.ReleaseActive {
			return pypipackage.ErrReleaseRemoved
		}
		tombstoned, err := tombstonespg.IsTombstoned(ctx, tx, tenantID, registryID, registries.PyPI, normalizedName, f.Version)
		if err != nil {
			return err
		}
		if tombstoned {
			return pypipackage.ErrReleaseRemoved
		}
		if f.FileType == pypipackage.FileTypeSdist {
			n, err := tx.NewSelect().Model((*dbFile)(nil)).
				Where("release_id = ?", rel.ID).
				Where("filetype = ?", pypipackage.FileTypeSdist).
				Where("state IN (?, ?)", pypipackage.StatePending, pypipackage.StateReady).
				Count(ctx)
			if err != nil {
				return err
			}
			if n > 0 {
				return pypipackage.ErrSdistExists
			}
		}

		now := time.Now()
		claim = dbFile{
			TenantID:       tenantID,
			RegistryID:     registryID,
			PackageID:      pkg.ID,
			ReleaseID:      rel.ID,
			Version:        f.Version,
			Filename:       f.Filename,
			FileType:       f.FileType,
			PyVersion:      f.PyVersion,
			Metadata:       f.Metadata,
			SHA256:         f.SHA256,
			MD5:            f.MD5,
			Blake2b256:     f.Blake2b256,
			SizeBytes:      f.SizeBytes,
			RequiresPython: f.RequiresPython,
			HasMetadata:    f.HasMetadata,
			MetadataSHA256: f.MetadataSHA256,

			ProvenanceSHA256: f.ProvenanceSHA256,
			UploadedBy:       f.UploadedBy,
			State:            pypipackage.StatePending,
			PendingSince:     &now,
		}
		if !f.UploadTime.IsZero() {
			claim.UploadTime = f.UploadTime
		}
		if claim.Metadata == nil {
			claim.Metadata = map[string]any{}
		}
		_, err = tx.NewInsert().Model(&claim).Returning("*").Exec(ctx)
		return err
	})
	return claim, pkg, existing, err
}

// abandonClaim deletes the pending row of an upload whose content could not
// be written, and the release and project rows too when nothing else is left
// in them, so a failed first upload does not leave the name owned. The
// content is never touched: its key may be shared with another file.
func (s *Store) abandonClaim(ctx context.Context, claim dbFile) {
	err := s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		if _, err := lockPackageByID(ctx, tx, claim.PackageID); err != nil {
			if errors.Is(err, pypipackage.ErrNotFound) {
				return nil
			}
			return err
		}
		if _, err := tx.NewDelete().Model((*dbFile)(nil)).
			Where("id = ?", claim.ID).Where("state = ?", pypipackage.StatePending).Exec(ctx); err != nil {
			return err
		}
		if _, err := tx.NewDelete().Model((*dbRelease)(nil)).
			Where("id = ?", claim.ReleaseID).
			Where("NOT EXISTS (SELECT 1 FROM pypi_package_files WHERE release_id = ?)", claim.ReleaseID).
			Exec(ctx); err != nil {
			return err
		}
		_, err := tx.NewDelete().Model((*dbPackage)(nil)).
			Where("id = ?", claim.PackageID).
			Where("NOT EXISTS (SELECT 1 FROM pypi_releases WHERE package_id = ?)", claim.PackageID).
			Exec(ctx)
		return err
	})
	if err != nil {
		slog.WarnContext(ctx, "pypi upload: abandon claim failed", "file_id", claim.ID, "err", err)
	}
}

func (s *Store) RemoveRelease(ctx context.Context, tenantID, registryID, normalizedName, version, by, reason string) (int, error) {
	key, err := tombstones.CanonicalVersion(registries.PyPI, version)
	if err != nil {
		return 0, pypipackage.ErrNotFound
	}
	removed := 0
	err = s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		pkg, err := lockPackageByName(ctx, tx, tenantID, registryID, normalizedName)
		if err != nil {
			return err
		}
		var rel dbRelease
		err = tx.NewSelect().Model(&rel).
			Where("package_id = ?", pkg.ID).
			Where("canonical_version = ?", key).
			Where("state = ?", pypipackage.ReleaseActive).
			For("UPDATE").Scan(ctx)
		if errors.Is(err, sql.ErrNoRows) {
			return pypipackage.ErrNotFound
		}
		if err != nil {
			return err
		}
		if _, err := tx.NewUpdate().Model(&rel).
			Set("state = ?", pypipackage.ReleaseRemoved).
			Set("removed_at = now()").
			Set("removed_by = ?", by).
			Set("updated_at = now()").
			Where("id = ?", rel.ID).Exec(ctx); err != nil {
			return err
		}
		res, err := tx.NewUpdate().Model((*dbFile)(nil)).
			Set("state = ?", pypipackage.StateRemoved).
			Set("removed_at = now()").
			Set("removed_by = ?", by).
			Where("release_id = ?", rel.ID).
			Where("state = ?", pypipackage.StateReady).
			Exec(ctx)
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		if err != nil {
			return err
		}
		removed = int(n)
		if err := bumpRevision(ctx, tx, pkg.ID); err != nil {
			return err
		}
		_, _, err = tombstonespg.Add(ctx, tx, tenantID, registryID, registries.PyPI, normalizedName, rel.Version, tombstones.KindRemoved, reason, by)
		return err
	})
	return removed, err
}

// bumpRevision records a write to the project, inside the transaction that
// holds its row lock.
func bumpRevision(ctx context.Context, tx bun.Tx, packageID string) error {
	_, err := tx.NewUpdate().Model((*dbPackage)(nil)).
		Set("revision = revision + 1").
		Set("updated_at = now()").
		Where("id = ?", packageID).Exec(ctx)
	return err
}

func (s *Store) ListPackages(ctx context.Context, tenantID, registryID string) ([]pypipackage.Package, error) {
	var rows []dbPackage
	err := s.db.NewSelect().Model(&rows).
		Where("tenant_id = ?", tenantID).
		Where("registry_id = ?", registryID).
		Order("normalized_name").
		Scan(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]pypipackage.Package, len(rows))
	for i, r := range rows {
		out[i] = r.toDomain()
	}
	return out, nil
}

func (s *Store) SetYanked(ctx context.Context, tenantID, registryID, normalizedName, version string, yanked bool, reason, by string) (pypipackage.Release, bool, error) {
	key, err := tombstones.CanonicalVersion(registries.PyPI, version)
	if err != nil {
		return pypipackage.Release{}, false, pypipackage.ErrNotFound
	}
	var out pypipackage.Release
	changed := false
	err = s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		changed = false
		pkg, err := lockPackageByName(ctx, tx, tenantID, registryID, normalizedName)
		if err != nil {
			return err
		}
		var rel dbRelease
		err = tx.NewSelect().Model(&rel).
			Where("package_id = ?", pkg.ID).
			Where("canonical_version = ?", key).
			Where("state = ?", pypipackage.ReleaseActive).
			For("UPDATE").Scan(ctx)
		if errors.Is(err, sql.ErrNoRows) {
			return pypipackage.ErrNotFound
		}
		if err != nil {
			return err
		}
		out = rel.toDomain()
		if !yanked {
			reason = ""
		}
		if rel.Yanked == yanked && rel.YankedReason == reason {
			return nil
		}
		changed = true
		q := tx.NewUpdate().Model((*dbRelease)(nil)).
			Set("yanked = ?", yanked).
			Set("yanked_reason = ?", reason).
			Set("updated_at = now()").
			Where("id = ?", rel.ID)
		if yanked {
			q = q.Set("yanked_at = now()").Set("yanked_by = ?", by)
		} else {
			q = q.Set("yanked_at = NULL").Set("yanked_by = ''")
		}
		if _, err := q.Exec(ctx); err != nil {
			return err
		}
		if err := bumpRevision(ctx, tx, pkg.ID); err != nil {
			return err
		}
		var updated dbRelease // not rel: a NULL does not reset a pointer that is already set
		if err := tx.NewSelect().Model(&updated).Where("id = ?", rel.ID).Scan(ctx); err != nil {
			return err
		}
		out = updated.toDomain()
		return nil
	})
	if err != nil {
		return pypipackage.Release{}, false, err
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

var _ pypipackage.Store = (*Store)(nil)
