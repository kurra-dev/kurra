// Package postgres is the PostgreSQL implementation of apkpackage.Store, built
// on bun (github.com/uptrace/bun).
package postgres

import (
	"context"
	"database/sql"
	"errors"
	"sort"
	"time"

	"github.com/uptrace/bun"

	"github.com/kurra-dev/kurra/internal/apkfile"
	"github.com/kurra-dev/kurra/internal/apkpackage"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	tombstonespg "github.com/kurra-dev/kurra/internal/tombstones/postgres"
)

type dbPackage struct {
	bun.BaseModel `bun:"table:apk_packages,alias:p"`

	ID           string             `bun:"id,pk,type:uuid,default:gen_random_uuid()"`
	TenantID     string             `bun:"tenant_id,notnull"`
	RegistryID   string             `bun:"registry_id,notnull"`
	Name         string             `bun:"name,notnull"`
	Version      string             `bun:"version,notnull"`
	VersionKey   string             `bun:"version_key,notnull"`
	Arch         string             `bun:"arch,notnull"`
	Checksum     string             `bun:"checksum,notnull"`
	SHA256       string             `bun:"sha256,notnull"`
	SizeBytes    int64              `bun:"size_bytes,notnull"`
	StorageKey   string             `bun:"storage_key,notnull"`
	SignatureKey string             `bun:"signature_key,notnull"`
	Entry        apkfile.IndexEntry `bun:"entry,type:jsonb,notnull"`
	PublishedBy  string             `bun:"published_by,notnull"`
	CreatedAt    time.Time          `bun:"created_at,notnull,default:now()"`
	RemovedAt    *time.Time         `bun:"removed_at"`
	RemovedBy    string             `bun:"removed_by,notnull"`
	PurgedAt     *time.Time         `bun:"purged_at"`
}

func (p dbPackage) toDomain() apkpackage.Package {
	return apkpackage.Package{
		ID: p.ID, TenantID: p.TenantID, RegistryID: p.RegistryID,
		Name: p.Name, Version: p.Version, VersionKey: p.VersionKey, Arch: p.Arch,
		Checksum: p.Checksum, SHA256: p.SHA256, SizeBytes: p.SizeBytes, StorageKey: p.StorageKey,
		SignatureKey: p.SignatureKey, Entry: p.Entry, PublishedBy: p.PublishedBy, CreatedAt: p.CreatedAt,
		RemovedAt: p.RemovedAt, RemovedBy: p.RemovedBy, PurgedAt: p.PurgedAt,
	}
}

type dbRepo struct {
	bun.BaseModel `bun:"table:apk_repos,alias:r"`

	RegistryID string    `bun:"registry_id,pk,type:uuid"`
	Branch     string    `bun:"branch,pk"`
	Repo       string    `bun:"repo,pk"`
	Arch       string    `bun:"arch,pk"`
	TenantID   string    `bun:"tenant_id,notnull"`
	Generation int64     `bun:"generation,notnull"`
	UpdatedAt  time.Time `bun:"updated_at,notnull,default:now()"`
}

type dbMember struct {
	bun.BaseModel `bun:"table:apk_repo_packages,alias:m"`

	RegistryID string    `bun:"registry_id,pk,type:uuid"`
	Branch     string    `bun:"branch,pk"`
	Repo       string    `bun:"repo,pk"`
	Arch       string    `bun:"arch,pk"`
	PackageID  string    `bun:"package_id,pk,type:uuid"`
	TenantID   string    `bun:"tenant_id,notnull"`
	CreatedAt  time.Time `bun:"created_at,notnull,default:now()"`
}

