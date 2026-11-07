// Package postgres is the PostgreSQL implementation of rpmpackage.Store,
// built on bun (github.com/uptrace/bun).
package postgres

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"time"

	"github.com/uptrace/bun"

	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/rpmpackage"
	tombstonespg "github.com/kurra-dev/kurra/internal/tombstones/postgres"
)

type dbPackage struct {
	bun.BaseModel `bun:"table:rpm_packages,alias:p"`

	ID            string    `bun:"id,pk,type:uuid,default:gen_random_uuid()"`
	TenantID      string    `bun:"tenant_id,notnull"`
	RegistryID    string    `bun:"registry_id,notnull"`
	Name          string    `bun:"name,notnull"`
	Epoch         int       `bun:"epoch,notnull"`
	Version       string    `bun:"version,notnull"`
	Release       string    `bun:"release,notnull"`
	Arch          string    `bun:"arch,notnull"`
	VersionKey    string    `bun:"version_key,notnull"`
	Summary       string    `bun:"summary,notnull"`
	Description   string    `bun:"description,notnull"`
	License       string    `bun:"license,notnull"`
	Vendor        string    `bun:"vendor,notnull"`
	Packager      string    `bun:"packager,notnull"`
	URL           string    `bun:"url,notnull"`
	SourceRPM     string    `bun:"source_rpm,notnull"`
	BuildTime     time.Time `bun:"build_time,nullzero"`
	SizeInstalled int64     `bun:"size_installed,notnull"`
	ArchiveSize   int64     `bun:"archive_size,notnull"`
	HeaderStart   int64     `bun:"header_start,notnull"`
	HeaderEnd     int64     `bun:"header_end,notnull"`

	Provides    []rpmpackage.Dependency     `bun:"provides,type:jsonb,notnull"`
	Requires    []rpmpackage.Dependency     `bun:"requires,type:jsonb,notnull"`
	Conflicts   []rpmpackage.Dependency     `bun:"conflicts,type:jsonb,notnull"`
	Obsoletes   []rpmpackage.Dependency     `bun:"obsoletes,type:jsonb,notnull"`
	Recommends  []rpmpackage.Dependency     `bun:"recommends,type:jsonb,notnull"`
	Suggests    []rpmpackage.Dependency     `bun:"suggests,type:jsonb,notnull"`
	Supplements []rpmpackage.Dependency     `bun:"supplements,type:jsonb,notnull"`
	Enhances    []rpmpackage.Dependency     `bun:"enhances,type:jsonb,notnull"`
	Files       []rpmpackage.File           `bun:"files,type:jsonb,notnull"`
	Changelog   []rpmpackage.ChangelogEntry `bun:"changelog,type:jsonb,notnull"`

	ContentDigest string     `bun:"content_digest,notnull"`
	SizeBytes     int64      `bun:"size_bytes,notnull"`
	SignedBy      string     `bun:"signed_by,notnull"`
	PublishedBy   string     `bun:"published_by,notnull"`
	State         string     `bun:"state,notnull,default:'ready'"`
	PendingSince  *time.Time `bun:"pending_since"`
	RemovedAt     *time.Time `bun:"removed_at"`
	RemovedBy     string     `bun:"removed_by,notnull"`
	CreatedAt     time.Time  `bun:"created_at,notnull,default:now()"`
}

// deps and the other list helpers keep a nil list from being written as a
// JSON null in a NOT NULL column.
func deps(d []rpmpackage.Dependency) []rpmpackage.Dependency {
	if d == nil {
		return []rpmpackage.Dependency{}
	}
	return d
}

