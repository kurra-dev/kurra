// Package postgres is the PostgreSQL helmhosted.Store over the
// helm_chart_repos and helm_chart_versions tables, which sit next to the OCI
// engine's oci_* tables.
package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/uptrace/bun"
	"github.com/uptrace/bun/dialect/pgdialect"

	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/helmhosted"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/reservations"
	"github.com/kurra-dev/kurra/internal/signature"
	tombstonespg "github.com/kurra-dev/kurra/internal/tombstones/postgres"
)

// Store implements helmhosted.Store against a *bun.DB opened with
// internal/db.Connect, after internal/db.Migrate has applied the schema.
type Store struct {
	db *bun.DB
}

// New wraps an already-connected, already-migrated database.
func New(database *bun.DB) *Store { return &Store{db: database} }

var _ helmhosted.Store = (*Store)(nil)

const versionColumns = `hv.tenant_id, hv.registry_id, hv.chart_name, hv.version, hv.version_key, hv.repo, hv.tag,
	hv.manifest_digest, hv.chart_digest, hv.chart_size, hv.prov_digest, hv.sig_state, hv.sig_key_id, hv.sig_reason,
	hv.sig_verified_at, hv.metadata::text AS metadata, hv.pushed_at`

type versionRow struct {
	TenantID       string       `bun:"tenant_id"`
	RegistryID     string       `bun:"registry_id"`
	ChartName      string       `bun:"chart_name"`
	Version        string       `bun:"version"`
	VersionKey     string       `bun:"version_key"`
	Repo           string       `bun:"repo"`
	Tag            string       `bun:"tag"`
	ManifestDigest string       `bun:"manifest_digest"`
	ChartDigest    string       `bun:"chart_digest"`
	ChartSize      int64        `bun:"chart_size"`
	ProvDigest     string       `bun:"prov_digest"`
	SigState       string       `bun:"sig_state"`
	SigKeyID       string       `bun:"sig_key_id"`
	SigReason      string       `bun:"sig_reason"`
	SigVerifiedAt  sql.NullTime `bun:"sig_verified_at"`
	Metadata       string       `bun:"metadata"`
	PushedAt       time.Time    `bun:"pushed_at"`
}

func (r versionRow) version() (helmhosted.Version, error) {
	v := helmhosted.Version{
		TenantID: r.TenantID, RegistryID: r.RegistryID, Name: r.ChartName, Version: r.Version, VersionKey: r.VersionKey,
		Repo: r.Repo, Tag: r.Tag, ManifestDigest: r.ManifestDigest, ChartDigest: r.ChartDigest, ChartSize: r.ChartSize,
		ProvDigest: r.ProvDigest, PushedAt: r.PushedAt,
	}
	if r.SigState != "" {
		v.Signature = signature.Record{State: signature.State(r.SigState), Scheme: registry.SchemeSignature, KeyID: r.SigKeyID, Reason: r.SigReason, VerifiedAt: r.SigVerifiedAt.Time}
	}
	if err := json.Unmarshal([]byte(r.Metadata), &v.Metadata); err != nil {
		return helmhosted.Version{}, fmt.Errorf("helm chart metadata: %w", err)
	}
	return v, nil
}

func versions(rows []versionRow) ([]helmhosted.Version, error) {
	out := make([]helmhosted.Version, len(rows))
	for i, r := range rows {
		v, err := r.version()
		if err != nil {
			return nil, err
		}
		out[i] = v
	}
	return out, nil
}

func (st *Store) ChartRepo(ctx context.Context, tenantID, registryID, name string) (string, bool, error) {
	var repo string
	err := st.db.NewRaw(`SELECT repo FROM helm_chart_repos WHERE tenant_id = ? AND registry_id = ? AND chart_name = ?`,
		tenantID, registryID, name).Scan(ctx, &repo)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	return repo, err == nil, err
}

func (st *Store) Versions(ctx context.Context, tenantID, registryID, name, versionKey string) ([]helmhosted.Version, error) {
	var rows []versionRow
	err := st.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		// Under Record's lock, so a removal that tombstoned the version and
		// then reads its pushes sees every push Record let through.
		if err := lockVersion(ctx, tx, registryID, name, versionKey); err != nil {
			return err
		}
		return tx.NewRaw(`SELECT `+versionColumns+` FROM helm_chart_versions hv
		WHERE hv.tenant_id = ? AND hv.registry_id = ? AND hv.chart_name = ? AND hv.version_key = ?
		ORDER BY hv.pushed_at DESC, hv.manifest_digest`, tenantID, registryID, name, versionKey).Scan(ctx, &rows)
	})
	if err != nil {
		return nil, err
	}
	return versions(rows)
}