type dbSnapshot struct {
	bun.BaseModel `bun:"table:apk_snapshots,alias:sn"`

	ID              string     `bun:"id,pk,type:uuid,default:gen_random_uuid()"`
	TenantID        string     `bun:"tenant_id,notnull"`
	RegistryID      string     `bun:"registry_id,notnull"`
	Branch          string     `bun:"branch,notnull"`
	Repo            string     `bun:"repo,notnull"`
	Arch            string     `bun:"arch,notnull"`
	Revision        int64      `bun:"revision,notnull"`
	BuiltGeneration int64      `bun:"built_generation,notnull"`
	BuiltBlocks     string     `bun:"built_blocks,notnull"`
	State           string     `bun:"state,notnull"`
	ContentSHA256   string     `bun:"content_sha256,notnull"`
	ContentKey      string     `bun:"content_key,notnull"`
	ContentSize     int64      `bun:"content_size,notnull"`
	SignedSHA256    string     `bun:"signed_sha256,notnull"`
	SignedKey       string     `bun:"signed_key,notnull"`
	SignedSize      int64      `bun:"signed_size,notnull"`
	SignedBy        string     `bun:"signed_by,notnull"`
	CreatedAt       time.Time  `bun:"created_at,notnull,default:now()"`
	ActivatedAt     *time.Time `bun:"activated_at"`
}

func (s dbSnapshot) toDomain() apkpackage.Snapshot {
	return apkpackage.Snapshot{
		ID: s.ID, TenantID: s.TenantID, RegistryID: s.RegistryID,
		RepoRef:  apkpackage.RepoRef{Branch: s.Branch, Repo: s.Repo, Arch: s.Arch},
		Revision: s.Revision, BuiltGeneration: s.BuiltGeneration, BuiltBlocks: s.BuiltBlocks, State: s.State,
		ContentSHA256: s.ContentSHA256, ContentKey: s.ContentKey, ContentSize: s.ContentSize,
		SignedSHA256: s.SignedSHA256, SignedKey: s.SignedKey, SignedSize: s.SignedSize, SignedBy: s.SignedBy,
		CreatedAt: s.CreatedAt, ActivatedAt: s.ActivatedAt,
	}
}

// Store implements apkpackage.Store against a *bun.DB opened with
// internal/db.Connect, after internal/db.Migrate has applied the schema.
type Store struct {
	db *bun.DB
}

// New wraps an already-connected, already-migrated database.
func New(database *bun.DB) *Store {
	return &Store{db: database}
}

func (s *Store) GetPackage(ctx context.Context, tenantID, registryID string, ref apkpackage.PackageRef) (apkpackage.Package, error) {
	key, err := apkpackage.VersionKey(ref.Version)
	if err != nil {
		return apkpackage.Package{}, apkpackage.ErrNotFound
	}
	var row dbPackage
	err = s.db.NewSelect().Model(&row).
		Where("tenant_id = ?", tenantID).
		Where("registry_id = ?", registryID).
		Where("name = ?", ref.Name).
		Where("version_key = ?", key).
		Where("arch = ?", ref.Arch).
		Where("removed_at IS NULL").
		Scan(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return apkpackage.Package{}, apkpackage.ErrNotFound
	}
	if err != nil {
		return apkpackage.Package{}, err
	}
	return row.toDomain(), nil
}

func (s *Store) GetListedPackage(ctx context.Context, tenantID, registryID string, repo apkpackage.RepoRef, name, version string) (apkpackage.Package, error) {
	key, err := apkpackage.VersionKey(version)
	if err != nil {
		return apkpackage.Package{}, apkpackage.ErrNotFound
	}
	var row dbPackage
	err = s.db.NewSelect().Model(&row).
		Join("JOIN apk_repo_packages AS m ON m.package_id = p.id").
		Where("p.tenant_id = ?", tenantID).
		Where("p.registry_id = ?", registryID).
		Where("m.branch = ?", repo.Branch).Where("m.repo = ?", repo.Repo).Where("m.arch = ?", repo.Arch).
		Where("p.name = ?", name).
		Where("p.version_key = ?", key).
		Where("p.removed_at IS NULL").
		Limit(1).
		Scan(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return apkpackage.Package{}, apkpackage.ErrNotFound
	}
	if err != nil {
		return apkpackage.Package{}, err
	}
	return row.toDomain(), nil
}

// sortedRepos returns the distinct repositories in a fixed order, the order
// every transaction locks them in so that they cannot deadlock.
func sortedRepos(in []apkpackage.RepoRef) []apkpackage.RepoRef {
	seen := make(map[apkpackage.RepoRef]bool, len(in))
	var out []apkpackage.RepoRef
	for _, r := range in {
		if !seen[r] {
			seen[r] = true
			out = append(out, r)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].String() < out[j].String() })
	return out
}

