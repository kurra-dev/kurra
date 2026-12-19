// Package postgres is the PostgreSQL ociregistry.MetaStore, built on bun
// (github.com/uptrace/bun) over the oci_* tables.
package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/uptrace/bun"
	"github.com/uptrace/bun/dialect/pgdialect"

	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/ociregistry"
	tombstonespg "github.com/kurra-dev/kurra/internal/tombstones/postgres"
)

// Store implements ociregistry.MetaStore against a *bun.DB opened with
// internal/db.Connect, after internal/db.Migrate has applied the schema.
type Store struct {
	db *bun.DB
}

// New wraps an already-connected, already-migrated database.
func New(database *bun.DB) *Store { return &Store{db: database} }

var _ ociregistry.MetaStore = (*Store)(nil)

type blobRow struct {
	Digest     string `bun:"digest"`
	Size       int64  `bun:"size"`
	StorageKey string `bun:"storage_key"`
}

func (r blobRow) blob() ociregistry.Blob {
	return ociregistry.Blob{Digest: r.Digest, Size: r.Size, StorageKey: r.StorageKey}
}

// repoID returns the id of repo, or "" when it does not exist. With create it
// inserts the repository first.
func repoID(ctx context.Context, db bun.IDB, s ociregistry.Scope, repo string, create bool) (string, error) {
	find := func() (string, error) {
		var id string
		err := db.NewRaw(`SELECT id FROM oci_repos WHERE tenant_id = ? AND registry_id = ? AND name = ?`,
			s.TenantID, s.RegistryID, repo).Scan(ctx, &id)
		if errors.Is(err, sql.ErrNoRows) {
			return "", nil
		}
		return id, err
	}
	id, err := find()
	if err != nil || id != "" || !create {
		return id, err
	}
	if _, err := db.NewRaw(`INSERT INTO oci_repos (tenant_id, registry_id, name) VALUES (?, ?, ?)
		ON CONFLICT (registry_id, name) DO NOTHING`, s.TenantID, s.RegistryID, repo).Exec(ctx); err != nil {
		return "", err
	}
	return find()
}

func (st *Store) RepoExists(ctx context.Context, s ociregistry.Scope, repo string) (bool, error) {
	id, err := repoID(ctx, st.db, s, repo, false)
	return id != "", err
}

const blobsOfRepo = `SELECT b.digest, b.size, b.storage_key
	FROM oci_repo_blobs l
	JOIN oci_repos r ON r.id = l.repo_id
	JOIN oci_blobs b ON b.registry_id = l.registry_id AND b.digest = l.digest
	WHERE r.tenant_id = ? AND r.registry_id = ? AND r.name = ? AND l.hidden_at IS NULL`

func (st *Store) FindBlob(ctx context.Context, s ociregistry.Scope, repo, digest string) (ociregistry.Blob, error) {
	var row blobRow
	err := st.db.NewRaw(blobsOfRepo+` AND l.digest = ?`, s.TenantID, s.RegistryID, repo, digest).Scan(ctx, &row)
	if errors.Is(err, sql.ErrNoRows) {
		return ociregistry.Blob{}, ociregistry.ErrNotFound
	}
	return row.blob(), err
}

func (st *Store) FindBlobs(ctx context.Context, s ociregistry.Scope, repo string, digests []string) (map[string]ociregistry.Blob, error) {
	out := map[string]ociregistry.Blob{}
	if len(digests) == 0 {
		return out, nil
	}
	var rows []blobRow
	if err := st.db.NewRaw(blobsOfRepo+` AND l.digest IN (?)`, s.TenantID, s.RegistryID, repo, bun.List(digests)).Scan(ctx, &rows); err != nil {
		return nil, err
	}
	for _, r := range rows {
		out[r.Digest] = r.blob()
	}
	return out, nil
}

