package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/uptrace/bun"

	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/ociregistry"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/tombstones"
	tombstonespg "github.com/kurra-dev/kurra/internal/tombstones/postgres"
)

// namedInRepo is true when a manifest of the repository, live or removed, still
// names the blob as its config or a layer. Its two parameters are the repo id
// and the digest.
const namedInRepo = `EXISTS (SELECT 1 FROM oci_repo_manifests rm
	JOIN oci_manifest_refs f ON f.registry_id = rm.registry_id AND f.manifest_digest = rm.digest
	WHERE rm.repo_id = ? AND f.ref_digest = ? AND f.ref_kind <> 'child')`

// referrerChain selects the digests of the live manifests of a repository that
// have the manifest, or a referrer of it, as their subject. Its parameters are
// the repo id, the subject digest and the repo id again.
const referrerChain = `WITH RECURSIVE chain(digest) AS (
		SELECT m.digest FROM oci_repo_manifests rm
			JOIN oci_manifests m ON m.registry_id = rm.registry_id AND m.digest = rm.digest
			WHERE rm.repo_id = ? AND rm.removed_at IS NULL AND m.subject_digest = ?
		UNION
		SELECT m.digest FROM chain c
			JOIN oci_manifests m ON m.subject_digest = c.digest
			JOIN oci_repo_manifests rm ON rm.registry_id = m.registry_id AND rm.digest = m.digest
			WHERE rm.repo_id = ? AND rm.removed_at IS NULL
	) SELECT digest FROM chain ORDER BY digest`

// RemoveManifest removes the manifest and, with it, every referrer of it, so
// an artifact attached to a removed image cannot keep its content readable.
// Referrers are removed without a tombstone: restoring the subject brings them
// back.
func (st *Store) RemoveManifest(ctx context.Context, s ociregistry.Scope, repo, digest string, r ociregistry.Removal) error {
	return st.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		id, err := repoID(ctx, tx, s, repo, false)
		if err != nil {
			return err
		}
		if id == "" {
			return ociregistry.ErrNotFound
		}
		if err := removeLink(ctx, tx, s, id, digest, r, !r.Cleanup); err != nil {
			return err
		}
		if !r.Cleanup {
			if _, _, err := tombstonespg.Add(ctx, tx, s.TenantID, s.RegistryID, ecosystem.Docker, repo, digest, tombstones.KindRemoved, r.Reason, r.By); err != nil {
				return err
			}
		}
		var referrers []string
		if err := tx.NewRaw(referrerChain, id, digest, id).Scan(ctx, &referrers); err != nil {
			return err
		}
		for _, d := range referrers {
			if err := removeLink(ctx, tx, s, id, d, r, false); err != nil {
				return err
			}
		}
		return nil
	})
}

// removeLink marks the repository's link to the manifest removed, with its
// tags, and hides the blobs no live manifest of the repository names any more,
// so a removed image cannot be read through its layers.
func removeLink(ctx context.Context, tx bun.Tx, s ociregistry.Scope, repoID, digest string, r ociregistry.Removal, tombstoned bool) error {
	res, err := tx.NewRaw(`UPDATE oci_repo_manifests SET removed_at = ?, removed_by = ?, tombstoned = ?
		WHERE repo_id = ? AND digest = ? AND removed_at IS NULL`, r.Now, r.By, tombstoned, repoID, digest).Exec(ctx)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ociregistry.ErrNotFound
	}
	if _, err := tx.NewRaw(`UPDATE oci_tags SET removed_at = ? WHERE repo_id = ? AND manifest_digest = ? AND removed_at IS NULL`,
		r.Now, repoID, digest).Exec(ctx); err != nil {
		return err
	}
	_, err = tx.NewRaw(`UPDATE oci_repo_blobs l SET hidden_at = ?
		WHERE l.repo_id = ? AND l.hidden_at IS NULL
		AND l.digest IN (SELECT ref_digest FROM oci_manifest_refs WHERE registry_id = ? AND manifest_digest = ? AND ref_kind <> 'child')
		AND NOT EXISTS (SELECT 1 FROM oci_repo_manifests rm
			JOIN oci_manifest_refs f ON f.registry_id = rm.registry_id AND f.manifest_digest = rm.digest
			WHERE rm.repo_id = l.repo_id AND rm.removed_at IS NULL AND f.ref_digest = l.digest AND f.ref_kind <> 'child')`,
		r.Now, repoID, s.RegistryID, digest).Exec(ctx)
	return err
}