func lockVersion(ctx context.Context, tx bun.Tx, registryID, name, versionKey string) error {
	_, err := tx.NewRaw(`SELECT pg_advisory_xact_lock(hashtextextended(?, 0))`,
		registryID+"\x00"+name+"\x00"+versionKey).Exec(ctx)
	return err
}

func (st *Store) Record(ctx context.Context, v helmhosted.Version) error {
	meta, err := json.Marshal(v.Metadata)
	if err != nil {
		return err
	}
	return st.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		// Two pushes of one chart version are serialised, so the content
		// check below sees the other's row, and so is a removal's read of
		// the version's pushes, so a push either sees its tombstone here or
		// is seen by it.
		if err := lockVersion(ctx, tx, v.RegistryID, v.Name, v.VersionKey); err != nil {
			return err
		}
		removed, err := tombstonespg.IsTombstoned(ctx, tx, v.TenantID, v.RegistryID, ecosystem.Helm, v.Name, v.Version)
		if err != nil {
			return err
		}
		if removed {
			return helmhosted.ErrVersionRemoved
		}
		if _, err := tx.NewRaw(`INSERT INTO helm_chart_repos (tenant_id, registry_id, chart_name, repo) VALUES (?, ?, ?, ?)
			ON CONFLICT (registry_id, chart_name) DO NOTHING`, v.TenantID, v.RegistryID, v.Name, v.Repo).Exec(ctx); err != nil {
			return err
		}
		var bound string
		if err := tx.NewRaw(`SELECT repo FROM helm_chart_repos WHERE registry_id = ? AND chart_name = ?`,
			v.RegistryID, v.Name).Scan(ctx, &bound); err != nil {
			return err
		}
		if bound != v.Repo {
			return helmhosted.ErrRepoBound
		}
		var other bool
		if err := tx.NewRaw(`SELECT EXISTS (SELECT 1 FROM helm_chart_versions
			WHERE registry_id = ? AND chart_name = ? AND version_key = ? AND chart_digest <> ?)`,
			v.RegistryID, v.Name, v.VersionKey, v.ChartDigest).Scan(ctx, &other); err != nil {
			return err
		}
		if other {
			return helmhosted.ErrVersionConflict
		}
		var verifiedAt any
		if !v.Signature.VerifiedAt.IsZero() {
			verifiedAt = v.Signature.VerifiedAt
		}
		_, err = tx.NewRaw(`INSERT INTO helm_chart_versions
			(tenant_id, registry_id, chart_name, version, version_key, repo, tag, manifest_digest, chart_digest, chart_size, prov_digest,
			 sig_state, sig_key_id, sig_reason, sig_verified_at, metadata)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?::jsonb)
			ON CONFLICT (registry_id, repo, manifest_digest) DO UPDATE SET tag = EXCLUDED.tag, version = EXCLUDED.version,
				sig_state = EXCLUDED.sig_state, sig_key_id = EXCLUDED.sig_key_id, sig_reason = EXCLUDED.sig_reason,
				sig_verified_at = EXCLUDED.sig_verified_at`,
			v.TenantID, v.RegistryID, v.Name, v.Version, v.VersionKey, v.Repo, v.Tag, v.ManifestDigest, v.ChartDigest, v.ChartSize,
			v.ProvDigest, string(v.Signature.State), v.Signature.KeyID, v.Signature.Reason, verifiedAt, string(meta)).Exec(ctx)
		return err
	})
}

func (st *Store) Forget(ctx context.Context, v helmhosted.Version) error {
	return st.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		if err := lockVersion(ctx, tx, v.RegistryID, v.Name, v.VersionKey); err != nil {
			return err
		}
		if _, err := tx.NewRaw(`DELETE FROM helm_chart_versions
			WHERE tenant_id = ? AND registry_id = ? AND repo = ? AND manifest_digest = ?`,
			v.TenantID, v.RegistryID, v.Repo, v.ManifestDigest).Exec(ctx); err != nil {
			return err
		}
		_, err := tx.NewRaw(`DELETE FROM helm_chart_repos r WHERE r.tenant_id = ? AND r.registry_id = ? AND r.chart_name = ?
			AND NOT EXISTS (SELECT 1 FROM helm_chart_versions hv WHERE hv.registry_id = r.registry_id AND hv.chart_name = r.chart_name)`,
			v.TenantID, v.RegistryID, v.Name).Exec(ctx)
		return err
	})
}

