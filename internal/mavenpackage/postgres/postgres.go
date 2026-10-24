// Package postgres is the PostgreSQL implementation of mavenpackage.Store,
// built on bun (github.com/uptrace/bun).
package postgres

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/uptrace/bun"

	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/mavenpackage"
	tombstonespg "github.com/kurra-dev/kurra/internal/tombstones/postgres"
)

type dbPackage struct {
	bun.BaseModel `bun:"table:maven_packages,alias:p"`

	ID         string    `bun:"id,pk,type:uuid,default:gen_random_uuid()"`
	TenantID   string    `bun:"tenant_id,notnull"`
	RegistryID string    `bun:"registry_id,notnull"`
	GroupID    string    `bun:"group_id,notnull"`
	ArtifactID string    `bun:"artifact_id,notnull"`
	CreatedAt  time.Time `bun:"created_at,notnull,default:now()"`
	UpdatedAt  time.Time `bun:"updated_at,notnull,default:now()"`
}

func (p dbPackage) toDomain() mavenpackage.Package {
	return mavenpackage.Package{
		ID: p.ID, TenantID: p.TenantID, RegistryID: p.RegistryID, GroupID: p.GroupID, ArtifactID: p.ArtifactID,
		CreatedAt: p.CreatedAt, UpdatedAt: p.UpdatedAt,
	}
}

type dbVersion struct {
	bun.BaseModel `bun:"table:maven_package_versions,alias:v"`

	ID                string     `bun:"id,pk,type:uuid,default:gen_random_uuid()"`
	TenantID          string     `bun:"tenant_id,notnull"`
	RegistryID        string     `bun:"registry_id,notnull"`
	PackageID         string     `bun:"package_id,notnull"`
	Version           string     `bun:"version,notnull"`
	VersionKey        string     `bun:"version_key,notnull"`
	IsSnapshot        bool       `bun:"is_snapshot,notnull"`
	State             string     `bun:"state,notnull,default:'staged'"`
	LeasePrincipal    string     `bun:"lease_principal,notnull"`
	LeaseExpiresAt    *time.Time `bun:"lease_expires_at"`
	CommitRequestedAt *time.Time `bun:"commit_requested_at"`
	PublishedAt       *time.Time `bun:"published_at"`
	RemovedAt         *time.Time `bun:"removed_at"`
	RemovedBy         string     `bun:"removed_by,notnull"`
	CreatedAt         time.Time  `bun:"created_at,notnull,default:now()"`
}

func (v dbVersion) toDomain() mavenpackage.Version {
	return mavenpackage.Version{
		ID: v.ID, Version: v.Version, VersionKey: v.VersionKey, Snapshot: v.IsSnapshot, State: v.State,
		LeasePrincipal: v.LeasePrincipal, LeaseExpiresAt: v.LeaseExpiresAt, CommitRequestedAt: v.CommitRequestedAt,
		PublishedAt: v.PublishedAt, RemovedAt: v.RemovedAt, RemovedBy: v.RemovedBy, CreatedAt: v.CreatedAt,
	}
}

type dbBuild struct {
	bun.BaseModel `bun:"table:maven_snapshot_builds,alias:b"`

	ID                string     `bun:"id,pk,type:uuid,default:gen_random_uuid()"`
	TenantID          string     `bun:"tenant_id,notnull"`
	RegistryID        string     `bun:"registry_id,notnull"`
	VersionID         string     `bun:"version_id,notnull"`
	Timestamp         string     `bun:"build_timestamp,notnull"`
	Number            int        `bun:"build_number,notnull"`
	State             string     `bun:"state,notnull,default:'staged'"`
	LeasePrincipal    string     `bun:"lease_principal,notnull"`
	LeaseExpiresAt    *time.Time `bun:"lease_expires_at"`
	CommitRequestedAt *time.Time `bun:"commit_requested_at"`
	PublishedAt       *time.Time `bun:"published_at"`
	CreatedAt         time.Time  `bun:"created_at,notnull,default:now()"`
}

func (b dbBuild) toDomain() mavenpackage.Build {
	return mavenpackage.Build{
		ID: b.ID, Timestamp: b.Timestamp, Number: b.Number, State: b.State, LeasePrincipal: b.LeasePrincipal,
		LeaseExpiresAt: b.LeaseExpiresAt, CommitRequestedAt: b.CommitRequestedAt, PublishedAt: b.PublishedAt, CreatedAt: b.CreatedAt,
	}
}

type dbFile struct {
	bun.BaseModel `bun:"table:maven_package_files,alias:f"`

	ID            string  `bun:"id,pk,type:uuid,default:gen_random_uuid()"`
	TenantID      string  `bun:"tenant_id,notnull"`
	RegistryID    string  `bun:"registry_id,notnull"`
	VersionID     string  `bun:"version_id,notnull"`
	BuildID       *string `bun:"build_id"`
	Path          string  `bun:"path,notnull"`
	Kind          string  `bun:"kind,notnull"`
	State         string  `bun:"state,notnull,default:'pending'"`
	ContentDigest string  `bun:"content_digest,notnull"`
	SHA1          string  `bun:"sha1,notnull"`
	MD5           string  `bun:"md5,notnull"`
	SHA512        string  `bun:"sha512,notnull"`
	SizeBytes     int64   `bun:"size_bytes,notnull"`
	SigState      string  `bun:"sig_state,notnull,default:'unverified'"`
	// SigVerifiedDigest is the content digest SigState was judged against.
	SigVerifiedDigest string    `bun:"sig_verified_digest,notnull,default:''"`
	ClaimedBy         string    `bun:"claimed_by,notnull"`
	ClaimedAt         time.Time `bun:"claimed_at,notnull,default:now()"`
	ClaimToken        string    `bun:"claim_token,notnull"`
	CreatedAt         time.Time `bun:"created_at,notnull,default:now()"`
}