func (st *Store) RestoreManifest(ctx context.Context, s ociregistry.Scope, repo, digest string, cutoff time.Time) error {
	return st.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		id, err := repoID(ctx, tx, s, repo, false)
		if err != nil {
			return err
		}
		var removedAt sql.NullTime
		var tombstoned bool
		if id != "" {
			err = tx.NewRaw(`SELECT removed_at, tombstoned FROM oci_repo_manifests WHERE repo_id = ? AND digest = ? FOR UPDATE`,
				id, digest).Scan(ctx, &removedAt, &tombstoned)
		} else {
			err = sql.ErrNoRows
		}
		switch {
		case errors.Is(err, sql.ErrNoRows):
			purged, err := tombstonespg.IsTombstoned(ctx, tx, s.TenantID, s.RegistryID, ecosystem.Docker, repo, digest)
			if err != nil {
				return err
			}
			if purged {
				return ociregistry.ErrPurged
			}
			return ociregistry.ErrNotFound
		case err != nil:
			return err
		case !removedAt.Valid:
			return ociregistry.ErrNotRemoved
		case !removedAt.Time.After(cutoff):
			return ociregistry.ErrRetentionEnded
		}
		if complete, err := restorable(ctx, tx, s, id, digest, true); err != nil {
			return err
		} else if !complete {
			return ociregistry.ErrIncomplete
		}
		if err := restoreLink(ctx, tx, s, id, digest, removedAt.Time); err != nil {
			return err
		}
		if tombstoned {
			if _, err := tombstonespg.ClearRemoved(ctx, tx, s.TenantID, s.RegistryID, ecosystem.Docker, repo, digest); err != nil {
				return err
			}
		}
		// Bring back the referrers the removal took with it; one whose content
		// is gone stays removed.
		var referrers []string
		if err := tx.NewRaw(`WITH RECURSIVE chain(digest) AS (
				SELECT m.digest FROM oci_repo_manifests rm
					JOIN oci_manifests m ON m.registry_id = rm.registry_id AND m.digest = rm.digest
					WHERE rm.repo_id = ? AND rm.removed_at = ? AND NOT rm.tombstoned AND m.subject_digest = ?
				UNION
				SELECT m.digest FROM chain c
					JOIN oci_manifests m ON m.subject_digest = c.digest
					JOIN oci_repo_manifests rm ON rm.registry_id = m.registry_id AND rm.digest = m.digest
					WHERE rm.repo_id = ? AND rm.removed_at = ? AND NOT rm.tombstoned
			) SELECT digest FROM chain ORDER BY digest`,
			id, removedAt.Time, digest, id, removedAt.Time).Scan(ctx, &referrers); err != nil {
			return err
		}
		for _, d := range referrers {
			if complete, err := restorable(ctx, tx, s, id, d, false); err != nil {
				return err
			} else if complete {
				if err := restoreLink(ctx, tx, s, id, d, removedAt.Time); err != nil {
					return err
				}
			}
		}
		return nil
	})
}