// recordBlob registers b if its digest is new, links it into repo and
// returns the blob the registry holds for the digest.
func recordBlob(ctx context.Context, tx bun.IDB, s ociregistry.Scope, repo string, b ociregistry.Blob) (ociregistry.Blob, error) {
	id, err := repoID(ctx, tx, s, repo, true)
	if err != nil {
		return ociregistry.Blob{}, err
	}
	// An existing digest keeps its object; the update restarts its grace
	// period and holds the row against a concurrent sweep.
	if _, err := tx.NewRaw(`INSERT INTO oci_blobs (tenant_id, registry_id, digest, size, storage_key) VALUES (?, ?, ?, ?, ?)
		ON CONFLICT (registry_id, digest) DO UPDATE SET touched_at = now()`, s.TenantID, s.RegistryID, b.Digest, b.Size, b.StorageKey).Exec(ctx); err != nil {
		return ociregistry.Blob{}, err
	}
	var row blobRow
	if err := tx.NewRaw(`SELECT digest, size, storage_key FROM oci_blobs WHERE tenant_id = ? AND registry_id = ? AND digest = ?`,
		s.TenantID, s.RegistryID, b.Digest).Scan(ctx, &row); err != nil {
		return ociregistry.Blob{}, err
	}
	if err := linkBlob(ctx, tx, s, id, b.Digest); err != nil {
		return ociregistry.Blob{}, err
	}
	return row.blob(), nil
}

func linkBlob(ctx context.Context, tx bun.IDB, s ociregistry.Scope, repoID, digest string) error {
	_, err := tx.NewRaw(`INSERT INTO oci_repo_blobs (tenant_id, registry_id, repo_id, digest) VALUES (?, ?, ?, ?)
		ON CONFLICT (repo_id, digest) DO UPDATE SET touched_at = now(), hidden_at = NULL`, s.TenantID, s.RegistryID, repoID, digest).Exec(ctx)
	return err
}

func (st *Store) RecordBlob(ctx context.Context, s ociregistry.Scope, repo string, b ociregistry.Blob) (ociregistry.Blob, error) {
	var stored ociregistry.Blob
	err := st.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) (err error) {
		stored, err = recordBlob(ctx, tx, s, repo, b)
		return err
	})
	return stored, err
}

func (st *Store) MountBlob(ctx context.Context, s ociregistry.Scope, repo, digest, from string) (bool, error) {
	mounted := false
	err := st.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		// Touching the source link is the visibility check: it holds the link
		// against a concurrent sweep until the new link exists.
		var res sql.Result
		var err error
		if from != "" {
			res, err = tx.NewRaw(`UPDATE oci_repo_blobs l SET touched_at = now() FROM oci_repos r
				WHERE r.id = l.repo_id AND r.tenant_id = ? AND r.registry_id = ? AND r.name = ? AND l.digest = ? AND l.hidden_at IS NULL`,
				s.TenantID, s.RegistryID, from, digest).Exec(ctx)
		} else {
			res, err = tx.NewRaw(`UPDATE oci_repo_blobs SET touched_at = now()
				WHERE tenant_id = ? AND registry_id = ? AND digest = ? AND hidden_at IS NULL`,
				s.TenantID, s.RegistryID, digest).Exec(ctx)
		}
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return nil
		}
		id, err := repoID(ctx, tx, s, repo, true)
		if err != nil {
			return err
		}
		if _, err := tx.NewRaw(`UPDATE oci_blobs SET touched_at = now() WHERE tenant_id = ? AND registry_id = ? AND digest = ?`,
			s.TenantID, s.RegistryID, digest).Exec(ctx); err != nil {
			return err
		}
		mounted = true
		return linkBlob(ctx, tx, s, id, digest)
	})
	return mounted && err == nil, err
}

func (st *Store) BlobRefs(ctx context.Context, s ociregistry.Scope, digest string) (ociregistry.BlobRefs, error) {
	var r ociregistry.BlobRefs
	err := st.db.NewRaw(`SELECT
		(SELECT count(*) FROM oci_repo_blobs WHERE tenant_id = ? AND registry_id = ? AND digest = ?),
		(SELECT count(DISTINCT manifest_digest) FROM oci_manifest_refs
			WHERE tenant_id = ? AND registry_id = ? AND ref_digest = ? AND ref_kind <> 'child')`,
		s.TenantID, s.RegistryID, digest, s.TenantID, s.RegistryID, digest).Scan(ctx, &r.Repos, &r.Manifests)
	return r, err
}