func (f dbFile) toDomain() mavenpackage.File {
	out := mavenpackage.File{
		ID: f.ID, Path: f.Path, Kind: f.Kind, State: f.State, ContentDigest: f.ContentDigest,
		SHA1: f.SHA1, MD5: f.MD5, SHA512: f.SHA512, SizeBytes: f.SizeBytes, SigState: f.SigState,
		SigVerifiedDigest: f.SigVerifiedDigest,
		ClaimedBy:         f.ClaimedBy, ClaimedAt: f.ClaimedAt, CreatedAt: f.CreatedAt,
	}
	if f.BuildID != nil {
		out.BuildID = *f.BuildID
	}
	return out
}

type dbPlugin struct {
	bun.BaseModel `bun:"table:maven_group_plugins,alias:gp"`

	ID         string `bun:"id,pk,type:uuid,default:gen_random_uuid()"`
	TenantID   string `bun:"tenant_id,notnull"`
	RegistryID string `bun:"registry_id,notnull"`
	GroupID    string `bun:"group_id,notnull"`
	Prefix     string `bun:"prefix,notnull"`
	ArtifactID string `bun:"artifact_id,notnull"`
	Name       string `bun:"name,notnull"`
}

// Store implements mavenpackage.Store against a *bun.DB opened with
// internal/db.Connect, after internal/db.Migrate has applied the schema.
type Store struct {
	db *bun.DB
}

// New wraps an already-connected, already-migrated database.
func New(database *bun.DB) *Store {
	return &Store{db: database}
}

func seconds(d time.Duration) float64 { return d.Seconds() }

