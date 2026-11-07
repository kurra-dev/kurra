// Package postgres is the PostgreSQL implementation of aptpackage.Store, built
// on bun (github.com/uptrace/bun).
package postgres

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"time"

	"github.com/uptrace/bun"

	"github.com/kurra-dev/kurra/internal/aptpackage"
	"github.com/kurra-dev/kurra/internal/debfile"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	tombstonespg "github.com/kurra-dev/kurra/internal/tombstones/postgres"
)

type dbPackage struct {
	bun.BaseModel `bun:"table:apt_packages,alias:p"`

	ID          string     `bun:"id,pk,type:uuid,default:gen_random_uuid()"`
	TenantID    string     `bun:"tenant_id,notnull"`
	RegistryID  string     `bun:"registry_id,notnull"`
	Name        string     `bun:"name,notnull"`
	Version     string     `bun:"version,notnull"`
	FileVersion string     `bun:"file_version,notnull"`
	Arch        string     `bun:"arch,notnull"`
	VersionKey  string     `bun:"version_key,notnull"`
	Source      string     `bun:"source,notnull"`
	Control     string     `bun:"control,notnull"`
	SHA256      string     `bun:"sha256,notnull"`
	SHA512      string     `bun:"sha512,notnull"`
	MD5         string     `bun:"md5,notnull"`
	SizeBytes   int64      `bun:"size_bytes,notnull"`
	PublishedBy string     `bun:"published_by,notnull"`
	CreatedAt   time.Time  `bun:"created_at,notnull,default:now()"`
	RemovedAt   *time.Time `bun:"removed_at"`
	RemovedBy   string     `bun:"removed_by,notnull"`
	PurgedAt    *time.Time `bun:"purged_at"`
	// Component is read by ListListed's join and is not a column of the table.
	Component string `bun:"component,scanonly"`
}

func (p dbPackage) toDomain() aptpackage.Package {
	return aptpackage.Package{
		ID: p.ID, TenantID: p.TenantID, RegistryID: p.RegistryID,
		Name: p.Name, Version: p.Version, FileVersion: p.FileVersion, Arch: p.Arch, VersionKey: p.VersionKey,
		Source: p.Source, Control: p.Control, SHA256: p.SHA256, SHA512: p.SHA512, MD5: p.MD5,
		SizeBytes: p.SizeBytes, PublishedBy: p.PublishedBy, CreatedAt: p.CreatedAt,
		RemovedAt: p.RemovedAt, RemovedBy: p.RemovedBy, PurgedAt: p.PurgedAt,
	}
}

type dbSuite struct {
	bun.BaseModel `bun:"table:apt_suites,alias:s"`

	RegistryID string    `bun:"registry_id,pk,type:uuid"`
	Suite      string    `bun:"suite,pk"`
	TenantID   string    `bun:"tenant_id,notnull"`
	Generation int64     `bun:"generation,notnull"`
	UpdatedAt  time.Time `bun:"updated_at,notnull,default:now()"`
}

type dbMember struct {
	bun.BaseModel `bun:"table:apt_suite_packages,alias:m"`

	RegistryID   string     `bun:"registry_id,pk,type:uuid"`
	Suite        string     `bun:"suite,pk"`
	PackageID    string     `bun:"package_id,pk,type:uuid"`
	TenantID     string     `bun:"tenant_id,notnull"`
	Component    string     `bun:"component,notnull"`
	CreatedAt    time.Time  `bun:"created_at,notnull,default:now()"`
	SupersededAt *time.Time `bun:"superseded_at"`
}

type dbSnapshot struct {
	bun.BaseModel `bun:"table:apt_snapshots,alias:sn"`

	ID              string                 `bun:"id,pk,type:uuid,default:gen_random_uuid()"`
	TenantID        string                 `bun:"tenant_id,notnull"`
	RegistryID      string                 `bun:"registry_id,notnull"`
	Suite           string                 `bun:"suite,notnull"`
	Revision        int64                  `bun:"revision,notnull"`
	BuiltGeneration int64                  `bun:"built_generation,notnull"`
	BuiltBlocks     string                 `bun:"built_blocks,notnull"`
	State           string                 `bun:"state,notnull"`
	Release         []byte                 `bun:"release,notnull"`
	ReleaseSHA256   string                 `bun:"release_sha256,notnull"`
	ReleaseDate     time.Time              `bun:"release_date,notnull"`
	ValidUntil      *time.Time             `bun:"valid_until"`
	Files           []aptpackage.IndexFile `bun:"files,type:jsonb,notnull"`
	ReleaseGPG      []byte                 `bun:"release_gpg"`
	InRelease       []byte                 `bun:"in_release"`
	SignedBy        string                 `bun:"signed_by,notnull"`
	CreatedAt       time.Time              `bun:"created_at,notnull,default:now()"`
	ActivatedAt     *time.Time             `bun:"activated_at"`
}