type uploadRow struct {
	ID         string    `bun:"id"`
	Repo       string    `bun:"repo"`
	Actor      string    `bun:"actor"`
	Offset     int64     `bun:"offset_bytes"`
	Chunks     int       `bun:"chunks"`
	HashState  []byte    `bun:"hash_state"`
	ChunkKeys  []string  `bun:"chunk_keys,array"`
	ObjectKeys []string  `bun:"object_keys,array"`
	CreatedAt  time.Time `bun:"created_at"`
	UpdatedAt  time.Time `bun:"updated_at"`
	ExpiresAt  time.Time `bun:"expires_at"`
}

func (r uploadRow) upload() ociregistry.Upload {
	return ociregistry.Upload{ID: r.ID, Repo: r.Repo, Actor: r.Actor, Offset: r.Offset, Chunks: r.Chunks, HashState: r.HashState,
		ChunkKeys: r.ChunkKeys, ObjectKeys: r.ObjectKeys,
		CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt, ExpiresAt: r.ExpiresAt}
}

// ownUpload keeps a query to the sessions ctx's actor may use: the ones it
// started, and those with no recorded actor (see Upload.Actor).
const ownUpload = ` AND (u.actor = '' OR u.actor = ?)`

const uploadColumns = `u.id, r.name AS repo, u.actor, u.offset_bytes, u.chunks, u.hash_state, u.chunk_keys, u.object_keys, u.created_at, u.updated_at, u.expires_at`

func validID(id string) bool {
	_, err := uuid.Parse(id)
	return err == nil
}

func (st *Store) CreateUpload(ctx context.Context, s ociregistry.Scope, u ociregistry.Upload) error {
	return st.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		id, err := repoID(ctx, tx, s, u.Repo, true)
		if err != nil {
			return err
		}
		_, err = tx.NewRaw(`INSERT INTO oci_uploads (id, tenant_id, registry_id, repo_id, actor, created_at, updated_at, expires_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?)`, u.ID, s.TenantID, s.RegistryID, id, u.Actor, u.CreatedAt, u.UpdatedAt, u.ExpiresAt).Exec(ctx)
		return err
	})
}

func (st *Store) GetUpload(ctx context.Context, s ociregistry.Scope, repo, id string, now time.Time) (ociregistry.Upload, error) {
	if !validID(id) {
		return ociregistry.Upload{}, ociregistry.ErrUploadNotFound
	}
	var row uploadRow
	err := st.db.NewRaw(`SELECT `+uploadColumns+` FROM oci_uploads u JOIN oci_repos r ON r.id = u.repo_id
		WHERE u.id = ? AND u.tenant_id = ? AND u.registry_id = ? AND r.name = ? AND u.expires_at > ?`+ownUpload,
		id, s.TenantID, s.RegistryID, repo, now, ociregistry.ActorFrom(ctx)).Scan(ctx, &row)
	if errors.Is(err, sql.ErrNoRows) {
		return ociregistry.Upload{}, ociregistry.ErrUploadNotFound
	}
	return row.upload(), err
}

func (st *Store) LeaseUpload(ctx context.Context, s ociregistry.Scope, repo, id string, now time.Time, ttl time.Duration) (ociregistry.Upload, error) {
	if !validID(id) {
		return ociregistry.Upload{}, ociregistry.ErrUploadNotFound
	}
	token := uuid.NewString()
	var row uploadRow
	err := st.db.NewRaw(`UPDATE oci_uploads u SET lease_token = ?, lease_until = ? FROM oci_repos r
		WHERE r.id = u.repo_id AND u.id = ? AND u.tenant_id = ? AND u.registry_id = ? AND r.name = ?
			AND u.expires_at > ? AND (u.lease_until IS NULL OR u.lease_until <= ?)`+ownUpload+`
		RETURNING `+uploadColumns, token, now.Add(ttl), id, s.TenantID, s.RegistryID, repo, now, now, ociregistry.ActorFrom(ctx)).Scan(ctx, &row)
	if errors.Is(err, sql.ErrNoRows) {
		cur, gerr := st.GetUpload(ctx, s, repo, id, now)
		if gerr != nil {
			return ociregistry.Upload{}, gerr
		}
		return cur, ociregistry.ErrUploadBusy
	}
	if err != nil {
		return ociregistry.Upload{}, err
	}
	u := row.upload()
	u.LeaseToken = token
	return u, nil
}