func (s *Store) packageRow(ctx context.Context, db bun.IDB, tenantID, registryID, groupID, artifactID string, lock bool) (*dbPackage, error) {
	row := new(dbPackage)
	q := db.NewSelect().Model(row).
		Where("tenant_id = ?", tenantID).
		Where("registry_id = ?", registryID).
		Where("group_id = ?", groupID).
		Where("artifact_id = ?", artifactID)
	if lock {
		q = q.For("UPDATE")
	}
	err := q.Scan(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, mavenpackage.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return row, nil
}

func (s *Store) GetPackage(ctx context.Context, tenantID, registryID, groupID, artifactID string) (mavenpackage.Package, error) {
	row, err := s.packageRow(ctx, s.db, tenantID, registryID, groupID, artifactID, false)
	if err != nil {
		return mavenpackage.Package{}, err
	}
	return row.toDomain(), nil
}

func (s *Store) ListVersions(ctx context.Context, tenantID, registryID, groupID, artifactID string) (mavenpackage.Package, []mavenpackage.Version, error) {
	pkg, err := s.packageRow(ctx, s.db, tenantID, registryID, groupID, artifactID, false)
	if err != nil {
		return mavenpackage.Package{}, nil, err
	}
	var rows []dbVersion
	if err := s.db.NewSelect().Model(&rows).
		Where("package_id = ?", pkg.ID).
		Where("state = ?", mavenpackage.StateReady).
		Order("published_at", "id").Scan(ctx); err != nil {
		return mavenpackage.Package{}, nil, err
	}
	if len(rows) == 0 {
		return mavenpackage.Package{}, nil, mavenpackage.ErrNotFound
	}
	out := make([]mavenpackage.Version, len(rows))
	for i, r := range rows {
		out[i] = r.toDomain()
	}
	return pkg.toDomain(), out, nil
}

func (s *Store) ListStagedVersions(ctx context.Context, tenantID, registryID, groupID, artifactID string) ([]mavenpackage.Version, error) {
	pkg, err := s.packageRow(ctx, s.db, tenantID, registryID, groupID, artifactID, false)
	if errors.Is(err, mavenpackage.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var rows []dbVersion
	if err := s.db.NewSelect().Model(&rows).
		Where("package_id = ?", pkg.ID).
		Where("state = ?", mavenpackage.StateStaged).
		Order("created_at", "id").Scan(ctx); err != nil {
		return nil, err
	}
	out := make([]mavenpackage.Version, len(rows))
	for i, r := range rows {
		out[i] = r.toDomain()
	}
	return out, nil
}

func versionRow(ctx context.Context, db bun.IDB, packageID, versionKey string, lock bool) (*dbVersion, error) {
	row := new(dbVersion)
	q := db.NewSelect().Model(row).Where("package_id = ?", packageID).Where("version_key = ?", versionKey)
	if lock {
		q = q.For("UPDATE")
	}
	err := q.Scan(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, mavenpackage.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return row, nil
}

func (s *Store) lookupVersion(ctx context.Context, db bun.IDB, tenantID, registryID, groupID, artifactID, version string, lock bool) (*dbPackage, *dbVersion, error) {
	key, _, err := mavenpackage.ParseVersion(version)
	if err != nil {
		return nil, nil, mavenpackage.ErrNotFound
	}
	pkg, err := s.packageRow(ctx, db, tenantID, registryID, groupID, artifactID, lock)
	if err != nil {
		return nil, nil, err
	}
	ver, err := versionRow(ctx, db, pkg.ID, key, lock)
	if err != nil {
		return nil, nil, err
	}
	return pkg, ver, nil
}

func (s *Store) GetVersion(ctx context.Context, tenantID, registryID, groupID, artifactID, version string) (mavenpackage.Version, error) {
	_, ver, err := s.lookupVersion(ctx, s.db, tenantID, registryID, groupID, artifactID, version, false)
	if err != nil {
		return mavenpackage.Version{}, err
	}
	return ver.toDomain(), nil
}

// joinedFile is a file row with its version and build state, read in one
// query because every download looks a file up.
type joinedFile struct {
	VID               string     `bun:"v_id"`
	Version           string     `bun:"v_version"`
	VersionKey        string     `bun:"v_version_key"`
	IsSnapshot        bool       `bun:"v_is_snapshot"`
	VState            string     `bun:"v_state"`
	LeasePrincipal    string     `bun:"v_lease_principal"`
	LeaseExpiresAt    *time.Time `bun:"v_lease_expires_at"`
	CommitRequestedAt *time.Time `bun:"v_commit_requested_at"`
	PublishedAt       *time.Time `bun:"v_published_at"`
	RemovedAt         *time.Time `bun:"v_removed_at"`
	RemovedBy         string     `bun:"v_removed_by"`
	VCreatedAt        time.Time  `bun:"v_created_at"`
	BuildState        *string    `bun:"b_state"`

	ID            string    `bun:"f_id"`
	BuildID       *string   `bun:"f_build_id"`
	Path          string    `bun:"f_path"`
	Kind          string    `bun:"f_kind"`
	State         string    `bun:"f_state"`
	ContentDigest string    `bun:"f_content_digest"`
	SHA1          string    `bun:"f_sha1"`
	MD5           string    `bun:"f_md5"`
	SHA512        string    `bun:"f_sha512"`
	SizeBytes     int64     `bun:"f_size_bytes"`
	SigState      string    `bun:"f_sig_state"`
	SigVerified   string    `bun:"f_sig_verified_digest"`
	ClaimedBy     string    `bun:"f_claimed_by"`
	ClaimedAt     time.Time `bun:"f_claimed_at"`
	CreatedAt     time.Time `bun:"f_created_at"`
}

func (j joinedFile) domain() (mavenpackage.Version, mavenpackage.File) {
	v := mavenpackage.Version{
		ID: j.VID, Version: j.Version, VersionKey: j.VersionKey, Snapshot: j.IsSnapshot, State: j.VState,
		LeasePrincipal: j.LeasePrincipal, LeaseExpiresAt: j.LeaseExpiresAt, CommitRequestedAt: j.CommitRequestedAt,
		PublishedAt: j.PublishedAt, RemovedAt: j.RemovedAt, RemovedBy: j.RemovedBy, CreatedAt: j.VCreatedAt,
	}
	f := mavenpackage.File{
		ID: j.ID, Path: j.Path, Kind: j.Kind, State: j.State, ContentDigest: j.ContentDigest,
		SHA1: j.SHA1, MD5: j.MD5, SHA512: j.SHA512, SizeBytes: j.SizeBytes, SigState: j.SigState,
		SigVerifiedDigest: j.SigVerified,
		ClaimedBy:         j.ClaimedBy, ClaimedAt: j.ClaimedAt, CreatedAt: j.CreatedAt,
	}
	if j.BuildID != nil {
		f.BuildID = *j.BuildID
	}
	if j.BuildState != nil {
		f.BuildState = *j.BuildState
	}
	return v, f
}

func (s *Store) GetFile(ctx context.Context, tenantID, registryID, groupID, artifactID, version, path string) (mavenpackage.Version, mavenpackage.File, error) {
	key, _, err := mavenpackage.ParseVersion(version)
	if err != nil {
		return mavenpackage.Version{}, mavenpackage.File{}, mavenpackage.ErrNotFound
	}
	var row joinedFile
	err = s.db.NewRaw(`SELECT v.id AS v_id, v.version AS v_version, v.version_key AS v_version_key,
			v.is_snapshot AS v_is_snapshot, v.state AS v_state, v.lease_principal AS v_lease_principal,
			v.lease_expires_at AS v_lease_expires_at, v.commit_requested_at AS v_commit_requested_at,
			v.published_at AS v_published_at, v.removed_at AS v_removed_at, v.removed_by AS v_removed_by,
			v.created_at AS v_created_at, b.state AS b_state,
			f.id AS f_id, f.build_id AS f_build_id, f.path AS f_path, f.kind AS f_kind, f.state AS f_state,
			f.content_digest AS f_content_digest, f.sha1 AS f_sha1, f.md5 AS f_md5, f.sha512 AS f_sha512,
			f.size_bytes AS f_size_bytes, f.sig_state AS f_sig_state, f.sig_verified_digest AS f_sig_verified_digest, f.claimed_by AS f_claimed_by,
			f.claimed_at AS f_claimed_at, f.created_at AS f_created_at
		FROM maven_package_files f
		JOIN maven_package_versions v ON v.id = f.version_id
		JOIN maven_packages p ON p.id = v.package_id
		LEFT JOIN maven_snapshot_builds b ON b.id = f.build_id
		WHERE p.tenant_id = ? AND p.registry_id = ? AND p.group_id = ? AND p.artifact_id = ?
			AND v.version_key = ? AND f.path = ?`,
		tenantID, registryID, groupID, artifactID, key, path).Scan(ctx, &row)
	if errors.Is(err, sql.ErrNoRows) {
		return mavenpackage.Version{}, mavenpackage.File{}, mavenpackage.ErrNotFound
	}
	if err != nil {
		return mavenpackage.Version{}, mavenpackage.File{}, err
	}
	v, f := row.domain()
	return v, f, nil
}

func (s *Store) ListFiles(ctx context.Context, tenantID, registryID, groupID, artifactID, version string) ([]mavenpackage.File, error) {
	_, ver, err := s.lookupVersion(ctx, s.db, tenantID, registryID, groupID, artifactID, version, false)
	if err != nil {
		return nil, err
	}
	return completeFiles(ctx, s.db, "version_id = ?", ver.ID)
}

// completeFiles lists the complete files matching one condition, ordered by
// path.
func completeFiles(ctx context.Context, db bun.IDB, cond string, arg any) ([]mavenpackage.File, error) {
	var rows []dbFile
	if err := db.NewSelect().Model(&rows).
		Where(cond, arg).
		Where("state = ?", mavenpackage.FileStateComplete).
		Order("path").Scan(ctx); err != nil {
		return nil, err
	}
	out := make([]mavenpackage.File, len(rows))
	for i, r := range rows {
		out[i] = r.toDomain()
	}
	return out, nil
}

func (s *Store) SnapshotInfo(ctx context.Context, tenantID, registryID, groupID, artifactID, version string) (mavenpackage.SnapshotInfo, error) {
	_, ver, err := s.lookupVersion(ctx, s.db, tenantID, registryID, groupID, artifactID, version, false)
	if err != nil {
		return mavenpackage.SnapshotInfo{}, err
	}
	if !ver.IsSnapshot || ver.State != mavenpackage.StateReady {
		return mavenpackage.SnapshotInfo{}, mavenpackage.ErrNotFound
	}
	var build dbBuild
	err = s.db.NewSelect().Model(&build).
		Where("version_id = ?", ver.ID).
		Where("state = ?", mavenpackage.BuildReady).
		Order("published_at DESC", "build_timestamp DESC", "build_number DESC").
		Limit(1).Scan(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return mavenpackage.SnapshotInfo{}, mavenpackage.ErrNotFound
	}
	if err != nil {
		return mavenpackage.SnapshotInfo{}, err
	}
	files, err := completeFiles(ctx, s.db, "build_id = ?", build.ID)
	if err != nil {
		return mavenpackage.SnapshotInfo{}, err
	}
	return mavenpackage.SnapshotInfo{Version: ver.toDomain(), Build: build.toDomain(), Files: files}, nil
}

func (s *Store) ListPlugins(ctx context.Context, tenantID, registryID, groupID string) ([]mavenpackage.Plugin, error) {
	var rows []dbPlugin
	if err := s.db.NewSelect().Model(&rows).
		Where("tenant_id = ?", tenantID).
		Where("registry_id = ?", registryID).
		Where("group_id = ?", groupID).
		Order("prefix").Scan(ctx); err != nil {
		return nil, err
	}
	out := make([]mavenpackage.Plugin, len(rows))
	for i, r := range rows {
		out[i] = mavenpackage.Plugin{Prefix: r.Prefix, ArtifactID: r.ArtifactID, Name: r.Name}
	}
	return out, nil
}

func (s *Store) PutPlugins(ctx context.Context, tenantID, registryID, groupID string, plugins []mavenpackage.Plugin) error {
	if len(plugins) == 0 {
		return nil
	}
	rows := make([]dbPlugin, len(plugins))
	for i, p := range plugins {
		rows[i] = dbPlugin{TenantID: tenantID, RegistryID: registryID, GroupID: groupID, Prefix: p.Prefix, ArtifactID: p.ArtifactID, Name: p.Name}
	}
	_, err := s.db.NewInsert().Model(&rows).
		On("CONFLICT (registry_id, group_id, prefix) DO UPDATE").
		Set("artifact_id = EXCLUDED.artifact_id").
		Set("name = EXCLUDED.name").
		Exec(ctx)
	return err
}

// bumpPackage records a change to what the package's metadata shows. The
// time moves forward by at least a second, so lastUpdated only increases.
func bumpPackage(ctx context.Context, tx bun.Tx, packageID string) error {
	_, err := tx.NewUpdate().Model((*dbPackage)(nil)).
		Set("updated_at = GREATEST(now(), updated_at + interval '1 second')").
		Where("id = ?", packageID).Exec(ctx)
	return err
}

func dbNow(ctx context.Context, tx bun.Tx) (time.Time, error) {
	var now time.Time
	err := tx.NewSelect().ColumnExpr("now()").Scan(ctx, &now)
	return now, err
}

// leaseAction is what a request does about a staged container's lease.
type leaseAction int

const (
	leaseExtend leaseAction = iota
	leaseTakeover
	leaseHeld
)

func leaseDecision(principal, holder string, expires *time.Time, now time.Time) leaseAction {
	switch {
	case holder == principal:
		return leaseExtend
	case holder == "" || expires == nil || !expires.After(now):
		return leaseTakeover
	}
	return leaseHeld
}

// ClaimFile creates the package, version and build rows as needed and inserts
// the file as a pending claim, in one short transaction — see
// mavenpackage.Store.
func (s *Store) ClaimFile(ctx context.Context, tenantID, registryID string, req mavenpackage.ClaimRequest) (mavenpackage.Claim, error) {
	var claim mavenpackage.Claim
	unchanged := false
	err := s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		// Shared with other claims; a purge or reap holds it exclusively while
		// it decides which objects nothing references.
		if err := lockBlobs(ctx, tx, registryID, false); err != nil {
			return err
		}
		now, err := dbNow(ctx, tx)
		if err != nil {
			return err
		}
		newPkg := dbPackage{TenantID: tenantID, RegistryID: registryID, GroupID: req.GroupID, ArtifactID: req.ArtifactID}
		if _, err := tx.NewInsert().Model(&newPkg).On("CONFLICT (registry_id, group_id, artifact_id) DO NOTHING").Exec(ctx); err != nil {
			return err
		}
		pkg, err := s.packageRow(ctx, tx, tenantID, registryID, req.GroupID, req.ArtifactID, true)
		if err != nil {
			return err
		}

		ver, err := versionRow(ctx, tx, pkg.ID, req.VersionKey, true)
		switch {
		case errors.Is(err, mavenpackage.ErrNotFound):
			if !req.Snapshot {
				tombstoned, err := tombstonespg.IsTombstoned(ctx, tx, tenantID, registryID, ecosystem.Maven, req.GroupID+":"+req.ArtifactID, req.Version)
				if err != nil {
					return err
				}
				if tombstoned {
					return mavenpackage.ErrVersionRemoved
				}
			}
			ver = &dbVersion{
				TenantID: tenantID, RegistryID: registryID, PackageID: pkg.ID,
				Version: req.Version, VersionKey: req.VersionKey, IsSnapshot: req.Snapshot,
				State: mavenpackage.StateStaged, LeasePrincipal: req.Principal,
			}
			if _, err := tx.NewInsert().Model(ver).
				Value("lease_expires_at", "now() + make_interval(secs => ?)", seconds(req.LeaseTTL)).
				Returning("*").Exec(ctx); err != nil {
				return err
			}
		case err != nil:
			return err
		case ver.State == mavenpackage.StateRemoved || ver.State == mavenpackage.StatePurged:
			return mavenpackage.ErrVersionRemoved
		}

		file := dbFile{
			TenantID: tenantID, RegistryID: registryID, VersionID: ver.ID, Path: req.File.Path, Kind: req.File.Kind,
			State: mavenpackage.FileStatePending, ContentDigest: req.File.ContentDigest, SHA1: req.File.SHA1, MD5: req.File.MD5,
			SHA512: req.File.SHA512, SizeBytes: req.File.SizeBytes, SigState: sigState(req.File.SigState),
			SigVerifiedDigest: req.File.SigVerifiedDigest,
			ClaimedBy:         req.Principal, ClaimToken: uuid.NewString(),
		}
		claim = mavenpackage.Claim{
			TenantID: tenantID, RegistryID: registryID, PackageID: pkg.ID, VersionID: ver.ID,
			Token: file.ClaimToken, VersionState: ver.State,
		}

		// The lease container: the timestamped build of a snapshot file, else
		// the version. A ready container has no lease.
		containerStaged := ver.State == mavenpackage.StateStaged
		if req.BuildTimestamp != "" {
			build, err := s.claimBuild(ctx, tx, tenantID, registryID, ver, req, now)
			if err != nil {
				return err
			}
			containerStaged = build.State == mavenpackage.BuildStaged
			bid := build.ID
			file.BuildID = &bid
			claim.BuildID = bid
		} else if containerStaged {
			switch leaseDecision(req.Principal, ver.LeasePrincipal, ver.LeaseExpiresAt, now) {
			case leaseHeld:
				return mavenpackage.ErrLeaseHeld
			case leaseTakeover:
				if _, err := tx.NewDelete().Model((*dbFile)(nil)).
					Where("version_id = ?", ver.ID).Where("build_id IS NULL").Exec(ctx); err != nil {
					return err
				}
				if _, err := tx.NewUpdate().Model((*dbVersion)(nil)).
					Set("lease_principal = ?", req.Principal).
					Set("commit_requested_at = NULL").
					Where("id = ?", ver.ID).Exec(ctx); err != nil {
					return err
				}
			}
			if _, err := tx.NewUpdate().Model((*dbVersion)(nil)).
				Set("lease_expires_at = now() + make_interval(secs => ?)", seconds(req.LeaseTTL)).
				Where("id = ?", ver.ID).Exec(ctx); err != nil {
				return err
			}
		}

		mutable := ver.IsSnapshot && req.BuildTimestamp == ""
		existing := new(dbFile)
		err = tx.NewSelect().Model(existing).
			Where("version_id = ?", ver.ID).Where("path = ?", req.File.Path).For("UPDATE").Scan(ctx)
		switch {
		case errors.Is(err, sql.ErrNoRows):
			// A ready release or build is closed: a new path would skip the
			// promotion check and the signature policy. Only a signature or
			// bundle for a file it already holds may still be added.
			if !containerStaged && !mutable {
				ok, err := hasSignedFile(ctx, tx, ver.ID, file.BuildID, req.File)
				if err != nil {
					return err
				}
				if !ok {
					return mavenpackage.ErrFileExists
				}
			}
			if _, err := tx.NewInsert().Model(&file).Returning("*").Exec(ctx); err != nil {
				return err
			}
			claim.FileID = file.ID
			return applySignatureVerdict(ctx, tx, ver.ID, file.BuildID, req.Signature, file.ContentDigest)
		case err != nil:
			return err
		}

		claim.FileID = existing.ID
		switch {
		case existing.State == mavenpackage.FileStateComplete && existing.ContentDigest == req.File.ContentDigest:
			unchanged = true
			return nil
		case existing.State == mavenpackage.FileStateComplete && !containerStaged && !mutable:
			return mavenpackage.ErrFileExists
		case existing.State == mavenpackage.FileStatePending:
			stale := !existing.ClaimedAt.Add(req.ClaimGrace).After(now)
			if !stale {
				return mavenpackage.ErrFilePending
			}
		}
		// A replacement: the staged version's lease holder rebuilt the file, a
		// snapshot's own file is mutable, or an abandoned claim is taken over.
		_, err = tx.NewUpdate().Model((*dbFile)(nil)).
			Set("state = ?", mavenpackage.FileStatePending).
			Set("content_digest = ?", file.ContentDigest).
			Set("sha1 = ?", file.SHA1).
			Set("md5 = ?", file.MD5).
			Set("sha512 = ?", file.SHA512).
			Set("size_bytes = ?", file.SizeBytes).
			Set("kind = ?", file.Kind).
			Set("sig_state = ?", file.SigState).
			Set("sig_verified_digest = ?", file.SigVerifiedDigest).
			Set("claimed_by = ?", file.ClaimedBy).
			Set("claimed_at = now()").
			Set("claim_token = ?", file.ClaimToken).
			Where("id = ?", existing.ID).Exec(ctx)
		if err != nil {
			return err
		}
		return applySignatureVerdict(ctx, tx, ver.ID, file.BuildID, req.Signature, file.ContentDigest)
	})
	if err != nil {
		return mavenpackage.Claim{}, err
	}
	if unchanged {
		return claim, mavenpackage.ErrUnchanged
	}
	return claim, nil
}

// applySignatureVerdict records, on the signature stored beside a content file
// being claimed, the verdict reached on the pair. It runs in the transaction
// that gives the content its new digest, so the signature's judgement never
// describes bytes other than the ones now stored. The verdict was reached
// against a particular signature; if that has been replaced since, the row is
// left as its own claim set it, which a commit judges stale.
func applySignatureVerdict(ctx context.Context, tx bun.Tx, versionID string, buildID *string, v *mavenpackage.SignatureVerdict, contentDigest string) error {
	if v == nil {
		return nil
	}
	q := tx.NewUpdate().Model((*dbFile)(nil)).
		Set("sig_state = ?", v.State).
		Set("sig_verified_digest = ?", contentDigest).
		Where("version_id = ?", versionID).
		Where("path = ?", v.Path).
		Where("kind = ?", mavenpackage.KindSignature).
		Where("content_digest = ?", v.SignatureDigest)
	if buildID != nil {
		q = q.Where("build_id = ?", *buildID)
	} else {
		q = q.Where("build_id IS NULL")
	}
	_, err := q.Exec(ctx)
	return err
}

// hasSignedFile reports whether f is a signature or bundle whose content file
// is already complete in the same version or build.
func hasSignedFile(ctx context.Context, tx bun.Tx, versionID string, buildID *string, f mavenpackage.File) (bool, error) {
	var content string
	switch {
	case f.Kind == mavenpackage.KindSignature && strings.HasSuffix(f.Path, ".asc"):
		content = strings.TrimSuffix(f.Path, ".asc")
	case f.Kind == mavenpackage.KindSigstore && strings.HasSuffix(f.Path, ".sigstore.json"):
		content = strings.TrimSuffix(f.Path, ".sigstore.json")
	default:
		return false, nil
	}
	q := tx.NewSelect().Model((*dbFile)(nil)).
		Where("version_id = ?", versionID).Where("path = ?", content).
		Where("kind = ?", mavenpackage.KindContent).Where("state = ?", mavenpackage.FileStateComplete)
	if buildID != nil {
		q = q.Where("build_id = ?", *buildID)
	} else {
		q = q.Where("build_id IS NULL")
	}
	return q.Exists(ctx)
}

func sigState(s string) string {
	if s == "" {
		return mavenpackage.SigUnverified
	}
	return s
}

// claimBuild finds or creates the snapshot build a file belongs to and
// applies its lease.
func (s *Store) claimBuild(ctx context.Context, tx bun.Tx, tenantID, registryID string, ver *dbVersion, req mavenpackage.ClaimRequest, now time.Time) (*dbBuild, error) {
	build := new(dbBuild)
	err := tx.NewSelect().Model(build).
		Where("version_id = ?", ver.ID).
		Where("build_timestamp = ?", req.BuildTimestamp).
		Where("build_number = ?", req.BuildNumber).
		For("UPDATE").Scan(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		build = &dbBuild{
			TenantID: tenantID, RegistryID: registryID, VersionID: ver.ID,
			Timestamp: req.BuildTimestamp, Number: req.BuildNumber,
			State: mavenpackage.BuildStaged, LeasePrincipal: req.Principal,
		}
		_, err := tx.NewInsert().Model(build).
			Value("lease_expires_at", "now() + make_interval(secs => ?)", seconds(req.LeaseTTL)).
			Returning("*").Exec(ctx)
		return build, err
	}
	if err != nil {
		return nil, err
	}
	if build.State != mavenpackage.BuildStaged {
		return build, nil
	}
	switch leaseDecision(req.Principal, build.LeasePrincipal, build.LeaseExpiresAt, now) {
	case leaseHeld:
		return nil, mavenpackage.ErrLeaseHeld
	case leaseTakeover:
		if _, err := tx.NewDelete().Model((*dbFile)(nil)).Where("build_id = ?", build.ID).Exec(ctx); err != nil {
			return nil, err
		}
		if _, err := tx.NewUpdate().Model((*dbBuild)(nil)).
			Set("lease_principal = ?", req.Principal).
			Set("commit_requested_at = NULL").
			Where("id = ?", build.ID).Exec(ctx); err != nil {
			return nil, err
		}
	}
	_, err = tx.NewUpdate().Model((*dbBuild)(nil)).
		Set("lease_expires_at = now() + make_interval(secs => ?)", seconds(req.LeaseTTL)).
		Where("id = ?", build.ID).Exec(ctx)
	return build, err
}

// CompleteFile turns the claim complete and, when the client already
// committed the version or build and this was its last pending file, makes it
// ready.
func (s *Store) CompleteFile(ctx context.Context, claim mavenpackage.Claim, check mavenpackage.PromotionCheck) (mavenpackage.Completion, error) {
	var comp mavenpackage.Completion
	err := s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		var pkg dbPackage
		err := tx.NewSelect().Model(&pkg).Where("id = ?", claim.PackageID).For("UPDATE").Scan(ctx)
		if errors.Is(err, sql.ErrNoRows) {
			return mavenpackage.ErrClaimLost
		}
		if err != nil {
			return err
		}
		res, err := tx.NewUpdate().Model((*dbFile)(nil)).
			Set("state = ?", mavenpackage.FileStateComplete).
			Where("id = ?", claim.FileID).
			Where("claim_token = ?", claim.Token).
			Where("state = ?", mavenpackage.FileStatePending).
			Exec(ctx)
		if err != nil {
			return err
		}
		if n, err := res.RowsAffected(); err != nil {
			return err
		} else if n == 0 {
			return mavenpackage.ErrClaimLost
		}
		comp.Promoted, err = promoteIfCommitted(ctx, tx, claim, check)
		if err != nil || !comp.Promoted {
			return err
		}
		return bumpPackage(ctx, tx, claim.PackageID)
	})
	if err != nil {
		return mavenpackage.Completion{}, err
	}
	return comp, nil
}