// restorable reports whether everything the removed manifest names is still in
// the repository, and, when checkSubject is set, its subject is live if it has
// one: a referrer is not brought back under a removed subject.
func restorable(ctx context.Context, tx bun.Tx, s ociregistry.Scope, repoID, digest string, checkSubject bool) (bool, error) {
	var gone bool
	if err := tx.NewRaw(`SELECT EXISTS (SELECT 1 FROM oci_manifest_refs f WHERE f.registry_id = ? AND f.manifest_digest = ?
			AND ((f.ref_kind <> 'child' AND NOT EXISTS (SELECT 1 FROM oci_repo_blobs l WHERE l.repo_id = ? AND l.digest = f.ref_digest))
				OR (f.ref_kind = 'child' AND NOT EXISTS (SELECT 1 FROM oci_repo_manifests c
					WHERE c.repo_id = ? AND c.digest = f.ref_digest AND c.removed_at IS NULL))))
		OR (? AND EXISTS (SELECT 1 FROM oci_manifests m
			JOIN oci_repo_manifests p ON p.registry_id = m.registry_id AND p.digest = m.subject_digest
			WHERE m.registry_id = ? AND m.digest = ? AND p.repo_id = ? AND p.removed_at IS NOT NULL))`,
		s.RegistryID, digest, repoID, repoID, checkSubject, s.RegistryID, digest, repoID).Scan(ctx, &gone); err != nil {
		return false, err
	}
	return !gone, nil
}

// restoreLink brings the repository's link to the manifest back, with the tags
// and blob links the removal at removedAt took.
func restoreLink(ctx context.Context, tx bun.Tx, s ociregistry.Scope, repoID, digest string, removedAt time.Time) error {
	if _, err := tx.NewRaw(`UPDATE oci_tags SET removed_at = NULL WHERE repo_id = ? AND manifest_digest = ? AND removed_at = ?`,
		repoID, digest, removedAt).Exec(ctx); err != nil {
		return err
	}
	if _, err := tx.NewRaw(`UPDATE oci_repo_blobs SET hidden_at = NULL, touched_at = now()
		WHERE repo_id = ? AND hidden_at IS NOT NULL
		AND digest IN (SELECT ref_digest FROM oci_manifest_refs WHERE registry_id = ? AND manifest_digest = ? AND ref_kind <> 'child')`,
		repoID, s.RegistryID, digest).Exec(ctx); err != nil {
		return err
	}
	_, err := tx.NewRaw(`UPDATE oci_repo_manifests SET removed_at = NULL, removed_by = '', tombstoned = false WHERE repo_id = ? AND digest = ?`,
		repoID, digest).Exec(ctx)
	return err
}

func (st *Store) PurgeManifest(ctx context.Context, s ociregistry.Scope, repo, digest string) error {
	return st.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		id, err := repoID(ctx, tx, s, repo, false)
		if err != nil {
			return err
		}
		if id == "" {
			return ociregistry.ErrNotFound
		}
		var removedAt sql.NullTime
		var tombstoned bool
		err = tx.NewRaw(`SELECT removed_at, tombstoned FROM oci_repo_manifests WHERE repo_id = ? AND digest = ? FOR UPDATE`,
			id, digest).Scan(ctx, &removedAt, &tombstoned)
		switch {
		case errors.Is(err, sql.ErrNoRows):
			return ociregistry.ErrNotFound
		case err != nil:
			return err
		case !removedAt.Valid:
			return ociregistry.ErrNotRemoved
		}
		if _, err := tx.NewRaw(`DELETE FROM oci_tags WHERE repo_id = ? AND manifest_digest = ?`, id, digest).Exec(ctx); err != nil {
			return err
		}
		if _, err := tx.NewRaw(`DELETE FROM oci_repo_manifests WHERE repo_id = ? AND digest = ?`, id, digest).Exec(ctx); err != nil {
			return err
		}
		if tombstoned {
			if _, _, err := tombstonespg.Add(ctx, tx, s.TenantID, s.RegistryID, ecosystem.Docker, repo, digest, tombstones.KindPurged, "purged", ""); err != nil {
				return err
			}
		}
		// The shared manifest goes once no repository holds the digest. The
		// row lock makes a concurrent push of it wait.
		var key string
		err = tx.NewRaw(`SELECT storage_key FROM oci_manifests WHERE registry_id = ? AND digest = ? FOR UPDATE`, s.RegistryID, digest).Scan(ctx, &key)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		var held bool
		if err := tx.NewRaw(`SELECT EXISTS (SELECT 1 FROM oci_repo_manifests WHERE registry_id = ? AND digest = ?)`, s.RegistryID, digest).Scan(ctx, &held); err != nil {
			return err
		}
		if held {
			return nil
		}
		if _, err := tx.NewRaw(`DELETE FROM oci_manifest_refs WHERE registry_id = ? AND manifest_digest = ?`, s.RegistryID, digest).Exec(ctx); err != nil {
			return err
		}
		if _, err := tx.NewRaw(`DELETE FROM oci_manifests WHERE registry_id = ? AND digest = ?`, s.RegistryID, digest).Exec(ctx); err != nil {
			return err
		}
		return queueDelete(ctx, tx, s, key)
	})
}