func (s dbSnapshot) toDomain() aptpackage.Snapshot {
	return aptpackage.Snapshot{
		ID: s.ID, TenantID: s.TenantID, RegistryID: s.RegistryID, Suite: s.Suite, Revision: s.Revision,
		BuiltGeneration: s.BuiltGeneration, BuiltBlocks: s.BuiltBlocks, State: s.State, Release: s.Release, ReleaseSHA256: s.ReleaseSHA256,
		Date: s.ReleaseDate, ValidUntil: s.ValidUntil, Files: s.Files,
		ReleaseGPG: s.ReleaseGPG, InRelease: s.InRelease, SignedBy: s.SignedBy,
		CreatedAt: s.CreatedAt, ActivatedAt: s.ActivatedAt,
	}
}

// Store implements aptpackage.Store against a *bun.DB opened with
// internal/db.Connect, after internal/db.Migrate has applied the schema.
type Store struct {
	db *bun.DB
}

// New wraps an already-connected, already-migrated database.
func New(database *bun.DB) *Store {
	return &Store{db: database}
}

func (s *Store) GetPackage(ctx context.Context, tenantID, registryID, name, fileVersion, arch string) (aptpackage.Package, error) {
	var row dbPackage
	err := s.db.NewSelect().Model(&row).
		Where("tenant_id = ?", tenantID).
		Where("registry_id = ?", registryID).
		Where("name = ?", name).
		Where("file_version = ?", fileVersion).
		Where("arch = ?", arch).
		Where("removed_at IS NULL").
		Scan(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return aptpackage.Package{}, aptpackage.ErrNotFound
	}
	if err != nil {
		return aptpackage.Package{}, err
	}
	return row.toDomain(), nil
}

// lockSuite creates the suite's row if it is missing and locks it for the
// rest of the transaction.
func lockSuite(ctx context.Context, tx bun.Tx, tenantID, registryID, suite string) error {
	if _, err := tx.NewInsert().Model(&dbSuite{RegistryID: registryID, Suite: suite, TenantID: tenantID}).
		On("CONFLICT (registry_id, suite) DO NOTHING").Exec(ctx); err != nil {
		return err
	}
	return tx.NewSelect().Model((*dbSuite)(nil)).Column("generation").
		Where("registry_id = ?", registryID).Where("suite = ?", suite).Where("tenant_id = ?", tenantID).
		For("UPDATE").Scan(ctx, new(int64))
}

func (s *Store) PublishPackage(ctx context.Context, tenantID, registryID, suite, component string, p aptpackage.Package) (aptpackage.Package, []string, error) {
	return s.PublishPackageChecked(ctx, tenantID, registryID, suite, component, p, nil)
}