func (st *Store) CommitUpload(ctx context.Context, s ociregistry.Scope, u ociregistry.Upload, prevOffset int64) error {
	if !validID(u.ID) || !validID(u.LeaseToken) {
		return ociregistry.ErrLeaseLost
	}
	res, err := st.db.NewRaw(`UPDATE oci_uploads SET offset_bytes = ?, chunks = ?, hash_state = ?, chunk_keys = ?, updated_at = ?, expires_at = ?,
			lease_token = NULL, lease_until = NULL
		WHERE id = ? AND tenant_id = ? AND registry_id = ? AND lease_token = ? AND offset_bytes = ?`,
		u.Offset, u.Chunks, u.HashState, pgdialect.Array(u.ChunkKeys), u.UpdatedAt, u.ExpiresAt, u.ID, s.TenantID, s.RegistryID, u.LeaseToken, prevOffset).Exec(ctx)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ociregistry.ErrLeaseLost
	}
	return nil
}

func (st *Store) ReserveObject(ctx context.Context, s ociregistry.Scope, id, token, key string) error {
	if !validID(id) || !validID(token) {
		return ociregistry.ErrLeaseLost
	}
	res, err := st.db.NewRaw(`UPDATE oci_uploads SET object_keys = array_append(object_keys, ?::text)
		WHERE id = ? AND tenant_id = ? AND registry_id = ? AND lease_token = ?`, key, id, s.TenantID, s.RegistryID, token).Exec(ctx)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ociregistry.ErrLeaseLost
	}
	return nil
}

func (st *Store) ReleaseUpload(ctx context.Context, s ociregistry.Scope, id, token string) error {
	if !validID(id) || !validID(token) {
		return nil
	}
	_, err := st.db.NewRaw(`UPDATE oci_uploads SET lease_token = NULL, lease_until = NULL
		WHERE id = ? AND tenant_id = ? AND registry_id = ? AND lease_token = ?`, id, s.TenantID, s.RegistryID, token).Exec(ctx)
	return err
}

func (st *Store) FinishUpload(ctx context.Context, s ociregistry.Scope, repo string, b ociregistry.Blob, id, token string) (ociregistry.Blob, error) {
	if !validID(id) || !validID(token) {
		return ociregistry.Blob{}, ociregistry.ErrLeaseLost
	}
	var stored ociregistry.Blob
	err := st.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		res, err := tx.NewRaw(`DELETE FROM oci_uploads WHERE id = ? AND tenant_id = ? AND registry_id = ? AND lease_token = ?`,
			id, s.TenantID, s.RegistryID, token).Exec(ctx)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return ociregistry.ErrLeaseLost
		}
		stored, err = recordBlob(ctx, tx, s, repo, b)
		return err
	})
	return stored, err
}

func (st *Store) DeleteUpload(ctx context.Context, s ociregistry.Scope, id string) (ociregistry.Upload, error) {
	if !validID(id) {
		return ociregistry.Upload{}, ociregistry.ErrUploadNotFound
	}
	var row uploadRow
	err := st.db.NewRaw(`DELETE FROM oci_uploads u USING oci_repos r
		WHERE r.id = u.repo_id AND u.id = ? AND u.tenant_id = ? AND u.registry_id = ?
		RETURNING `+uploadColumns, id, s.TenantID, s.RegistryID).Scan(ctx, &row)
	if errors.Is(err, sql.ErrNoRows) {
		return ociregistry.Upload{}, ociregistry.ErrUploadNotFound
	}
	return row.upload(), err
}

func (st *Store) ExpiredUploads(ctx context.Context, s ociregistry.Scope, now time.Time, limit int) ([]ociregistry.Upload, error) {
	var rows []uploadRow
	err := st.db.NewRaw(`SELECT `+uploadColumns+` FROM oci_uploads u JOIN oci_repos r ON r.id = u.repo_id
		WHERE u.tenant_id = ? AND u.registry_id = ? AND u.expires_at <= ? ORDER BY u.expires_at LIMIT ?`,
		s.TenantID, s.RegistryID, now, limit).Scan(ctx, &rows)
	out := make([]ociregistry.Upload, len(rows))
	for i, r := range rows {
		out[i] = r.upload()
	}
	return out, err
}

type manifestRow struct {
	Digest        string         `bun:"digest"`
	MediaType     string         `bun:"media_type"`
	Size          int64          `bun:"size"`
	StorageKey    string         `bun:"storage_key"`
	ArtifactType  string         `bun:"artifact_type"`
	SubjectDigest sql.NullString `bun:"subject_digest"`
	Annotations   string         `bun:"annotations"`
	CreatedAt     time.Time      `bun:"created_at"`
}