func countPending(ctx context.Context, tx bun.Tx, cond string, arg any) (int, error) {
	return tx.NewSelect().Model((*dbFile)(nil)).
		Where(cond, arg).Where("state = ?", mavenpackage.FileStatePending).Count(ctx)
}

// promoteIfCommitted makes the claim's version or build ready when the client
// committed it and nothing of it is pending. A refusing check leaves it
// staged: the file that completes the requirement promotes it later.
func promoteIfCommitted(ctx context.Context, tx bun.Tx, claim mavenpackage.Claim, check mavenpackage.PromotionCheck) (bool, error) {
	if claim.BuildID != "" {
		build := new(dbBuild)
		if err := tx.NewSelect().Model(build).Where("id = ?", claim.BuildID).For("UPDATE").Scan(ctx); err != nil {
			return false, err
		}
		if build.State != mavenpackage.BuildStaged || build.CommitRequestedAt == nil {
			return false, nil
		}
		pending, err := countPending(ctx, tx, "build_id = ?", build.ID)
		if err != nil || pending > 0 {
			return false, err
		}
		ver := new(dbVersion)
		if err := tx.NewSelect().Model(ver).Where("id = ?", build.VersionID).For("UPDATE").Scan(ctx); err != nil {
			return false, err
		}
		files, err := completeFiles(ctx, tx, "build_id = ?", build.ID)
		if err != nil {
			return false, err
		}
		if refused(check, ver.toDomain(), files) {
			return false, nil
		}
		return true, promoteBuild(ctx, tx, build, ver)
	}

	ver := new(dbVersion)
	if err := tx.NewSelect().Model(ver).Where("id = ?", claim.VersionID).For("UPDATE").Scan(ctx); err != nil {
		return false, err
	}
	if ver.State != mavenpackage.StateStaged || ver.CommitRequestedAt == nil {
		return false, nil
	}
	pending, err := countPending(ctx, tx, "version_id = ? AND build_id IS NULL", ver.ID)
	if err != nil || pending > 0 {
		return false, err
	}
	files, err := versionLevelFiles(ctx, tx, ver.ID)
	if err != nil {
		return false, err
	}
	if refused(check, ver.toDomain(), files) {
		return false, nil
	}
	return true, promoteVersion(ctx, tx, ver)
}