func fromDomain(tenantID, registryID string, p rpmpackage.Package) dbPackage {
	files, changelog := p.Files, p.Changelog
	if files == nil {
		files = []rpmpackage.File{}
	}
	if changelog == nil {
		changelog = []rpmpackage.ChangelogEntry{}
	}
	return dbPackage{
		TenantID: tenantID, RegistryID: registryID,
		Name: p.Name, Epoch: p.Epoch, Version: p.Version, Release: p.Release, Arch: p.Arch, VersionKey: p.VersionKey,
		Summary: p.Summary, Description: p.Description, License: p.License,
		Vendor: p.Vendor, Packager: p.Packager, URL: p.URL, SourceRPM: p.SourceRPM,
		BuildTime: p.BuildTime, SizeInstalled: p.SizeInstalled, ArchiveSize: p.ArchiveSize,
		HeaderStart: p.HeaderStart, HeaderEnd: p.HeaderEnd,
		Provides: deps(p.Provides), Requires: deps(p.Requires), Conflicts: deps(p.Conflicts), Obsoletes: deps(p.Obsoletes),
		Recommends: deps(p.Recommends), Suggests: deps(p.Suggests), Supplements: deps(p.Supplements), Enhances: deps(p.Enhances),
		Files: files, Changelog: changelog,
		ContentDigest: p.ContentDigest, SizeBytes: p.SizeBytes, SignedBy: p.SignedBy, PublishedBy: p.PublishedBy,
	}
}

func (p dbPackage) toDomain() rpmpackage.Package {
	return rpmpackage.Package{
		ID: p.ID, TenantID: p.TenantID, RegistryID: p.RegistryID,
		Name: p.Name, Epoch: p.Epoch, Version: p.Version, Release: p.Release, Arch: p.Arch, VersionKey: p.VersionKey,
		Summary: p.Summary, Description: p.Description, License: p.License,
		Vendor: p.Vendor, Packager: p.Packager, URL: p.URL, SourceRPM: p.SourceRPM,
		BuildTime: p.BuildTime, SizeInstalled: p.SizeInstalled, ArchiveSize: p.ArchiveSize,
		HeaderStart: p.HeaderStart, HeaderEnd: p.HeaderEnd,
		Provides: p.Provides, Requires: p.Requires, Conflicts: p.Conflicts, Obsoletes: p.Obsoletes,
		Recommends: p.Recommends, Suggests: p.Suggests, Supplements: p.Supplements, Enhances: p.Enhances,
		Files: p.Files, Changelog: p.Changelog,
		ContentDigest: p.ContentDigest, SizeBytes: p.SizeBytes, SignedBy: p.SignedBy, PublishedBy: p.PublishedBy,
		State: p.State, PendingSince: p.PendingSince, RemovedAt: p.RemovedAt, RemovedBy: p.RemovedBy, CreatedAt: p.CreatedAt,
	}
}

type dbRepoState struct {
	bun.BaseModel `bun:"table:rpm_repo_state,alias:rs"`

	RegistryID string    `bun:"registry_id,pk,type:uuid"`
	TenantID   string    `bun:"tenant_id,notnull"`
	Generation int64     `bun:"generation,notnull"`
	UpdatedAt  time.Time `bun:"updated_at,notnull,default:now()"`
}

type dbSnapshot struct {
	bun.BaseModel `bun:"table:rpm_snapshots,alias:sn"`

	ID              string     `bun:"id,pk,type:uuid,default:gen_random_uuid()"`
	TenantID        string     `bun:"tenant_id,notnull"`
	RegistryID      string     `bun:"registry_id,notnull"`
	Revision        int64      `bun:"revision,notnull"`
	BuiltGeneration int64      `bun:"built_generation,notnull"`
	BuiltBlocks     string     `bun:"built_blocks,notnull"`
	State           string     `bun:"state,notnull"`
	Repomd          []byte     `bun:"repomd,notnull"`
	RepomdSHA256    string     `bun:"repomd_sha256,notnull"`
	Signature       []byte     `bun:"signature"`
	SignedBy        string     `bun:"signed_by,notnull"`
	CreatedAt       time.Time  `bun:"created_at,notnull,default:now()"`
	ActivatedAt     *time.Time `bun:"activated_at"`
}

func (s dbSnapshot) toDomain() rpmpackage.Snapshot {
	return rpmpackage.Snapshot{
		ID: s.ID, TenantID: s.TenantID, RegistryID: s.RegistryID, Revision: s.Revision,
		BuiltGeneration: s.BuiltGeneration, BuiltBlocks: s.BuiltBlocks, State: s.State, Repomd: s.Repomd, RepomdSHA256: s.RepomdSHA256,
		Signature: s.Signature, SignedBy: s.SignedBy, CreatedAt: s.CreatedAt, ActivatedAt: s.ActivatedAt,
	}
}