// lockRepo creates the repository's row if it is missing and locks it for the
// rest of the transaction.
func lockRepo(ctx context.Context, tx bun.Tx, tenantID, registryID string, r apkpackage.RepoRef) error {
	if _, err := tx.NewInsert().Model(&dbRepo{RegistryID: registryID, Branch: r.Branch, Repo: r.Repo, Arch: r.Arch, TenantID: tenantID}).
		On("CONFLICT (registry_id, branch, repo, arch) DO NOTHING").Exec(ctx); err != nil {
		return err
	}
	err := selectRepoForUpdate(ctx, tx, tenantID, registryID, r, new(int64))
	if errors.Is(err, sql.ErrNoRows) {
		// The registry id belongs to another tenant.
		return apkpackage.ErrNotFound
	}
	return err
}

func selectRepoForUpdate(ctx context.Context, tx bun.Tx, tenantID, registryID string, r apkpackage.RepoRef, gen *int64) error {
	return tx.NewSelect().Model((*dbRepo)(nil)).Column("generation").
		Where("registry_id = ?", registryID).Where("tenant_id = ?", tenantID).
		Where("branch = ?", r.Branch).Where("repo = ?", r.Repo).Where("arch = ?", r.Arch).
		For("UPDATE").Scan(ctx, gen)
}

// lockRepos locks existing repositories in a fixed order. A repository that
// has no row is skipped.
func lockRepos(ctx context.Context, tx bun.Tx, tenantID, registryID string, repos []apkpackage.RepoRef) error {
	for _, r := range sortedRepos(repos) {
		err := selectRepoForUpdate(ctx, tx, tenantID, registryID, r, new(int64))
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
	}
	return nil
}

// bumpRepos grows the change counter of the repositories, which tells the next
// read to build a new snapshot.
func bumpRepos(ctx context.Context, tx bun.Tx, registryID string, repos []apkpackage.RepoRef) error {
	for _, r := range repos {
		if _, err := tx.NewUpdate().Model((*dbRepo)(nil)).
			Set("generation = generation + 1").Set("updated_at = now()").
			Where("registry_id = ?", registryID).
			Where("branch = ?", r.Branch).Where("repo = ?", r.Repo).Where("arch = ?", r.Arch).
			Exec(ctx); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) PublishPackage(ctx context.Context, tenantID, registryID string, repos []apkpackage.RepoRef, p apkpackage.Package) (apkpackage.Package, error) {
	return s.PublishPackageChecked(ctx, tenantID, registryID, repos, p, nil)
}

func (s *Store) PublishPackageChecked(ctx context.Context, tenantID, registryID string, repos []apkpackage.RepoRef, p apkpackage.Package, present func(ctx context.Context) (bool, error)) (apkpackage.Package, error) {
	targets := sortedRepos(repos)
	if len(targets) == 0 {
		return apkpackage.Package{}, apkpackage.ErrNoRepo
	}
	var stored dbPackage
	err := s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		if present != nil {
			if err := lockContent(ctx, tx, registryID, false); err != nil {
				return err
			}
			ok, err := present(ctx)
			if err != nil {
				return err
			}
			if !ok {
				return apkpackage.ErrBlobMissing
			}
		}
		for _, r := range targets {
			if err := lockRepo(ctx, tx, tenantID, registryID, r); err != nil {
				return err
			}
		}
		tombstoned, err := tombstonespg.IsTombstoned(ctx, tx, tenantID, registryID, ecosystem.Apk, p.Name, p.Version)
		if err != nil {
			return err
		}
		if tombstoned {
			return apkpackage.ErrPackageRemoved
		}

		row := dbPackage{
			TenantID: tenantID, RegistryID: registryID, Name: p.Name, Version: p.Version, VersionKey: p.VersionKey,
			Arch: p.Arch, Checksum: p.Checksum, SHA256: p.SHA256, SizeBytes: p.SizeBytes,
			StorageKey: apkpackage.PoolKey(registryID, p.SHA256), SignatureKey: p.SignatureKey,
			Entry: p.Entry, PublishedBy: p.PublishedBy,
		}
		if _, err := tx.NewInsert().Model(&row).On("CONFLICT DO NOTHING").Exec(ctx); err != nil {
			return err
		}
		// Either the insert took, or the package exists already, possibly from
		// a concurrent upload that has just committed.
		err = tx.NewSelect().Model(&stored).
			Where("registry_id = ?", registryID).
			Where("name = ?", p.Name).Where("version_key = ?", p.VersionKey).Where("arch = ?", p.Arch).
			Scan(ctx)
		if err != nil {
			return err
		}
		if stored.SHA256 != p.SHA256 {
			return apkpackage.ErrPackageExists
		}
		for _, r := range targets {
			res, err := tx.NewInsert().Model(&dbMember{
				RegistryID: registryID, Branch: r.Branch, Repo: r.Repo, Arch: r.Arch, PackageID: stored.ID, TenantID: tenantID,
			}).On("CONFLICT DO NOTHING").Exec(ctx)
			if err != nil {
				return err
			}
			if n, err := res.RowsAffected(); err != nil {
				return err
			} else if n == 0 {
				return apkpackage.ErrPackageExists
			}
		}
		return bumpRepos(ctx, tx, registryID, targets)
	})
	if err != nil {
		return apkpackage.Package{}, err
	}
	return stored.toDomain(), nil
}