// liveJoin keeps the pushes whose tag still points at their manifest and whose
// manifest is not removed.
const liveJoin = ` FROM helm_chart_versions hv
		JOIN oci_repos r ON r.registry_id = hv.registry_id AND r.name = hv.repo
		JOIN oci_tags t ON t.repo_id = r.id AND t.tag = hv.tag AND t.manifest_digest = hv.manifest_digest AND t.removed_at IS NULL
		JOIN oci_repo_manifests rm ON rm.repo_id = r.id AND rm.digest = hv.manifest_digest AND rm.removed_at IS NULL
		WHERE hv.tenant_id = ? AND hv.registry_id = ?`

func (st *Store) Live(ctx context.Context, tenantID, registryID string) ([]helmhosted.Version, error) {
	var rows []versionRow
	err := st.db.NewRaw(`SELECT DISTINCT ON (hv.chart_name, hv.version_key) `+versionColumns+liveJoin+`
		ORDER BY hv.chart_name, hv.version_key, hv.pushed_at DESC`, tenantID, registryID).Scan(ctx, &rows)
	if err != nil {
		return nil, err
	}
	return versions(rows)
}

// LiveFingerprint summarises, per table, the registry's rows that Live joins:
// the pushes, the tags and the repository manifests, each as a count and the
// sum of a 64-bit hash of the fields Live reads (a push's metadata and chart
// digest are fixed by its manifest). Live is a function of those rows, so an
// unchanged fingerprint means an unchanged index; a change to a row the index
// does not show changes it too, which costs a rebuild. Each table is
// aggregated alone, with no join, in one statement and so one snapshot.
func (st *Store) LiveFingerprint(ctx context.Context, tenantID, registryID string) (string, error) {
	var fp string
	err := st.db.NewRaw(`SELECT
		(SELECT count(*) || ':' || coalesce(sum(hashtextextended(hv.chart_name || '/' || hv.version || '/' || hv.repo || '/' || hv.tag || '/' ||
			hv.manifest_digest || '/' || hv.chart_digest || '/' || (extract(epoch FROM hv.pushed_at) * 1000000)::bigint, 0)::numeric), 0)
			FROM helm_chart_versions hv WHERE hv.tenant_id = ?0 AND hv.registry_id = ?1)
		|| '-' ||
		(SELECT count(*) || ':' || coalesce(sum(hashtextextended(t.repo_id::text || '/' || t.tag || '/' || t.manifest_digest || '/' ||
			coalesce((extract(epoch FROM t.removed_at) * 1000000)::bigint, 0), 0)::numeric), 0)
			FROM oci_tags t JOIN oci_repos r ON r.id = t.repo_id WHERE r.tenant_id = ?0 AND r.registry_id = ?1)
		|| '-' ||
		(SELECT count(*) || ':' || coalesce(sum(hashtextextended(rm.repo_id::text || '/' || rm.digest || '/' ||
			coalesce((extract(epoch FROM rm.removed_at) * 1000000)::bigint, 0), 0)::numeric), 0)
			FROM oci_repo_manifests rm WHERE rm.tenant_id = ?0 AND rm.registry_id = ?1)`,
		tenantID, registryID).Scan(ctx, &fp)
	return fp, err
}

func (st *Store) LiveVersion(ctx context.Context, tenantID, registryID, name, version string) (helmhosted.Version, bool, error) {
	var rows []versionRow
	err := st.db.NewRaw(`SELECT `+versionColumns+liveJoin+` AND hv.chart_name = ? AND hv.version = ?
		ORDER BY hv.pushed_at DESC LIMIT 1`, tenantID, registryID, name, version).Scan(ctx, &rows)
	if err != nil || len(rows) == 0 {
		return helmhosted.Version{}, false, err
	}
	v, err := rows[0].version()
	return v, err == nil, err
}