// queueDelete records an object that must be deleted from the bucket now that
// its row is gone.
func queueDelete(ctx context.Context, tx bun.Tx, s ociregistry.Scope, key string) error {
	_, err := tx.NewRaw(`INSERT INTO oci_pending_deletes (tenant_id, registry_id, storage_key) VALUES (?, ?, ?)
		ON CONFLICT DO NOTHING`, s.TenantID, s.RegistryID, key).Exec(ctx)
	return err
}

type repoManifestRow struct {
	Repo       string       `bun:"repo"`
	Digest     string       `bun:"digest"`
	PushedAt   time.Time    `bun:"pushed_at"`
	RemovedAt  sql.NullTime `bun:"removed_at"`
	Tombstoned bool         `bun:"tombstoned"`
}

const repoManifestColumns = `r.name AS repo, rm.digest, rm.pushed_at, rm.removed_at, rm.tombstoned`

func repoManifests(rows []repoManifestRow) []ociregistry.RepoManifest {
	out := make([]ociregistry.RepoManifest, len(rows))
	for i, r := range rows {
		out[i] = ociregistry.RepoManifest{Repo: r.Repo, Digest: r.Digest, PushedAt: r.PushedAt, RemovedAt: r.RemovedAt.Time, Tombstoned: r.Tombstoned}
	}
	return out
}

func (st *Store) ListManifests(ctx context.Context, s ociregistry.Scope, repo string, removed bool) ([]ociregistry.RepoManifest, error) {
	state := "rm.removed_at IS NULL"
	if removed {
		state = "rm.removed_at IS NOT NULL"
	}
	var rows []repoManifestRow
	err := st.db.NewRaw(`SELECT `+repoManifestColumns+` FROM oci_repo_manifests rm JOIN oci_repos r ON r.id = rm.repo_id
		WHERE r.tenant_id = ? AND r.registry_id = ? AND r.name = ? AND `+state+` ORDER BY rm.digest`,
		s.TenantID, s.RegistryID, repo).Scan(ctx, &rows)
	return repoManifests(rows), err
}

func (st *Store) ExpiredRemovals(ctx context.Context, s ociregistry.Scope, cutoff time.Time, limit int) ([]ociregistry.RepoManifest, error) {
	var rows []repoManifestRow
	err := st.db.NewRaw(`SELECT `+repoManifestColumns+` FROM oci_repo_manifests rm JOIN oci_repos r ON r.id = rm.repo_id
		WHERE rm.tenant_id = ? AND rm.registry_id = ? AND rm.removed_at <= ? ORDER BY rm.removed_at, r.name, rm.digest LIMIT ?`,
		s.TenantID, s.RegistryID, cutoff, limit).Scan(ctx, &rows)
	return repoManifests(rows), err
}