func (r manifestRow) manifest() ociregistry.Manifest {
	m := ociregistry.Manifest{Digest: r.Digest, MediaType: r.MediaType, Size: r.Size, StorageKey: r.StorageKey,
		ArtifactType: r.ArtifactType, SubjectDigest: r.SubjectDigest.String, CreatedAt: r.CreatedAt}
	if r.Annotations != "" && r.Annotations != "{}" {
		_ = json.Unmarshal([]byte(r.Annotations), &m.Annotations)
	}
	return m
}

const manifestColumns = `m.digest, m.media_type, m.size, m.storage_key, m.artifact_type, m.subject_digest, m.annotations::text AS annotations, m.created_at`

func (st *Store) FindManifest(ctx context.Context, s ociregistry.Scope, repo, digest string) (ociregistry.Manifest, error) {
	var row manifestRow
	err := st.db.NewRaw(`SELECT `+manifestColumns+` FROM oci_repo_manifests rm
		JOIN oci_repos r ON r.id = rm.repo_id
		JOIN oci_manifests m ON m.registry_id = rm.registry_id AND m.digest = rm.digest
		WHERE r.tenant_id = ? AND r.registry_id = ? AND r.name = ? AND rm.digest = ? AND rm.removed_at IS NULL`,
		s.TenantID, s.RegistryID, repo, digest).Scan(ctx, &row)
	if errors.Is(err, sql.ErrNoRows) {
		return ociregistry.Manifest{}, ociregistry.ErrNotFound
	}
	return row.manifest(), err
}

func (st *Store) FindTag(ctx context.Context, s ociregistry.Scope, repo, tag string) (ociregistry.Manifest, error) {
	var row manifestRow
	err := st.db.NewRaw(`SELECT `+manifestColumns+` FROM oci_tags t
		JOIN oci_repos r ON r.id = t.repo_id
		JOIN oci_manifests m ON m.registry_id = t.registry_id AND m.digest = t.manifest_digest
		JOIN oci_repo_manifests rm ON rm.repo_id = t.repo_id AND rm.digest = t.manifest_digest
		WHERE r.tenant_id = ? AND r.registry_id = ? AND r.name = ? AND t.tag = ? AND t.removed_at IS NULL AND rm.removed_at IS NULL`,
		s.TenantID, s.RegistryID, repo, tag).Scan(ctx, &row)
	if errors.Is(err, sql.ErrNoRows) {
		return ociregistry.Manifest{}, ociregistry.ErrNotFound
	}
	return row.manifest(), err
}

func (st *Store) FindManifests(ctx context.Context, s ociregistry.Scope, repo string, digests []string) (map[string]bool, error) {
	out := map[string]bool{}
	if len(digests) == 0 {
		return out, nil
	}
	var found []string
	err := st.db.NewRaw(`SELECT rm.digest FROM oci_repo_manifests rm JOIN oci_repos r ON r.id = rm.repo_id
		WHERE r.tenant_id = ? AND r.registry_id = ? AND r.name = ? AND rm.digest IN (?) AND rm.removed_at IS NULL`,
		s.TenantID, s.RegistryID, repo, bun.List(digests)).Scan(ctx, &found)
	for _, d := range found {
		out[d] = true
	}
	return out, err
}

// missingRef returns the first reference of kind in refs that table does not
// hold for the repository, locking the rows that exist so a concurrent removal
// waits for this transaction.
func missingRef(ctx context.Context, tx bun.Tx, table, repoID string, kind ociregistry.RefKind, refs []ociregistry.Ref) (*ociregistry.MissingRefError, error) {
	var digests []string
	for _, r := range refs {
		if (r.Kind == ociregistry.RefChild) == (kind == ociregistry.RefChild) {
			digests = append(digests, r.Digest)
		}
	}
	if len(digests) == 0 {
		return nil, nil
	}
	live := "hidden_at IS NULL"
	if table == "oci_repo_manifests" {
		live = "removed_at IS NULL"
	}
	var have []string
	if err := tx.NewRaw(`SELECT digest FROM `+table+` WHERE repo_id = ? AND digest IN (?) AND `+live+` FOR SHARE`, repoID, bun.List(digests)).Scan(ctx, &have); err != nil {
		return nil, err
	}
	held := map[string]bool{}
	for _, d := range have {
		held[d] = true
	}
	for _, r := range refs {
		if (r.Kind == ociregistry.RefChild) == (kind == ociregistry.RefChild) && !held[r.Digest] {
			return &ociregistry.MissingRefError{Kind: r.Kind, Digest: r.Digest}, nil
		}
	}
	return nil, nil
}