func (s *Store) AddToRepo(ctx context.Context, tenantID, registryID string, ref apkpackage.PackageRef, repo apkpackage.RepoRef) error {
	key, err := apkpackage.VersionKey(ref.Version)
	if err != nil {
		return apkpackage.ErrNotFound
	}
	return s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		if err := lockRepo(ctx, tx, tenantID, registryID, repo); err != nil {
			return err
		}
		var row dbPackage
		err := tx.NewSelect().Model(&row).
			Where("tenant_id = ?", tenantID).Where("registry_id = ?", registryID).
			Where("name = ?", ref.Name).Where("version_key = ?", key).Where("arch = ?", ref.Arch).
			Where("removed_at IS NULL").
			Scan(ctx)
		if errors.Is(err, sql.ErrNoRows) {
			return apkpackage.ErrNotFound
		}
		if err != nil {
			return err
		}
		res, err := tx.NewInsert().Model(&dbMember{
			RegistryID: registryID, Branch: repo.Branch, Repo: repo.Repo, Arch: repo.Arch, PackageID: row.ID, TenantID: tenantID,
		}).On("CONFLICT DO NOTHING").Exec(ctx)
		if err != nil {
			return err
		}
		if n, err := res.RowsAffected(); err != nil {
			return err
		} else if n == 0 {
			return apkpackage.ErrPackageExists
		}
		return bumpRepos(ctx, tx, registryID, []apkpackage.RepoRef{repo})
	})
}

func (s *Store) RemoveFromRepo(ctx context.Context, tenantID, registryID string, ref apkpackage.PackageRef, repo apkpackage.RepoRef) error {
	key, err := apkpackage.VersionKey(ref.Version)
	if err != nil {
		return apkpackage.ErrNotFound
	}
	return s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		if err := lockRepos(ctx, tx, tenantID, registryID, []apkpackage.RepoRef{repo}); err != nil {
			return err
		}
		res, err := tx.NewDelete().Model((*dbMember)(nil)).
			Where("registry_id = ?", registryID).Where("tenant_id = ?", tenantID).
			Where("branch = ?", repo.Branch).Where("repo = ?", repo.Repo).Where("arch = ?", repo.Arch).
			Where("package_id IN (?)", tx.NewSelect().Model((*dbPackage)(nil)).Column("id").
				Where("registry_id = ?", registryID).
				Where("name = ?", ref.Name).Where("version_key = ?", key).Where("arch = ?", ref.Arch).
				Where("removed_at IS NULL")).
			Exec(ctx)
		if err != nil {
			return err
		}
		if n, err := res.RowsAffected(); err != nil {
			return err
		} else if n == 0 {
			return apkpackage.ErrNotFound
		}
		return bumpRepos(ctx, tx, registryID, []apkpackage.RepoRef{repo})
	})
}