func refused(check mavenpackage.PromotionCheck, v mavenpackage.Version, files []mavenpackage.File) bool {
	if check == nil {
		return false
	}
	var perr *mavenpackage.PromotionError
	return errors.As(check(v, files), &perr)
}

func versionLevelFiles(ctx context.Context, db bun.IDB, versionID string) ([]mavenpackage.File, error) {
	return completeFiles(ctx, db, "version_id = ? AND build_id IS NULL", versionID)
}

func promoteVersion(ctx context.Context, tx bun.Tx, ver *dbVersion) error {
	_, err := tx.NewUpdate().Model((*dbVersion)(nil)).
		Set("state = ?", mavenpackage.StateReady).
		Set("published_at = now()").
		Where("id = ?", ver.ID).Exec(ctx)
	return err
}

// promoteBuild makes a snapshot build ready, and the snapshot version with it
// if it was still staged.
func promoteBuild(ctx context.Context, tx bun.Tx, build *dbBuild, ver *dbVersion) error {
	if _, err := tx.NewUpdate().Model((*dbBuild)(nil)).
		Set("state = ?", mavenpackage.BuildReady).
		Set("published_at = now()").
		Where("id = ?", build.ID).Exec(ctx); err != nil {
		return err
	}
	if ver.State == mavenpackage.StateStaged {
		return promoteVersion(ctx, tx, ver)
	}
	return nil
}