func (st *Store) UntaggedManifests(ctx context.Context, s ociregistry.Scope, pushedBefore time.Time, limit int) ([]ociregistry.RepoManifest, error) {
	var rows []repoManifestRow
	err := st.db.NewRaw(`SELECT `+repoManifestColumns+` FROM oci_repo_manifests rm
		JOIN oci_repos r ON r.id = rm.repo_id
		JOIN oci_manifests m ON m.registry_id = rm.registry_id AND m.digest = rm.digest
		WHERE rm.tenant_id = ? AND rm.registry_id = ? AND rm.removed_at IS NULL AND rm.pushed_at < ?
		AND NOT EXISTS (SELECT 1 FROM oci_tags t WHERE t.repo_id = rm.repo_id AND t.manifest_digest = rm.digest AND t.removed_at IS NULL)
		AND NOT EXISTS (SELECT 1 FROM oci_manifest_refs f
			JOIN oci_repo_manifests p ON p.registry_id = f.registry_id AND p.digest = f.manifest_digest
			WHERE p.repo_id = rm.repo_id AND p.removed_at IS NULL AND f.ref_kind = 'child' AND f.ref_digest = rm.digest)
		AND NOT (m.subject_digest IS NOT NULL AND EXISTS (SELECT 1 FROM oci_repo_manifests s
			WHERE s.repo_id = rm.repo_id AND s.digest = m.subject_digest AND s.removed_at IS NULL))
		ORDER BY rm.pushed_at, r.name, rm.digest LIMIT ?`,
		s.TenantID, s.RegistryID, pushedBefore, limit).Scan(ctx, &rows)
	return repoManifests(rows), err
}

func (st *Store) TouchBlob(ctx context.Context, s ociregistry.Scope, repo, digest string, olderThan time.Time) error {
	res, err := st.db.NewRaw(`UPDATE oci_repo_blobs l SET touched_at = now() FROM oci_repos r
		WHERE r.id = l.repo_id AND r.tenant_id = ? AND r.registry_id = ? AND r.name = ? AND l.digest = ? AND l.touched_at < ?`,
		s.TenantID, s.RegistryID, repo, digest, olderThan).Exec(ctx)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil
	}
	_, err = st.db.NewRaw(`UPDATE oci_blobs SET touched_at = now() WHERE tenant_id = ? AND registry_id = ? AND digest = ?`,
		s.TenantID, s.RegistryID, digest).Exec(ctx)
	return err
}

type linkCandidate struct {
	RepoID string `bun:"repo_id"`
	Digest string `bun:"digest"`
}

// SweepBlobs picks candidates without a lock and then rechecks each in its own
// transaction. The recheck takes the row lock a manifest push takes a share
// lock of, so a push that has not committed yet is waited for, and the
// statements after the lock see what it wrote.
func (st *Store) SweepBlobs(ctx context.Context, s ociregistry.Scope, cutoff time.Time, limit int) (ociregistry.SweepResult, error) {
	var res ociregistry.SweepResult

	var links []linkCandidate
	if err := st.db.NewRaw(`SELECT l.repo_id, l.digest FROM oci_repo_blobs l
		WHERE l.tenant_id = ? AND l.registry_id = ? AND l.touched_at < ?
		AND NOT EXISTS (SELECT 1 FROM oci_repo_manifests rm
			JOIN oci_manifest_refs f ON f.registry_id = rm.registry_id AND f.manifest_digest = rm.digest
			WHERE rm.repo_id = l.repo_id AND f.ref_digest = l.digest AND f.ref_kind <> 'child')
		ORDER BY l.touched_at LIMIT ?`, s.TenantID, s.RegistryID, cutoff, limit).Scan(ctx, &links); err != nil {
		return res, err
	}
	for _, c := range links {
		var deleted bool
		err := st.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
			var locked string
			err := tx.NewRaw(`SELECT digest FROM oci_repo_blobs WHERE repo_id = ? AND digest = ? AND touched_at < ? FOR UPDATE`,
				c.RepoID, c.Digest, cutoff).Scan(ctx, &locked)
			if errors.Is(err, sql.ErrNoRows) {
				return nil
			}
			if err != nil {
				return err
			}
			var named bool
			if err := tx.NewRaw(`SELECT `+namedInRepo, c.RepoID, c.Digest).Scan(ctx, &named); err != nil || named {
				return err
			}
			_, err = tx.NewRaw(`DELETE FROM oci_repo_blobs WHERE repo_id = ? AND digest = ?`, c.RepoID, c.Digest).Exec(ctx)
			deleted = err == nil
			return err
		})
		if err != nil {
			return res, err
		}
		if deleted {
			res.Links++
		}
	}

	var blobs []string
	if err := st.db.NewRaw(`SELECT b.digest FROM oci_blobs b
		WHERE b.tenant_id = ? AND b.registry_id = ? AND b.touched_at < ?
		AND NOT EXISTS (SELECT 1 FROM oci_repo_blobs l WHERE l.registry_id = b.registry_id AND l.digest = b.digest)
		ORDER BY b.touched_at LIMIT ?`, s.TenantID, s.RegistryID, cutoff, limit).Scan(ctx, &blobs); err != nil {
		return res, err
	}
	for _, digest := range blobs {
		var deleted bool
		err := st.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
			var key string
			err := tx.NewRaw(`SELECT storage_key FROM oci_blobs WHERE registry_id = ? AND digest = ? AND touched_at < ? FOR UPDATE`,
				s.RegistryID, digest, cutoff).Scan(ctx, &key)
			if errors.Is(err, sql.ErrNoRows) {
				return nil
			}
			if err != nil {
				return err
			}
			var linked bool
			if err := tx.NewRaw(`SELECT EXISTS (SELECT 1 FROM oci_repo_blobs WHERE registry_id = ? AND digest = ?)`, s.RegistryID, digest).Scan(ctx, &linked); err != nil || linked {
				return err
			}
			if _, err := tx.NewRaw(`DELETE FROM oci_blobs WHERE registry_id = ? AND digest = ?`, s.RegistryID, digest).Exec(ctx); err != nil {
				return err
			}
			deleted = true
			return queueDelete(ctx, tx, s, key)
		})
		if err != nil {
			return res, err
		}
		if deleted {
			res.Blobs++
		}
	}
	return res, nil
}