func (s *Store) ListListed(ctx context.Context, tenantID, registryID string, repo apkpackage.RepoRef) ([]apkpackage.Package, error) {
	var rows []dbPackage
	if err := s.db.NewSelect().Model(&rows).
		Join("JOIN apk_repo_packages AS m ON m.package_id = p.id").
		Where("m.tenant_id = ?", tenantID).
		Where("m.registry_id = ?", registryID).
		Where("m.branch = ?", repo.Branch).Where("m.repo = ?", repo.Repo).Where("m.arch = ?", repo.Arch).
		Where("p.removed_at IS NULL").
		Order("p.name", "p.version_key", "p.arch", "p.id").
		Scan(ctx); err != nil {
		return nil, err
	}
	out := make([]apkpackage.Package, len(rows))
	for i, r := range rows {
		out[i] = r.toDomain()
	}
	return out, nil
}

func (r dbRepo) toDomain() apkpackage.Repo {
	return apkpackage.Repo{RepoRef: apkpackage.RepoRef{Branch: r.Branch, Repo: r.Repo, Arch: r.Arch}, Generation: r.Generation}
}

func (s *Store) ListRepos(ctx context.Context, tenantID, registryID string) ([]apkpackage.Repo, error) {
	var rows []dbRepo
	if err := s.db.NewSelect().Model(&rows).
		Where("tenant_id = ?", tenantID).Where("registry_id = ?", registryID).
		Order("branch", "repo", "arch").Scan(ctx); err != nil {
		return nil, err
	}
	out := make([]apkpackage.Repo, len(rows))
	for i, r := range rows {
		out[i] = r.toDomain()
	}
	return out, nil
}

func (s *Store) GetRepo(ctx context.Context, tenantID, registryID string, repo apkpackage.RepoRef) (apkpackage.Repo, error) {
	var row dbRepo
	err := s.db.NewSelect().Model(&row).
		Where("tenant_id = ?", tenantID).Where("registry_id = ?", registryID).
		Where("branch = ?", repo.Branch).Where("repo = ?", repo.Repo).Where("arch = ?", repo.Arch).
		Scan(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return apkpackage.Repo{}, apkpackage.ErrNotFound
	}
	if err != nil {
		return apkpackage.Repo{}, err
	}
	return row.toDomain(), nil
}

func (s *Store) SaveSnapshot(ctx context.Context, tenantID, registryID string, repo apkpackage.RepoRef, ns apkpackage.NewSnapshot) (apkpackage.SaveResult, error) {
	var res apkpackage.SaveResult
	err := s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		res = apkpackage.SaveResult{}
		var gen int64
		err := selectRepoForUpdate(ctx, tx, tenantID, registryID, repo, &gen)
		if errors.Is(err, sql.ErrNoRows) {
			return apkpackage.ErrNotFound
		}
		if err != nil {
			return err
		}
		var existing []dbSnapshot
		if err := tx.NewSelect().Model(&existing).
			Where("registry_id = ?", registryID).
			Where("branch = ?", repo.Branch).Where("repo = ?", repo.Repo).Where("arch = ?", repo.Arch).
			Order("revision DESC").Scan(ctx); err != nil {
			return err
		}
		covered, newest := int64(-1), int64(0)
		for _, e := range existing {
			covered = max(covered, e.BuiltGeneration)
			newest = max(newest, e.Revision)
		}
		if ns.Refresh {
			if newest != ns.AfterRevision {
				return nil
			}
		} else if covered >= ns.BuiltGeneration {
			return nil
		}

		retire := []string{apkpackage.SnapshotPending}
		status := apkpackage.SnapshotActive
		if ns.Pending {
			status = apkpackage.SnapshotPending
		} else {
			retire = append(retire, apkpackage.SnapshotActive)
		}
		if _, err := tx.NewUpdate().Model((*dbSnapshot)(nil)).
			Set("state = ?", apkpackage.SnapshotRetired).
			Where("registry_id = ?", registryID).
			Where("branch = ?", repo.Branch).Where("repo = ?", repo.Repo).Where("arch = ?", repo.Arch).
			Where("state IN (?)", bun.List(retire)).
			Exec(ctx); err != nil {
			return err
		}
		saved := dbSnapshot{
			TenantID: tenantID, RegistryID: registryID, Branch: repo.Branch, Repo: repo.Repo, Arch: repo.Arch,
			Revision: newest + 1, BuiltGeneration: ns.BuiltGeneration, BuiltBlocks: ns.BuiltBlocks, State: status,
			ContentSHA256: ns.ContentSHA256, ContentKey: ns.ContentKey, ContentSize: ns.ContentSize,
		}
		if status == apkpackage.SnapshotActive {
			now := time.Now()
			saved.ActivatedAt = &now
		}
		if _, err := tx.NewInsert().Model(&saved).Returning("*").Exec(ctx); err != nil {
			return err
		}
		obsolete, err := pruneSnapshots(ctx, tx, registryID, existing)
		if err != nil {
			return err
		}
		res = apkpackage.SaveResult{Created: true, Snapshot: saved.toDomain(), Obsolete: obsolete}
		return nil
	})
	if err != nil {
		return apkpackage.SaveResult{}, err
	}
	return res, nil
}