// checkNotRemoved locks repo's link to the digest and refuses a digest that
// was removed with a tombstone, or purged. It reports whether the digest is
// held but removed (by cleanup), for the caller to bring back.
func checkNotRemoved(ctx context.Context, tx bun.Tx, s ociregistry.Scope, repoID, repo, digest string) (revive bool, err error) {
	var removedAt sql.NullTime
	var tombstoned bool
	err = tx.NewRaw(`SELECT removed_at, tombstoned FROM oci_repo_manifests WHERE repo_id = ? AND digest = ? FOR UPDATE`,
		repoID, digest).Scan(ctx, &removedAt, &tombstoned)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		purged, err := tombstonespg.IsTombstoned(ctx, tx, s.TenantID, s.RegistryID, ecosystem.Docker, repo, digest)
		if err != nil {
			return false, err
		}
		if purged {
			return false, &ociregistry.ManifestRemovedError{Digest: digest}
		}
		return false, nil
	case err != nil:
		return false, err
	case removedAt.Valid && tombstoned:
		return false, &ociregistry.ManifestRemovedError{Digest: digest}
	}
	return removedAt.Valid, nil
}

// checkSubjectLive refuses a referrer whose subject was removed from the
// repository, or purged: the removal took the subject's referrers with it, and
// one pushed afterwards would outlive it. A subject the repository never held
// is allowed. The share lock on the subject's link makes a concurrent removal
// of it wait, and then take this referrer along.
func checkSubjectLive(ctx context.Context, tx bun.Tx, s ociregistry.Scope, repoID, repo string, m ociregistry.Manifest) error {
	if m.SubjectDigest == "" {
		return nil
	}
	var removedAt sql.NullTime
	err := tx.NewRaw(`SELECT removed_at FROM oci_repo_manifests WHERE repo_id = ? AND digest = ? FOR SHARE`,
		repoID, m.SubjectDigest).Scan(ctx, &removedAt)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		purged, err := tombstonespg.IsTombstoned(ctx, tx, s.TenantID, s.RegistryID, ecosystem.Docker, repo, m.SubjectDigest)
		if err != nil {
			return err
		}
		if purged {
			return &ociregistry.ManifestRemovedError{Digest: m.Digest}
		}
		return nil
	case err != nil:
		return err
	case removedAt.Valid:
		return &ociregistry.ManifestRemovedError{Digest: m.Digest}
	}
	return nil
}