// Store implements rpmpackage.Store against a *bun.DB opened with
// internal/db.Connect, after internal/db.Migrate has applied the schema.
type Store struct {
	db *bun.DB
}

// New wraps an already-connected, already-migrated database.
func New(database *bun.DB) *Store {
	return &Store{db: database}
}

func (s *Store) ListReady(ctx context.Context, tenantID, registryID string) ([]rpmpackage.Package, error) {
	var rows []dbPackage
	if err := s.db.NewSelect().Model(&rows).
		Where("tenant_id = ?", tenantID).
		Where("registry_id = ?", registryID).
		Where("state = ?", rpmpackage.StateReady).
		Order("name", "epoch", "version", "release", "arch", "id").
		Scan(ctx); err != nil {
		return nil, err
	}
	out := make([]rpmpackage.Package, len(rows))
	for i, r := range rows {
		out[i] = r.toDomain()
	}
	return out, nil
}

func (s *Store) GetReady(ctx context.Context, tenantID, registryID, name, version, release, arch string) (rpmpackage.Package, error) {
	var row dbPackage
	err := s.db.NewSelect().Model(&row).
		Where("tenant_id = ?", tenantID).
		Where("registry_id = ?", registryID).
		Where("name = ?", name).
		Where("version = ?", version).
		Where("release = ?", release).
		Where("arch = ?", arch).
		Where("state = ?", rpmpackage.StateReady).
		Scan(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return rpmpackage.Package{}, rpmpackage.ErrNotFound
	}
	if err != nil {
		return rpmpackage.Package{}, err
	}
	return row.toDomain(), nil
}

// PublishPackage inserts p as a pending claim, runs store with no transaction
// open and turns the claim ready: see rpmpackage.Store.
func (s *Store) PublishPackage(ctx context.Context, tenantID, registryID string, p rpmpackage.Package, store func(ctx context.Context) error) (rpmpackage.Package, error) {
	claim, err := s.claim(ctx, tenantID, registryID, p)
	if err != nil {
		return rpmpackage.Package{}, err
	}
	if err := store(ctx); err != nil {
		s.abandon(context.WithoutCancel(ctx), claim)
		return rpmpackage.Package{}, err
	}

	var ready dbPackage
	err = s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		res, err := tx.NewUpdate().Model(&ready).
			Set("state = ?", rpmpackage.StateReady).
			Set("pending_since = NULL").
			Where("id = ?", claim.ID).
			Where("state = ?", rpmpackage.StatePending).
			Returning("*").
			Exec(ctx)
		if err != nil {
			return err
		}
		if n, err := res.RowsAffected(); err != nil {
			return err
		} else if n == 0 {
			return rpmpackage.ErrClaimLost
		}
		return bumpGeneration(ctx, tx, tenantID, registryID)
	})
	if err != nil {
		return rpmpackage.Package{}, err
	}
	return ready.toDomain(), nil
}

// bumpGeneration increments the registry's change counter, creating it on the
// first change.
func bumpGeneration(ctx context.Context, tx bun.Tx, tenantID, registryID string) error {
	_, err := tx.NewInsert().Model(&dbRepoState{TenantID: tenantID, RegistryID: registryID, Generation: 1}).
		On("CONFLICT (registry_id) DO UPDATE").
		Set("generation = rs.generation + 1").
		Set("updated_at = now()").
		Exec(ctx)
	return err
}

// claim inserts p as pending in one short transaction. ON CONFLICT DO
// NOTHING makes concurrent uploads of one file name wait for each other
// instead of failing, and a conflict means another upload holds the claim or
// the package exists in some state.
func (s *Store) claim(ctx context.Context, tenantID, registryID string, p rpmpackage.Package) (claim dbPackage, err error) {
	err = s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		if err := lockBlobs(ctx, tx, registryID, false); err != nil {
			return err
		}
		tombstoned, err := tombstonespg.IsTombstoned(ctx, tx, tenantID, registryID, ecosystem.RPM, p.Name, rpmpackage.TombstoneVersion(p.Version, p.Release, p.Arch))
		if err != nil {
			return err
		}
		if tombstoned {
			return rpmpackage.ErrPackageRemoved
		}

		now := time.Now()
		claim = fromDomain(tenantID, registryID, p)
		claim.State, claim.PendingSince = rpmpackage.StatePending, &now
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
		err = tx.NewSelect().Model((*dbPackage)(nil)).Column("state").
			Where("registry_id = ?", registryID).
			Where("name = ?", p.Name).
			Where("(version = ? AND release = ? AND arch = ?) OR version_key = ?", p.Version, p.Release, p.Arch, p.VersionKey).
			Limit(1).Scan(ctx, &state)
		switch {
		case err != nil && !errors.Is(err, sql.ErrNoRows):
			return err
		case state == rpmpackage.StatePending:
			return rpmpackage.ErrPackagePending
		case state == rpmpackage.StateRemoved, state == rpmpackage.StatePurged:
			return rpmpackage.ErrPackageRemoved
		}
		return rpmpackage.ErrPackageExists
	})
	return claim, err
}