// pruneSnapshots deletes the retired snapshots among existing (newest first)
// that fall outside the newest KeepSnapshots, counting the one just saved. It
// returns the object keys no remaining snapshot of the registry uses.
func pruneSnapshots(ctx context.Context, tx bun.Tx, registryID string, existing []dbSnapshot) ([]string, error) {
	keep := apkpackage.KeepSnapshots - 1
	if len(existing) <= keep {
		return nil, nil
	}
	var ids, keys []string
	for _, e := range existing[keep:] {
		if e.State != apkpackage.SnapshotRetired {
			continue
		}
		ids = append(ids, e.ID)
		keys = append(keys, e.ContentKey)
		if e.SignedKey != "" {
			keys = append(keys, e.SignedKey)
		}
	}
	if len(ids) == 0 {
		return nil, nil
	}
	if _, err := tx.NewDelete().Model((*dbSnapshot)(nil)).Where("id IN (?)", bun.List(ids)).Exec(ctx); err != nil {
		return nil, err
	}
	var used []string
	if err := tx.NewRaw(`SELECT k FROM (
			SELECT content_key AS k FROM apk_snapshots WHERE registry_id = ?
			UNION SELECT signed_key FROM apk_snapshots WHERE registry_id = ?) AS u
			WHERE k IN (?)`, registryID, registryID, bun.List(keys)).
		Scan(ctx, &used); err != nil {
		return nil, err
	}
	inUse := make(map[string]bool, len(used))
	for _, k := range used {
		inUse[k] = true
	}
	var obsolete []string
	seen := map[string]bool{}
	for _, k := range keys {
		if !inUse[k] && !seen[k] {
			seen[k] = true
			obsolete = append(obsolete, k)
		}
	}
	return obsolete, nil
}

func (s *Store) snapshotWhere(ctx context.Context, tenantID, registryID string, repo apkpackage.RepoRef, q func(*bun.SelectQuery) *bun.SelectQuery) (apkpackage.Snapshot, error) {
	var row dbSnapshot
	err := q(s.db.NewSelect().Model(&row).
		Where("tenant_id = ?", tenantID).Where("registry_id = ?", registryID).
		Where("branch = ?", repo.Branch).Where("repo = ?", repo.Repo).Where("arch = ?", repo.Arch)).
		Scan(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return apkpackage.Snapshot{}, apkpackage.ErrNotFound
	}
	if err != nil {
		return apkpackage.Snapshot{}, err
	}
	return row.toDomain(), nil
}

func (s *Store) LatestSnapshot(ctx context.Context, tenantID, registryID string, repo apkpackage.RepoRef) (apkpackage.Snapshot, error) {
	return s.snapshotWhere(ctx, tenantID, registryID, repo, func(q *bun.SelectQuery) *bun.SelectQuery {
		return q.Order("revision DESC").Limit(1)
	})
}