func (s *Store) PublishPackageChecked(ctx context.Context, tenantID, registryID, suite, component string, p aptpackage.Package, present func(ctx context.Context) (bool, error)) (aptpackage.Package, []string, error) {
	var stored dbPackage
	var superseded []string
	err := s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		superseded = nil
		if present != nil {
			if err := lockContent(ctx, tx, registryID, false); err != nil {
				return err
			}
			ok, err := present(ctx)
			if err != nil {
				return err
			}
			if !ok {
				return aptpackage.ErrBlobMissing
			}
		}
		if err := lockSuite(ctx, tx, tenantID, registryID, suite); err != nil {
			return err
		}
		tombstoned, err := tombstonespg.IsTombstoned(ctx, tx, tenantID, registryID, ecosystem.Apt, p.Name, p.Version+"/"+p.Arch)
		if err != nil {
			return err
		}
		if tombstoned {
			return aptpackage.ErrPackageRemoved
		}

		row := dbPackage{
			TenantID: tenantID, RegistryID: registryID, Name: p.Name, Version: p.Version, FileVersion: p.FileVersion,
			Arch: p.Arch, VersionKey: p.VersionKey, Source: p.Source, Control: p.Control,
			SHA256: p.SHA256, SHA512: p.SHA512, MD5: p.MD5, SizeBytes: p.SizeBytes, PublishedBy: p.PublishedBy,
		}
		if _, err := tx.NewInsert().Model(&row).On("CONFLICT DO NOTHING").Exec(ctx); err != nil {
			return err
		}
		// Either the insert took, or the package exists already, possibly from
		// a concurrent upload that has just committed: read it back by either
		// of its two identities.
		err = tx.NewSelect().Model(&stored).
			Where("registry_id = ?", registryID).
			Where("name = ?", p.Name).
			Where("(version_key = ? OR (file_version = ? AND arch = ?))", p.VersionKey, p.FileVersion, p.Arch).
			Limit(1).Scan(ctx)
		if err != nil {
			return err
		}
		if stored.SHA256 != p.SHA256 || stored.VersionKey != p.VersionKey || stored.FileVersion != p.FileVersion {
			return aptpackage.ErrPackageExists
		}

		var listed []struct {
			PackageID string `bun:"package_id"`
			Version   string `bun:"version"`
		}
		if err := tx.NewSelect().
			TableExpr("apt_suite_packages AS m").
			ColumnExpr("m.package_id, p.version").
			Join("JOIN apt_packages AS p ON p.id = m.package_id").
			Where("m.registry_id = ?", registryID).Where("m.suite = ?", suite).
			Where("p.name = ?", p.Name).Where("p.arch = ?", p.Arch).
			Where("m.superseded_at IS NULL").
			Where("p.removed_at IS NULL").
			Scan(ctx, &listed); err != nil {
			return err
		}
		var older []string
		for _, l := range listed {
			if l.PackageID == stored.ID {
				return aptpackage.ErrPackageExists
			}
			if debfile.CompareVersions(l.Version, p.Version) >= 0 {
				return &aptpackage.NewerListedError{Suite: suite, Version: l.Version}
			}
			older = append(older, l.PackageID)
			superseded = append(superseded, l.Version)
		}
		// A member row that exists but is superseded means this very package
		// was listed before and replaced by a newer one, so it cannot return.
		exists, err := tx.NewSelect().Model((*dbMember)(nil)).
			Where("registry_id = ?", registryID).Where("suite = ?", suite).Where("package_id = ?", stored.ID).
			Exists(ctx)
		if err != nil {
			return err
		}
		if exists {
			return aptpackage.ErrPackageExists
		}

		if _, err := tx.NewInsert().Model(&dbMember{
			RegistryID: registryID, Suite: suite, PackageID: stored.ID, TenantID: tenantID, Component: component,
		}).Exec(ctx); err != nil {
			return err
		}
		if len(older) > 0 {
			if _, err := tx.NewUpdate().Model((*dbMember)(nil)).
				Set("superseded_at = now()").
				Where("registry_id = ?", registryID).Where("suite = ?", suite).
				Where("package_id IN (?)", bun.List(older)).
				Exec(ctx); err != nil {
				return err
			}
		}
		_, err = tx.NewUpdate().Model((*dbSuite)(nil)).
			Set("generation = generation + 1").Set("updated_at = now()").
			Where("registry_id = ?", registryID).Where("suite = ?", suite).
			Exec(ctx)
		return err
	})
	if err != nil {
		return aptpackage.Package{}, nil, err
	}
	return stored.toDomain(), superseded, nil
}

func (s *Store) ListListed(ctx context.Context, tenantID, registryID, suite string) ([]aptpackage.Listed, error) {
	return s.listSuite(ctx, tenantID, registryID, suite, false)
}

func (s *Store) ListMembers(ctx context.Context, tenantID, registryID, suite string) ([]aptpackage.Listed, error) {
	return s.listSuite(ctx, tenantID, registryID, suite, true)
}

func (s *Store) listSuite(ctx context.Context, tenantID, registryID, suite string, superseded bool) ([]aptpackage.Listed, error) {
	var rows []dbPackage
	q := s.db.NewSelect().Model(&rows).
		ColumnExpr("p.*").
		ColumnExpr("m.component").
		Join("JOIN apt_suite_packages AS m ON m.package_id = p.id").
		Where("m.tenant_id = ?", tenantID).
		Where("m.registry_id = ?", registryID).
		Where("m.suite = ?", suite).
		Where("p.removed_at IS NULL")
	if !superseded {
		q = q.Where("m.superseded_at IS NULL")
	}
	if err := q.Order("p.name", "p.arch", "m.component", "p.id").Scan(ctx); err != nil {
		return nil, err
	}
	out := make([]aptpackage.Listed, len(rows))
	for i, r := range rows {
		out[i] = aptpackage.Listed{Package: r.toDomain(), Component: r.Component}
	}
	return out, nil
}

func (s *Store) ListSuites(ctx context.Context, tenantID, registryID string) ([]aptpackage.Suite, error) {
	var rows []dbSuite
	if err := s.db.NewSelect().Model(&rows).
		Where("tenant_id = ?", tenantID).Where("registry_id = ?", registryID).
		Order("suite").Scan(ctx); err != nil {
		return nil, err
	}
	out := make([]aptpackage.Suite, len(rows))
	for i, r := range rows {
		out[i] = aptpackage.Suite{Name: r.Suite, Generation: r.Generation}
	}
	return out, nil
}