func (st *Store) PendingDeletes(ctx context.Context, s ociregistry.Scope, limit int) ([]string, error) {
	var keys []string
	err := st.db.NewRaw(`SELECT storage_key FROM oci_pending_deletes WHERE tenant_id = ? AND registry_id = ? ORDER BY created_at, storage_key LIMIT ?`,
		s.TenantID, s.RegistryID, limit).Scan(ctx, &keys)
	return keys, err
}

func (st *Store) ForgetDeletes(ctx context.Context, s ociregistry.Scope, keys []string) error {
	if len(keys) == 0 {
		return nil
	}
	_, err := st.db.NewRaw(`DELETE FROM oci_pending_deletes WHERE tenant_id = ? AND registry_id = ? AND storage_key IN (?)`,
		s.TenantID, s.RegistryID, bun.List(keys)).Exec(ctx)
	return err
}

// HostedRegistries lists up to limit active hosted Docker and Helm registries
// (both keep their content in the OCI engine) with an id after afterID, in id
// order, for the jobs that look after every one. Only the identity,
// ecosystem, retention and settings are filled in.
func (st *Store) HostedRegistries(ctx context.Context, afterID string, limit int) ([]registries.Registry, error) {
	var rows []struct {
		ID            string              `bun:"id"`
		TenantID      string              `bun:"tenant_id"`
		Ecosystem     ecosystem.Ecosystem `bun:"ecosystem"`
		Slug          string              `bun:"slug"`
		RetentionDays int                 `bun:"retention_days"`
		Settings      string              `bun:"settings"`
	}
	after := afterID
	if after == "" {
		after = "00000000-0000-0000-0000-000000000000"
	}
	err := st.db.NewRaw(`SELECT id, tenant_id, ecosystem, slug, retention_days, settings::text AS settings FROM registries
		WHERE ecosystem IN ('docker', 'helm') AND kind = 'hosted' AND state = 'active' AND id > ?::uuid ORDER BY id LIMIT ?`,
		after, limit).Scan(ctx, &rows)
	if err != nil {
		return nil, err
	}
	out := make([]registries.Registry, len(rows))
	for i, r := range rows {
		out[i] = registries.Registry{ID: r.ID, TenantID: r.TenantID, Slug: r.Slug, RetentionDays: r.RetentionDays,
			Ecosystem: r.Ecosystem, Kind: registries.KindHosted}
		if err := json.Unmarshal([]byte(r.Settings), &out[i].Settings); err != nil {
			return nil, err
		}
	}
	return out, nil
}