func (st *Store) ByManifest(ctx context.Context, tenantID, registryID, repo, digest string) (helmhosted.Version, bool, error) {
	var rows []versionRow
	err := st.db.NewRaw(`SELECT `+versionColumns+` FROM helm_chart_versions hv
		WHERE hv.tenant_id = ? AND hv.registry_id = ? AND hv.repo = ? AND hv.manifest_digest = ?`,
		tenantID, registryID, repo, digest).Scan(ctx, &rows)
	if err != nil || len(rows) == 0 {
		return helmhosted.Version{}, false, err
	}
	v, err := rows[0].version()
	return v, err == nil, err
}

func (st *Store) ByContent(ctx context.Context, tenantID, registryID, repo, digest string) ([]helmhosted.Version, error) {
	var rows []versionRow
	err := st.db.NewRaw(`SELECT `+versionColumns+` FROM helm_chart_versions hv
		WHERE hv.tenant_id = ? AND hv.registry_id = ? AND hv.repo = ? AND (hv.chart_digest = ? OR hv.prov_digest = ?)`,
		tenantID, registryID, repo, digest, digest).Scan(ctx, &rows)
	if err != nil {
		return nil, err
	}
	out := make([]helmhosted.Version, 0, len(rows))
	for _, r := range rows {
		v, err := r.version()
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, nil
}

func (st *Store) DeleteRegistryRows(ctx context.Context, tenantID, registryID string) error {
	return st.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		for _, table := range []string{"helm_chart_versions", "helm_chart_repos"} {
			if _, err := tx.ExecContext(ctx, "DELETE FROM "+table+" WHERE tenant_id = ? AND registry_id = ?", tenantID, registryID); err != nil {
				return err
			}
		}
		return nil
	})
}

// zeroUUID stands in for "no registry to exclude".
const zeroUUID = "00000000-0000-0000-0000-000000000000"

// held is true while the OCI engine still holds the manifest of a chart push,
// live or removed.
const held = `EXISTS (SELECT 1 FROM oci_repo_manifests rm JOIN oci_repos r ON r.id = rm.repo_id
	WHERE r.registry_id = hv.registry_id AND r.name = hv.repo AND rm.digest = hv.manifest_digest)`

// FindHostedRepo implements ociregistry.HostedNames: it finds a chart name the
// globs match in another hosted registry, among the tenants scope reaches,
// that still holds one of its manifests.
func (st *Store) FindHostedRepo(ctx context.Context, scope reservations.NameScope, tenantID string, globs []string, excludeRegistryID string) (reservations.HostedName, bool, error) {
	if len(globs) == 0 {
		return reservations.HostedName{}, false, nil
	}
	if excludeRegistryID == "" {
		excludeRegistryID = zeroUUID
	}
	patterns := make([]string, len(globs))
	for i, g := range globs {
		patterns[i] = reservations.LikePattern(g)
	}
	var found reservations.HostedName
	err := st.db.NewRaw(`SELECT hv.tenant_id, hv.registry_id, hv.chart_name FROM helm_chart_versions hv
			JOIN tenants t ON t.id = hv.tenant_id
			WHERE t.organization_id = (SELECT organization_id FROM tenants WHERE id = ?)
			AND (? OR t.id = ?)
			AND hv.registry_id <> ? AND lower(hv.chart_name) LIKE ANY (?) AND `+held+`
			ORDER BY hv.pushed_at LIMIT 1`, tenantID, scope.OrgWide(), tenantID, excludeRegistryID, pgdialect.Array(patterns)).
		Scan(ctx, &found.TenantID, &found.RegistryID, &found.Name)
	if errors.Is(err, sql.ErrNoRows) {
		return reservations.HostedName{}, false, nil
	}
	if err != nil {
		return reservations.HostedName{}, false, err
	}
	return found, true, nil
}

// RepoPurged implements ociregistry.HostedNames: true when no registry of the
// tenant holds a manifest of the chart name any more.
func (st *Store) RepoPurged(ctx context.Context, tenantID, name string) (bool, error) {
	var left bool
	err := st.db.NewRaw(`SELECT EXISTS (SELECT 1 FROM helm_chart_versions hv
		WHERE hv.tenant_id = ? AND hv.chart_name = ? AND `+held+`)`, tenantID, name).Scan(ctx, &left)
	return !left, err
}