// AbandonFile deletes a claim whose bytes could not be written and the rows
// that were created only for it.
func (s *Store) AbandonFile(ctx context.Context, claim mavenpackage.Claim) {
	err := s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		var pkg dbPackage
		err := tx.NewSelect().Model(&pkg).Where("id = ?", claim.PackageID).For("UPDATE").Scan(ctx)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		if _, err := tx.NewDelete().Model((*dbFile)(nil)).
			Where("id = ?", claim.FileID).
			Where("claim_token = ?", claim.Token).
			Where("state = ?", mavenpackage.FileStatePending).Exec(ctx); err != nil {
			return err
		}
		return dropEmpty(ctx, tx, claim.PackageID, claim.VersionID, claim.BuildID)
	})
	if err != nil {
		slog.WarnContext(ctx, "maven deploy: abandon claim failed", "file_id", claim.FileID, "err", err)
	}
}

func (s *Store) SetSignatureState(ctx context.Context, tenantID, registryID, fileID, state, contentDigest string) error {
	res, err := s.db.NewUpdate().Model((*dbFile)(nil)).
		Set("sig_state = ?", state).
		Set("sig_verified_digest = ?", contentDigest).
		Where("id = ?", fileID).
		Where("tenant_id = ?", tenantID).
		Where("registry_id = ?", registryID).
		Where("kind IN (?)", bun.List([]string{mavenpackage.KindSignature, mavenpackage.KindSigstore})).
		Exec(ctx)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil {
		return err
	} else if n == 0 {
		return mavenpackage.ErrNotFound
	}
	return nil
}