func (st *Store) PutManifest(ctx context.Context, s ociregistry.Scope, repo string, m ociregistry.Manifest, tag string) (string, error) {
	annotations, err := json.Marshal(m.Annotations)
	if err != nil {
		return "", err
	}
	if m.Annotations == nil {
		annotations = []byte("{}")
	}
	var subject any
	if m.SubjectDigest != "" {
		subject = m.SubjectDigest
	}
	var key string
	err = st.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		id, err := repoID(ctx, tx, s, repo, true)
		if err != nil {
			return err
		}
		if err := checkSubjectLive(ctx, tx, s, id, repo, m); err != nil {
			return err
		}
		revive, err := checkNotRemoved(ctx, tx, s, id, repo, m.Digest)
		if err != nil {
			return err
		}
		for _, check := range []struct {
			table string
			kind  ociregistry.RefKind
		}{{"oci_repo_blobs", ociregistry.RefLayer}, {"oci_repo_manifests", ociregistry.RefChild}} {
			missing, err := missingRef(ctx, tx, check.table, id, check.kind, m.Refs)
			if err != nil {
				return err
			}
			if missing != nil {
				return missing
			}
		}
		if _, err := tx.NewRaw(`INSERT INTO oci_manifests (tenant_id, registry_id, digest, media_type, size, storage_key, artifact_type, subject_digest, annotations)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?::jsonb) ON CONFLICT (registry_id, digest) DO NOTHING`,
			s.TenantID, s.RegistryID, m.Digest, m.MediaType, m.Size, m.StorageKey, m.ArtifactType, subject, string(annotations)).Exec(ctx); err != nil {
			return err
		}
		if err := tx.NewRaw(`SELECT storage_key FROM oci_manifests WHERE registry_id = ? AND digest = ?`, s.RegistryID, m.Digest).Scan(ctx, &key); err != nil {
			return err
		}
		var blobDigests []string
		for _, r := range m.Refs {
			if _, err := tx.NewRaw(`INSERT INTO oci_manifest_refs (tenant_id, registry_id, manifest_digest, ref_kind, ref_digest)
				VALUES (?, ?, ?, ?, ?) ON CONFLICT DO NOTHING`, s.TenantID, s.RegistryID, m.Digest, string(r.Kind), r.Digest).Exec(ctx); err != nil {
				return err
			}
			if r.Kind != ociregistry.RefChild {
				blobDigests = append(blobDigests, r.Digest)
			}
		}
		if len(blobDigests) > 0 {
			if _, err := tx.NewRaw(`UPDATE oci_repo_blobs SET touched_at = now() WHERE repo_id = ? AND digest IN (?)`,
				id, bun.List(blobDigests)).Exec(ctx); err != nil {
				return err
			}
		}
		if _, err := tx.NewRaw(`INSERT INTO oci_repo_manifests (tenant_id, registry_id, repo_id, digest) VALUES (?, ?, ?, ?)
			ON CONFLICT (repo_id, digest) DO NOTHING`, s.TenantID, s.RegistryID, id, m.Digest).Exec(ctx); err != nil {
			return err
		}
		if revive {
			if _, err := tx.NewRaw(`UPDATE oci_repo_manifests SET removed_at = NULL, removed_by = '' WHERE repo_id = ? AND digest = ?`,
				id, m.Digest).Exec(ctx); err != nil {
				return err
			}
		}
		if tag == "" {
			return nil
		}
		_, err = tx.NewRaw(`INSERT INTO oci_tags (tenant_id, registry_id, repo_id, tag, manifest_digest) VALUES (?, ?, ?, ?, ?)
			ON CONFLICT (repo_id, tag) DO UPDATE SET manifest_digest = EXCLUDED.manifest_digest, updated_at = now(), removed_at = NULL`,
			s.TenantID, s.RegistryID, id, tag, m.Digest).Exec(ctx)
		return err
	})
	return key, err
}

func (st *Store) ListTags(ctx context.Context, s ociregistry.Scope, repo, last string, limit int) ([]string, error) {
	var tags []string
	err := st.db.NewRaw(`SELECT t.tag FROM oci_tags t JOIN oci_repos r ON r.id = t.repo_id
		WHERE r.tenant_id = ? AND r.registry_id = ? AND r.name = ? AND t.tag > ? COLLATE "C" AND t.removed_at IS NULL
		ORDER BY t.tag LIMIT ?`, s.TenantID, s.RegistryID, repo, last, limit).Scan(ctx, &tags)
	return tags, err
}

// DeleteRegistryRows removes every row of the registry, children before the
// rows they reference. Calling it again deletes nothing.
func (st *Store) DeleteRegistryRows(ctx context.Context, tenantID, registryID string) error {
	return st.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		for _, table := range []string{
			"oci_uploads", "oci_tags", "oci_manifest_refs", "oci_repo_manifests",
			"oci_manifests", "oci_repo_blobs", "oci_blobs", "oci_pending_deletes", "oci_repos",
		} {
			if _, err := tx.ExecContext(ctx, "DELETE FROM "+table+" WHERE tenant_id = ? AND registry_id = ?", tenantID, registryID); err != nil {
				return err
			}
		}
		return nil
	})
}

func (st *Store) DeleteTag(ctx context.Context, s ociregistry.Scope, repo, tag string) error {
	res, err := st.db.NewRaw(`DELETE FROM oci_tags t USING oci_repos r
		WHERE r.id = t.repo_id AND r.tenant_id = ? AND r.registry_id = ? AND r.name = ? AND t.tag = ?`,
		s.TenantID, s.RegistryID, repo, tag).Exec(ctx)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ociregistry.ErrNotFound
	}
	return nil
}