// abandon deletes the pending row of an upload whose file could not be
// written.
func (s *Store) abandon(ctx context.Context, claim dbPackage) {
	_, err := s.db.NewDelete().Model((*dbPackage)(nil)).
		Where("id = ?", claim.ID).Where("state = ?", rpmpackage.StatePending).Exec(ctx)
	if err != nil {
		slog.WarnContext(ctx, "rpm upload: abandon claim failed", "package_id", claim.ID, "err", err)
	}
}

func (s *Store) Generation(ctx context.Context, tenantID, registryID string) (int64, error) {
	var gen int64
	err := s.db.NewSelect().Model((*dbRepoState)(nil)).Column("generation").
		Where("tenant_id = ?", tenantID).Where("registry_id = ?", registryID).
		Scan(ctx, &gen)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	return gen, err
}

func (s *Store) CoveredGeneration(ctx context.Context, tenantID, registryID string) (int64, error) {
	var gen int64
	err := s.db.NewSelect().Model((*dbSnapshot)(nil)).ColumnExpr("coalesce(max(built_generation), -1)").
		Where("tenant_id = ?", tenantID).Where("registry_id = ?", registryID).
		Scan(ctx, &gen)
	return gen, err
}

// SaveSnapshot records a snapshot under a lock on the registry's counter row,
// so revisions are assigned in order and one snapshot is recorded per
// counter value. A refresh advances the counter, as the unique built
// generation requires.
func (s *Store) SaveSnapshot(ctx context.Context, tenantID, registryID string, ns rpmpackage.NewSnapshot) (rpmpackage.Snapshot, bool, error) {
	var saved dbSnapshot
	created := false
	err := s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		if _, err := tx.NewInsert().Model(&dbRepoState{TenantID: tenantID, RegistryID: registryID}).
			On("CONFLICT (registry_id) DO NOTHING").Exec(ctx); err != nil {
			return err
		}
		var state dbRepoState
		if err := tx.NewSelect().Model(&state).
			Where("registry_id = ?", registryID).Where("tenant_id = ?", tenantID).
			For("UPDATE").Scan(ctx); err != nil {
			return err
		}
		var covered, newest int64
		if err := tx.NewSelect().Model((*dbSnapshot)(nil)).
			ColumnExpr("coalesce(max(built_generation), -1), coalesce(max(revision), 0)").
			Where("registry_id = ?", registryID).Scan(ctx, &covered, &newest); err != nil {
			return err
		}
		generation := ns.BuiltGeneration
		if ns.Refresh {
			if newest != ns.AfterRevision || state.Generation != ns.BuiltGeneration {
				return nil
			}
			if err := bumpGeneration(ctx, tx, tenantID, registryID); err != nil {
				return err
			}
			generation = state.Generation + 1
		} else if covered >= ns.BuiltGeneration {
			return nil
		}
		revision := newest + 1
		repomd, sum, err := ns.Build(revision)
		if err != nil {
			return err
		}

		retire := []string{rpmpackage.SnapshotPending}
		status := rpmpackage.SnapshotActive
		if ns.Pending {
			status = rpmpackage.SnapshotPending
		} else {
			retire = append(retire, rpmpackage.SnapshotActive)
		}
		if _, err := tx.NewUpdate().Model((*dbSnapshot)(nil)).
			Set("state = ?", rpmpackage.SnapshotRetired).
			Where("registry_id = ?", registryID).
			Where("state IN (?)", bun.List(retire)).
			Exec(ctx); err != nil {
			return err
		}
		saved = dbSnapshot{
			TenantID: tenantID, RegistryID: registryID, Revision: revision, BuiltGeneration: generation,
			BuiltBlocks: ns.BuiltBlocks, State: status, Repomd: repomd, RepomdSHA256: sum,
		}
		if status == rpmpackage.SnapshotActive {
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
		return rpmpackage.Snapshot{}, false, err
	}
	return saved.toDomain(), true, nil
}