func (s *Store) GetSuite(ctx context.Context, tenantID, registryID, suite string) (aptpackage.Suite, error) {
	var row dbSuite
	err := s.db.NewSelect().Model(&row).
		Where("tenant_id = ?", tenantID).Where("registry_id = ?", registryID).Where("suite = ?", suite).
		Scan(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return aptpackage.Suite{}, aptpackage.ErrNotFound
	}
	if err != nil {
		return aptpackage.Suite{}, err
	}
	return aptpackage.Suite{Name: row.Suite, Generation: row.Generation}, nil
}

func (s *Store) SaveSnapshot(ctx context.Context, tenantID, registryID, suite string, ns aptpackage.NewSnapshot) (aptpackage.Snapshot, bool, error) {
	var saved dbSnapshot
	created := false
	err := s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		created = false
		var gen int64
		err := tx.NewSelect().Model((*dbSuite)(nil)).Column("generation").
			Where("registry_id = ?", registryID).Where("suite = ?", suite).Where("tenant_id = ?", tenantID).
			For("UPDATE").Scan(ctx, &gen)
		if errors.Is(err, sql.ErrNoRows) {
			return aptpackage.ErrNotFound
		}
		if err != nil {
			return err
		}
		var covered, newest int64
		var newestDate time.Time
		var latest []struct {
			Revision        int64     `bun:"revision"`
			BuiltGeneration int64     `bun:"built_generation"`
			ReleaseDate     time.Time `bun:"release_date"`
		}
		if err := tx.NewSelect().Model((*dbSnapshot)(nil)).
			Column("revision", "built_generation", "release_date").
			Where("registry_id = ?", registryID).Where("suite = ?", suite).
			Order("revision DESC").Scan(ctx, &latest); err != nil {
			return err
		}
		covered = -1
		for _, l := range latest {
			covered = max(covered, l.BuiltGeneration)
			if l.Revision > newest {
				newest = l.Revision
			}
			if l.ReleaseDate.After(newestDate) {
				newestDate = l.ReleaseDate
			}
		}
		if ns.Refresh {
			if newest != ns.AfterRevision {
				return nil
			}
		} else if covered >= ns.BuiltGeneration {
			return nil
		}
		revision := newest + 1
		built, err := ns.Build(revision, newestDate)
		if err != nil {
			return err
		}

		retire := []string{aptpackage.SnapshotPending}
		status := aptpackage.SnapshotActive
		if ns.Pending {
			status = aptpackage.SnapshotPending
		} else {
			retire = append(retire, aptpackage.SnapshotActive)
		}
		if _, err := tx.NewUpdate().Model((*dbSnapshot)(nil)).
			Set("state = ?", aptpackage.SnapshotRetired).
			Where("registry_id = ?", registryID).Where("suite = ?", suite).
			Where("state IN (?)", bun.List(retire)).
			Exec(ctx); err != nil {
			return err
		}
		sum := sha256.Sum256(built.Release)
		files := built.Files
		if files == nil {
			files = []aptpackage.IndexFile{}
		}
		saved = dbSnapshot{
			TenantID: tenantID, RegistryID: registryID, Suite: suite, Revision: revision, BuiltGeneration: ns.BuiltGeneration,
			BuiltBlocks: ns.BuiltBlocks, State: status, Release: built.Release, ReleaseSHA256: hex.EncodeToString(sum[:]),
			ReleaseDate: built.Date, ValidUntil: built.ValidUntil, Files: files,
		}
		if status == aptpackage.SnapshotActive {
			now := time.Now()
			saved.ActivatedAt = &now
		}
		if _, err := tx.NewInsert().Model(&saved).Returning("*").Exec(ctx); err != nil {
			return err
		}
		created = true
		return nil
	})
	if err != nil || !created {
		return aptpackage.Snapshot{}, false, err
	}
	return saved.toDomain(), true, nil
}

func (s *Store) snapshotWhere(ctx context.Context, tenantID, registryID, suite string, q func(*bun.SelectQuery) *bun.SelectQuery) (aptpackage.Snapshot, error) {
	var row dbSnapshot
	err := q(s.db.NewSelect().Model(&row).
		Where("tenant_id = ?", tenantID).Where("registry_id = ?", registryID).Where("suite = ?", suite)).
		Scan(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return aptpackage.Snapshot{}, aptpackage.ErrNotFound
	}
	if err != nil {
		return aptpackage.Snapshot{}, err
	}
	return row.toDomain(), nil
}