func (st *Store) UnlinkBlob(ctx context.Context, s ociregistry.Scope, repo, digest string) error {
	return st.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		id, err := repoID(ctx, tx, s, repo, false)
		if err != nil {
			return err
		}
		if id == "" {
			return ociregistry.ErrNotFound
		}
		// The row lock serialises with PutManifest, which takes a share lock
		// on every blob link it names.
		var linked string
		err = tx.NewRaw(`SELECT digest FROM oci_repo_blobs WHERE repo_id = ? AND digest = ? FOR UPDATE`, id, digest).Scan(ctx, &linked)
		if errors.Is(err, sql.ErrNoRows) {
			return ociregistry.ErrNotFound
		}
		if err != nil {
			return err
		}
		var holder string
		err = tx.NewRaw(`SELECT rm.digest FROM oci_repo_manifests rm
			JOIN oci_manifest_refs f ON f.registry_id = rm.registry_id AND f.manifest_digest = rm.digest
			WHERE rm.repo_id = ? AND rm.removed_at IS NULL AND f.ref_digest = ? AND f.ref_kind <> 'child' ORDER BY rm.digest LIMIT 1`, id, digest).Scan(ctx, &holder)
		if err == nil {
			return &ociregistry.BlobReferencedError{Manifest: holder}
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		_, err = tx.NewRaw(`DELETE FROM oci_repo_blobs WHERE repo_id = ? AND digest = ?`, id, digest).Exec(ctx)
		return err
	})
}

// referrerRow is a referrer and the push time its page token carries.
type referrerRow struct {
	manifestRow
	PushedAt time.Time `bun:"pushed_at"`
}

// A referrers page token is the push time (Unix microseconds, the
// precision of timestamptz) and digest of the last referrer of the page:
// the key the listing is ordered by.
func referrerToken(r referrerRow) string {
	return strconv.FormatInt(r.PushedAt.UnixMicro(), 10) + "." + r.Digest
}

func parseReferrerToken(token string) (time.Time, string, error) {
	micros, digest, ok := strings.Cut(token, ".")
	n, err := strconv.ParseInt(micros, 10, 64)
	if !ok || err != nil || digest == "" {
		return time.Time{}, "", ociregistry.ErrInvalidPage
	}
	return time.UnixMicro(n), digest, nil
}

func (st *Store) Referrers(ctx context.Context, s ociregistry.Scope, repo, subject, artifactType, after string, limit int) ([]ociregistry.Manifest, string, error) {
	limit = max(limit, 1)
	args := []any{subject, s.TenantID, s.RegistryID, repo, subject, artifactType, artifactType}
	keyset := ""
	if after != "" {
		afterAt, afterDigest, err := parseReferrerToken(after)
		if err != nil {
			return nil, "", err
		}
		keyset = "AND (rm.pushed_at, rm.digest) > (?, ?)"
		args = append(args, afterAt, afterDigest)
	}
	args = append(args, limit+1)
	// One pass: the referrers through the subject index, each one's
	// repository link by its key. Joining oci_manifests a second time by
	// digest let the planner, with no statistics yet for a new registry,
	// rescan the registry's manifests for every row of the page.
	var rows []referrerRow
	err := st.db.NewRaw(`SELECT `+manifestColumns+`, rm.pushed_at FROM oci_repos r
		JOIN oci_manifests m ON m.registry_id = r.registry_id AND m.subject_digest = ?
		JOIN oci_repo_manifests rm ON rm.repo_id = r.id AND rm.digest = m.digest
		WHERE r.tenant_id = ? AND r.registry_id = ? AND r.name = ?
			AND rm.removed_at IS NULL
			AND NOT EXISTS (SELECT 1 FROM oci_repo_manifests s WHERE s.repo_id = r.id AND s.digest = ? AND s.removed_at IS NOT NULL)
			AND (? = '' OR m.artifact_type = ?)
			`+keyset+`
		ORDER BY rm.pushed_at, rm.digest LIMIT ?`,
		args...).Scan(ctx, &rows)
	if err != nil {
		return nil, "", err
	}
	next := ""
	if len(rows) > limit {
		rows = rows[:limit]
		next = referrerToken(rows[limit-1])
	}
	out := make([]ociregistry.Manifest, len(rows))
	for i, r := range rows {
		out[i] = r.manifest()
	}
	return out, next, nil
}