func (s *Store) snapshotInState(ctx context.Context, tenantID, registryID, state string) (rpmpackage.Snapshot, error) {
	var row dbSnapshot
	err := s.db.NewSelect().Model(&row).
		Where("tenant_id = ?", tenantID).Where("registry_id = ?", registryID).Where("state = ?", state).
		Scan(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return rpmpackage.Snapshot{}, rpmpackage.ErrNotFound
	}
	if err != nil {
		return rpmpackage.Snapshot{}, err
	}
	return row.toDomain(), nil
}

func (s *Store) ActiveSnapshot(ctx context.Context, tenantID, registryID string) (rpmpackage.Snapshot, error) {
	return s.snapshotInState(ctx, tenantID, registryID, rpmpackage.SnapshotActive)
}

func (s *Store) PendingSnapshot(ctx context.Context, tenantID, registryID string) (rpmpackage.Snapshot, error) {
	return s.snapshotInState(ctx, tenantID, registryID, rpmpackage.SnapshotPending)
}

func (s *Store) RecentSnapshots(ctx context.Context, tenantID, registryID string, limit int) ([]rpmpackage.Snapshot, error) {
	var rows []dbSnapshot
	if err := s.db.NewSelect().Model(&rows).
		Where("tenant_id = ?", tenantID).Where("registry_id = ?", registryID).
		Order("revision DESC").Limit(limit).Scan(ctx); err != nil {
		return nil, err
	}
	out := make([]rpmpackage.Snapshot, len(rows))
	for i, r := range rows {
		out[i] = r.toDomain()
	}
	return out, nil
}

func (s *Store) ActivatePending(ctx context.Context, tenantID, registryID string, revision int64, signature []byte, signedBy string) (rpmpackage.Snapshot, error) {
	var activated dbSnapshot
	err := s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		var state dbRepoState
		err := tx.NewSelect().Model(&state).
			Where("registry_id = ?", registryID).Where("tenant_id = ?", tenantID).
			For("UPDATE").Scan(ctx)
		if errors.Is(err, sql.ErrNoRows) {
			return rpmpackage.ErrNoPending
		}
		if err != nil {
			return err
		}
		var pending dbSnapshot
		err = tx.NewSelect().Model(&pending).
			Where("registry_id = ?", registryID).Where("state = ?", rpmpackage.SnapshotPending).
			Scan(ctx)
		if errors.Is(err, sql.ErrNoRows) {
			return rpmpackage.ErrNoPending
		}
		if err != nil {
			return err
		}
		if pending.Revision != revision {
			return rpmpackage.ErrStalePending
		}
		if _, err := tx.NewUpdate().Model((*dbSnapshot)(nil)).
			Set("state = ?", rpmpackage.SnapshotRetired).
			Where("registry_id = ?", registryID).Where("state = ?", rpmpackage.SnapshotActive).
			Exec(ctx); err != nil {
			return err
		}
		_, err = tx.NewUpdate().Model(&activated).
			Set("state = ?", rpmpackage.SnapshotActive).
			Set("signature = ?", signature).
			Set("signed_by = ?", signedBy).
			Set("activated_at = now()").
			Where("id = ?", pending.ID).
			Returning("*").
			Exec(ctx)
		return err
	})
	if err != nil {
		return rpmpackage.Snapshot{}, err
	}
	return activated.toDomain(), nil
}

func (s *Store) DeleteRegistryRows(ctx context.Context, tenantID, registryID string) (int, error) {
	total := 0
	for _, model := range []any{(*dbPackage)(nil), (*dbSnapshot)(nil), (*dbRepoState)(nil)} {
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

var _ rpmpackage.Store = (*Store)(nil)