func (s *Store) LatestSnapshot(ctx context.Context, tenantID, registryID, suite string) (aptpackage.Snapshot, error) {
	return s.snapshotWhere(ctx, tenantID, registryID, suite, func(q *bun.SelectQuery) *bun.SelectQuery {
		return q.Order("revision DESC").Limit(1)
	})
}

func (s *Store) ActiveSnapshot(ctx context.Context, tenantID, registryID, suite string) (aptpackage.Snapshot, error) {
	return s.snapshotWhere(ctx, tenantID, registryID, suite, func(q *bun.SelectQuery) *bun.SelectQuery {
		return q.Where("state = ?", aptpackage.SnapshotActive)
	})
}

func (s *Store) PendingSnapshot(ctx context.Context, tenantID, registryID, suite string) (aptpackage.Snapshot, error) {
	return s.snapshotWhere(ctx, tenantID, registryID, suite, func(q *bun.SelectQuery) *bun.SelectQuery {
		return q.Where("state = ?", aptpackage.SnapshotPending)
	})
}

func (s *Store) RecentSnapshots(ctx context.Context, tenantID, registryID, suite string, limit int) ([]aptpackage.Snapshot, error) {
	var rows []dbSnapshot
	if err := s.db.NewSelect().Model(&rows).
		Where("tenant_id = ?", tenantID).Where("registry_id = ?", registryID).Where("suite = ?", suite).
		Order("revision DESC").Limit(limit).Scan(ctx); err != nil {
		return nil, err
	}
	out := make([]aptpackage.Snapshot, len(rows))
	for i, r := range rows {
		out[i] = r.toDomain()
	}
	return out, nil
}

func (s *Store) ActivatePending(ctx context.Context, tenantID, registryID, suite string, revision int64, releaseGPG, inRelease []byte, signedBy string) (aptpackage.Snapshot, error) {
	var activated dbSnapshot
	err := s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		err := tx.NewSelect().Model((*dbSuite)(nil)).Column("generation").
			Where("registry_id = ?", registryID).Where("suite = ?", suite).Where("tenant_id = ?", tenantID).
			For("UPDATE").Scan(ctx, new(int64))
		if errors.Is(err, sql.ErrNoRows) {
			return aptpackage.ErrNoPending
		}
		if err != nil {
			return err
		}
		var pending dbSnapshot
		err = tx.NewSelect().Model(&pending).
			Where("registry_id = ?", registryID).Where("suite = ?", suite).Where("state = ?", aptpackage.SnapshotPending).
			Scan(ctx)
		if errors.Is(err, sql.ErrNoRows) {
			return aptpackage.ErrNoPending
		}
		if err != nil {
			return err
		}
		if pending.Revision != revision {
			return aptpackage.ErrStalePending
		}
		if _, err := tx.NewUpdate().Model((*dbSnapshot)(nil)).
			Set("state = ?", aptpackage.SnapshotRetired).
			Where("registry_id = ?", registryID).Where("suite = ?", suite).Where("state = ?", aptpackage.SnapshotActive).
			Exec(ctx); err != nil {
			return err
		}
		_, err = tx.NewUpdate().Model(&activated).
			Set("state = ?", aptpackage.SnapshotActive).
			Set("release_gpg = ?", nilIfEmpty(releaseGPG)).
			Set("in_release = ?", nilIfEmpty(inRelease)).
			Set("signed_by = ?", signedBy).
			Set("activated_at = now()").
			Where("id = ?", pending.ID).
			Returning("*").
			Exec(ctx)
		return err
	})
	if err != nil {
		return aptpackage.Snapshot{}, err
	}
	return activated.toDomain(), nil
}

func nilIfEmpty(b []byte) []byte {
	if len(b) == 0 {
		return nil
	}
	return b
}

func (s *Store) DeleteRegistryRows(ctx context.Context, tenantID, registryID string) (int, error) {
	total := 0
	// Suites cascade to their listings and snapshots, packages to their
	// listings; deleting suites first keeps the order independent of the
	// cascade.
	for _, model := range []any{(*dbMember)(nil), (*dbSnapshot)(nil), (*dbSuite)(nil), (*dbPackage)(nil)} {
		res, err := s.db.NewDelete().Model(model).
			Where("tenant_id = ?", tenantID).
			Where("registry_id = ?", registryID).
			Exec(ctx)
		if err != nil {
			return total, err
		}
		n, err := res.RowsAffected()
		if err != nil {
			return total, err
		}
		total += int(n)
	}
	return total, nil
}

var _ aptpackage.Store = (*Store)(nil)