func (s *Store) CommitVersions(ctx context.Context, tenantID, registryID, groupID, artifactID string, req mavenpackage.CommitRequest) (mavenpackage.CommitResult, error) {
	var result mavenpackage.CommitResult
	err := s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		result = mavenpackage.CommitResult{}
		pkg, err := s.packageRow(ctx, tx, tenantID, registryID, groupID, artifactID, true)
		if errors.Is(err, mavenpackage.ErrNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		// The document may list thousands of versions; only the staged ones
		// matter, so walk those.
		listed := make(map[string]bool, len(req.Versions))
		for _, version := range req.Versions {
			if key, _, err := mavenpackage.ParseVersion(version); err == nil {
				listed[key] = true
			}
		}
		var staged []dbVersion
		if err := tx.NewSelect().Model(&staged).
			Where("package_id = ?", pkg.ID).
			Where("state = ?", mavenpackage.StateStaged).
			Order("created_at", "id").For("UPDATE").Scan(ctx); err != nil {
			return err
		}
		for i := range staged {
			ver := &staged[i]
			if !listed[ver.VersionKey] {
				continue
			}
			if ver.LeasePrincipal != req.Principal {
				result.Conflicts = append(result.Conflicts, ver.Version)
				continue
			}
			outcome, err := commitVersionLevel(ctx, tx, ver, req.Check)
			if err != nil {
				return err
			}
			switch outcome {
			case committedReady:
				result.Promoted = append(result.Promoted, ver.Version)
			case committedWaiting:
				result.Waiting = append(result.Waiting, ver.Version)
			}
		}
		if len(result.Promoted) > 0 {
			return bumpPackage(ctx, tx, pkg.ID)
		}
		return nil
	})
	if err != nil {
		return mavenpackage.CommitResult{}, err
	}
	return result, nil
}

type commitOutcome int

const (
	committedNothing commitOutcome = iota
	committedReady
	committedWaiting
)

// commitVersionLevel records the client's commit of a staged version's own
// (non-build) files and promotes it when nothing is pending. A snapshot with
// no files of its own waits for its builds.
func commitVersionLevel(ctx context.Context, tx bun.Tx, ver *dbVersion, check mavenpackage.PromotionCheck) (commitOutcome, error) {
	files, err := versionLevelFiles(ctx, tx, ver.ID)
	if err != nil {
		return committedNothing, err
	}
	if ver.IsSnapshot && len(files) == 0 {
		return committedNothing, nil
	}
	if _, err := tx.NewUpdate().Model((*dbVersion)(nil)).
		Set("commit_requested_at = now()").Where("id = ?", ver.ID).Exec(ctx); err != nil {
		return committedNothing, err
	}
	pending, err := countPending(ctx, tx, "version_id = ? AND build_id IS NULL", ver.ID)
	if err != nil {
		return committedNothing, err
	}
	if pending > 0 {
		return committedWaiting, nil
	}
	if check != nil {
		if err := check(ver.toDomain(), files); err != nil {
			return committedNothing, err
		}
	}
	return committedReady, promoteVersion(ctx, tx, ver)
}