func (s *Store) ActiveSnapshot(ctx context.Context, tenantID, registryID string, repo apkpackage.RepoRef) (apkpackage.Snapshot, error) {
	return s.snapshotWhere(ctx, tenantID, registryID, repo, func(q *bun.SelectQuery) *bun.SelectQuery {
		return q.Where("state = ?", apkpackage.SnapshotActive)
	})
}

func (s *Store) PendingSnapshot(ctx context.Context, tenantID, registryID string, repo apkpackage.RepoRef) (apkpackage.Snapshot, error) {
	return s.snapshotWhere(ctx, tenantID, registryID, repo, func(q *bun.SelectQuery) *bun.SelectQuery {
		return q.Where("state = ?", apkpackage.SnapshotPending)
	})
}

func (s *Store) RecentSnapshots(ctx context.Context, tenantID, registryID string, repo apkpackage.RepoRef, limit int) ([]apkpackage.Snapshot, error) {
	var rows []dbSnapshot
	if err := s.db.NewSelect().Model(&rows).
		Where("tenant_id = ?", tenantID).Where("registry_id = ?", registryID).
		Where("branch = ?", repo.Branch).Where("repo = ?", repo.Repo).Where("arch = ?", repo.Arch).
		Order("revision DESC").Limit(limit).Scan(ctx); err != nil {
		return nil, err
	}
	out := make([]apkpackage.Snapshot, len(rows))
	for i, r := range rows {
		out[i] = r.toDomain()
	}
	return out, nil
}

func (s *Store) ActivatePending(ctx context.Context, tenantID, registryID string, repo apkpackage.RepoRef, revision int64, signed apkpackage.SignedIndex) (apkpackage.Snapshot, error) {
	var activated dbSnapshot
	err := s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		err := selectRepoForUpdate(ctx, tx, tenantID, registryID, repo, new(int64))
		if errors.Is(err, sql.ErrNoRows) {
			return apkpackage.ErrNoPending
		}
		if err != nil {
			return err
		}
		var pending dbSnapshot
		err = tx.NewSelect().Model(&pending).
			Where("registry_id = ?", registryID).
			Where("branch = ?", repo.Branch).Where("repo = ?", repo.Repo).Where("arch = ?", repo.Arch).
			Where("state = ?", apkpackage.SnapshotPending).
			Scan(ctx)
		if errors.Is(err, sql.ErrNoRows) {
			return apkpackage.ErrNoPending
		}
		if err != nil {
			return err
		}
		if pending.Revision != revision {
			return apkpackage.ErrStalePending
		}
		if _, err := tx.NewUpdate().Model((*dbSnapshot)(nil)).
			Set("state = ?", apkpackage.SnapshotRetired).
			Where("registry_id = ?", registryID).
			Where("branch = ?", repo.Branch).Where("repo = ?", repo.Repo).Where("arch = ?", repo.Arch).
			Where("state = ?", apkpackage.SnapshotActive).
			Exec(ctx); err != nil {
			return err
		}
		_, err = tx.NewUpdate().Model(&activated).
			Set("state = ?", apkpackage.SnapshotActive).
			Set("signed_sha256 = ?", signed.SHA256).
			Set("signed_key = ?", signed.Key).
			Set("signed_size = ?", signed.Size).
			Set("signed_by = ?", signed.SignedBy).
			Set("activated_at = now()").
			Where("id = ?", pending.ID).
			Returning("*").
			Exec(ctx)
		return err
	})
	if err != nil {
		return apkpackage.Snapshot{}, err
	}
	return activated.toDomain(), nil
}

func (s *Store) DeleteRegistryRows(ctx context.Context, tenantID, registryID string) (int, error) {
	total := 0
	// Repositories cascade to their listings and snapshots, packages to their
	// listings; deleting them in this order keeps it independent of the
	// cascade.
	for _, model := range []any{(*dbMember)(nil), (*dbSnapshot)(nil), (*dbRepo)(nil), (*dbPackage)(nil)} {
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

var _ apkpackage.Store = (*Store)(nil)