func (s *Store) CommitSnapshotBuild(ctx context.Context, tenantID, registryID, groupID, artifactID, version string, req mavenpackage.SnapshotCommit) (bool, error) {
	promoted := false
	err := s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		promoted = false
		pkg, ver, err := s.lookupVersion(ctx, tx, tenantID, registryID, groupID, artifactID, version, true)
		if err != nil {
			return err
		}
		if ver.State == mavenpackage.StateRemoved || ver.State == mavenpackage.StatePurged {
			return mavenpackage.ErrVersionRemoved
		}
		if req.Timestamp == "" {
			if ver.State != mavenpackage.StateStaged {
				return nil
			}
			if ver.LeasePrincipal != req.Principal {
				return mavenpackage.ErrLeaseHeld
			}
			outcome, err := commitVersionLevel(ctx, tx, ver, req.Check)
			if err != nil {
				return err
			}
			if outcome == committedNothing {
				return mavenpackage.ErrNotFound
			}
			promoted = outcome == committedReady
			if promoted {
				return bumpPackage(ctx, tx, pkg.ID)
			}
			return nil
		}

		build := new(dbBuild)
		err = tx.NewSelect().Model(build).
			Where("version_id = ?", ver.ID).
			Where("build_timestamp = ?", req.Timestamp).
			Where("build_number = ?", req.Number).
			For("UPDATE").Scan(ctx)
		if errors.Is(err, sql.ErrNoRows) {
			return mavenpackage.ErrNotFound
		}
		if err != nil {
			return err
		}
		if build.State == mavenpackage.BuildReady {
			return nil
		}
		if build.LeasePrincipal != req.Principal {
			return mavenpackage.ErrLeaseHeld
		}
		if _, err := tx.NewUpdate().Model((*dbBuild)(nil)).
			Set("commit_requested_at = now()").Where("id = ?", build.ID).Exec(ctx); err != nil {
			return err
		}
		pending, err := countPending(ctx, tx, "build_id = ?", build.ID)
		if err != nil || pending > 0 {
			return err
		}
		files, err := completeFiles(ctx, tx, "build_id = ?", build.ID)
		if err != nil {
			return err
		}
		if req.Check != nil {
			if err := req.Check(ver.toDomain(), files); err != nil {
				return err
			}
		}
		promoted = true
		if err := promoteBuild(ctx, tx, build, ver); err != nil {
			return err
		}
		return bumpPackage(ctx, tx, pkg.ID)
	})
	if err != nil {
		return false, err
	}
	return promoted, nil
}

func (s *Store) PromoteVersion(ctx context.Context, tenantID, registryID, groupID, artifactID, version, by string, check mavenpackage.PromotionCheck) (mavenpackage.Version, error) {
	var out mavenpackage.Version
	err := s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		pkg, ver, err := s.lookupVersion(ctx, tx, tenantID, registryID, groupID, artifactID, version, true)
		if err != nil {
			return err
		}
		if ver.State == mavenpackage.StateRemoved || ver.State == mavenpackage.StatePurged {
			return mavenpackage.ErrVersionRemoved
		}
		changed := false

		var builds []dbBuild
		if ver.IsSnapshot {
			if err := tx.NewSelect().Model(&builds).
				Where("version_id = ?", ver.ID).Where("state = ?", mavenpackage.BuildStaged).
				Order("build_timestamp", "build_number").For("UPDATE").Scan(ctx); err != nil {
				return err
			}
		}
		for i := range builds {
			pending, err := countPending(ctx, tx, "build_id = ?", builds[i].ID)
			if err != nil {
				return err
			}
			if pending > 0 {
				return mavenpackage.ErrPendingFiles
			}
			files, err := completeFiles(ctx, tx, "build_id = ?", builds[i].ID)
			if err != nil {
				return err
			}
			if check != nil {
				if err := check(ver.toDomain(), files); err != nil {
					return err
				}
			}
			if err := promoteBuild(ctx, tx, &builds[i], ver); err != nil {
				return err
			}
			ver.State = mavenpackage.StateReady
			changed = true
		}

		if ver.State == mavenpackage.StateStaged {
			pending, err := countPending(ctx, tx, "version_id = ? AND build_id IS NULL", ver.ID)
			if err != nil {
				return err
			}
			if pending > 0 {
				return mavenpackage.ErrPendingFiles
			}
			files, err := versionLevelFiles(ctx, tx, ver.ID)
			if err != nil {
				return err
			}
			if check != nil {
				if err := check(ver.toDomain(), files); err != nil {
					return err
				}
			}
			if err := promoteVersion(ctx, tx, ver); err != nil {
				return err
			}
			changed = true
		}
		if changed {
			if err := bumpPackage(ctx, tx, pkg.ID); err != nil {
				return err
			}
		}
		fresh, err := versionRow(ctx, tx, pkg.ID, ver.VersionKey, false)
		if err != nil {
			return err
		}
		out = fresh.toDomain()
		return nil
	})
	if err != nil {
		return mavenpackage.Version{}, err
	}
	return out, nil
}

// bumpIfPresent bumps the package unless the delete left it empty.
func bumpIfPresent(ctx context.Context, tx bun.Tx, packageID string) error {
	exists, err := tx.NewSelect().Model((*dbPackage)(nil)).Where("id = ?", packageID).Exists(ctx)
	if err != nil || !exists {
		return err
	}
	return bumpPackage(ctx, tx, packageID)
}

func (s *Store) DeleteRegistryRows(ctx context.Context, tenantID, registryID string) (int, error) {
	n := 0
	for _, model := range []any{(*dbPackage)(nil), (*dbPlugin)(nil)} {
		res, err := s.db.NewDelete().Model(model).
			Where("tenant_id = ?", tenantID).
			Where("registry_id = ?", registryID).
			Exec(ctx)
		if err != nil {
			return n, err
		}
		affected, err := res.RowsAffected()
		if err != nil {
			return n, err
		}
		n += int(affected)
	}
	return n, nil
}

var _ mavenpackage.Store = (*Store)(nil)
