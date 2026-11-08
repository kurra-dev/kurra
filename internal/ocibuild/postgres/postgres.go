// Package postgres is the PostgreSQL implementation of ocibuild.Store, built
// on bun against oci_image_build_info and oci_manifest_entries
// (internal/db/migrations).
package postgres

import (
	"context"
	"database/sql"
	"errors"
	"maps"
	"slices"
	"time"

	"github.com/uptrace/bun"

	"github.com/kurra-dev/kurra/internal/ocibuild"
	"github.com/kurra-dev/kurra/internal/ociimage"
)

const (
	// pendingStaleAfter is how long a requested read may stay pending before
	// the next pull asks again, which heals a job that was never enqueued.
	pendingStaleAfter = 15 * time.Minute
	// errorRetryAfter is how long a failed read waits before a pull retries it.
	errorRetryAfter = 24 * time.Hour
	// notCachedRetryAfter spaces the cache reads a pull asks for when no
	// client pulls the attestation, as one on the classic image store never
	// does.
	notCachedRetryAfter = 10 * time.Minute
)

// dbRecord is the oci_image_build_info row model. The alias differs from the
// table name, so conflict clauses qualify with b.
type dbRecord struct {
	bun.BaseModel `bun:"table:oci_image_build_info,alias:b"`

	TenantID       string `bun:"tenant_id,notnull"`
	RegistryID     string `bun:"registry_id,pk"`
	Name           string `bun:"name,pk"`
	ManifestDigest string `bun:"manifest_digest,pk"`

	AnnBaseName   string `bun:"ann_base_name,notnull"`
	AnnBaseDigest string `bun:"ann_base_digest,notnull"`
	AnnSource     string `bun:"ann_source,notnull"`
	AnnRevision   string `bun:"ann_revision,notnull"`

	State       string       `bun:"state,notnull"`
	Reason      string       `bun:"reason,notnull"`
	Attempts    int          `bun:"attempts,notnull"`
	RequestedAt bun.NullTime `bun:"requested_at"`
	CheckedAt   bun.NullTime `bun:"checked_at"`

	AttestationDigest   string              `bun:"attestation_digest,notnull"`
	StatementDigest     string              `bun:"statement_digest,notnull"`
	PredicateType       string              `bun:"predicate_type,notnull"`
	ParserVersion       int                 `bun:"parser_version,notnull"`
	BuilderID           string              `bun:"builder_id,notnull"`
	SourceRepository    string              `bun:"source_repository,notnull"`
	SourceRef           string              `bun:"source_ref,notnull"`
	SourcePath          string              `bun:"source_path,notnull"`
	Materials           []ocibuild.Material `bun:"materials,type:jsonb,notnull"`
	Dockerfile          string              `bun:"dockerfile,notnull"`
	DockerfileTruncated bool                `bun:"dockerfile_truncated,notnull"`
	SubjectMatches      bool                `bun:"subject_matches,notnull"`
}

func (r *dbRecord) toDomain() ocibuild.Record {
	rec := ocibuild.Record{
		Key:    ocibuild.Key{TenantID: r.TenantID, RegistryID: r.RegistryID, Name: r.Name, Digest: r.ManifestDigest},
		State:  ocibuild.State(r.State),
		Reason: r.Reason,
		Ann: ocibuild.Annotations{
			BaseName:   r.AnnBaseName,
			BaseDigest: r.AnnBaseDigest,
			Source:     r.AnnSource,
			Revision:   r.AnnRevision,
		},
		AttestationDigest: r.AttestationDigest,
		StatementDigest:   r.StatementDigest,
		Attempts:          r.Attempts,
		ParserVersion:     r.ParserVersion,
		RequestedAt:       r.RequestedAt.Time,
		CheckedAt:         r.CheckedAt.Time,
	}
	if rec.State == ocibuild.StateFetched {
		materials := r.Materials
		if materials == nil {
			materials = []ocibuild.Material{}
		}
		rec.Att = &ocibuild.Attestation{
			ManifestDigest:      r.AttestationDigest,
			StatementDigest:     r.StatementDigest,
			PredicateType:       r.PredicateType,
			BuilderID:           r.BuilderID,
			SourceRepository:    r.SourceRepository,
			SourceRef:           r.SourceRef,
			SourcePath:          r.SourcePath,
			Materials:           materials,
			Dockerfile:          r.Dockerfile,
			DockerfileTruncated: r.DockerfileTruncated,
			SubjectMatches:      r.SubjectMatches,
		}
	}
	return rec
}

// Store implements ocibuild.Store.
type Store struct {
	db *bun.DB
}

var _ ocibuild.Store = (*Store)(nil)

// New wraps an already-connected, already-migrated database.
func New(database *bun.DB) *Store {
	return &Store{db: database}
}

// NoteAnnotations implements ocibuild.Store.
func (s *Store) NoteAnnotations(ctx context.Context, tenantID, registryID, name string, children map[string]ocibuild.Annotations) error {
	rows := make([]*dbRecord, 0, len(children))
	for _, digest := range slices.Sorted(maps.Keys(children)) {
		a := children[digest]
		if a.IsZero() || !ociimage.ValidDigest(digest) {
			continue
		}
		rows = append(rows, &dbRecord{
			TenantID: tenantID, RegistryID: registryID, Name: name, ManifestDigest: digest,
			AnnBaseName: a.BaseName, AnnBaseDigest: a.BaseDigest, AnnSource: a.Source, AnnRevision: a.Revision,
			State: string(ocibuild.StatePending), Materials: []ocibuild.Material{},
		})
	}
	if len(rows) == 0 {
		return nil
	}
	_, err := s.db.NewInsert().Model(&rows).
		On("CONFLICT (registry_id, name, manifest_digest) DO UPDATE").
		Set("ann_base_name = CASE WHEN b.ann_base_name = '' THEN EXCLUDED.ann_base_name ELSE b.ann_base_name END").
		Set("ann_base_digest = CASE WHEN b.ann_base_digest = '' THEN EXCLUDED.ann_base_digest ELSE b.ann_base_digest END").
		Set("ann_source = CASE WHEN b.ann_source = '' THEN EXCLUDED.ann_source ELSE b.ann_source END").
		Set("ann_revision = CASE WHEN b.ann_revision = '' THEN EXCLUDED.ann_revision ELSE b.ann_revision END").
		Where("b.tenant_id = EXCLUDED.tenant_id").
		Exec(ctx)
	return err
}

// requestSQL inserts a requested row or updates an existing one: the
// platform manifest's annotations win, and the row is requested again when
// ocibuild.Store.Request's doc says so. RETURNING yields no row when the
// conflicting row belongs to another tenant.
const requestSQL = `
INSERT INTO oci_image_build_info AS b
    (tenant_id, registry_id, name, manifest_digest,
     ann_base_name, ann_base_digest, ann_source, ann_revision, requested_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, now())
ON CONFLICT (registry_id, name, manifest_digest) DO UPDATE SET
    ann_base_name = CASE WHEN EXCLUDED.ann_base_name <> '' THEN EXCLUDED.ann_base_name ELSE b.ann_base_name END,
    ann_base_digest = CASE WHEN EXCLUDED.ann_base_digest <> '' THEN EXCLUDED.ann_base_digest ELSE b.ann_base_digest END,
    ann_source = CASE WHEN EXCLUDED.ann_source <> '' THEN EXCLUDED.ann_source ELSE b.ann_source END,
    ann_revision = CASE WHEN EXCLUDED.ann_revision <> '' THEN EXCLUDED.ann_revision ELSE b.ann_revision END,
    requested_at = CASE WHEN (?) THEN now() ELSE b.requested_at END,
    state = CASE WHEN (?) THEN 'pending' ELSE b.state END
WHERE b.tenant_id = EXCLUDED.tenant_id
RETURNING b.requested_at = now()`

// requeueSQL is when an existing row b is requested again.
const requeueSQL = `b.requested_at IS NULL
    OR b.state = 'skipped'
    OR (b.state = 'pending' AND b.requested_at < now() - ? * interval '1 second')
    OR (b.state = 'not_cached' AND b.checked_at < now() - ? * interval '1 second')
    OR (b.state = 'error' AND b.checked_at < now() - ? * interval '1 second')
    OR (b.state <> 'pending' AND b.parser_version < ?)`

// Request implements ocibuild.Store.
func (s *Store) Request(ctx context.Context, k ocibuild.Key, ann ocibuild.Annotations, parserVersion int) (bool, error) {
	requeue := bun.SafeQuery(requeueSQL, int(pendingStaleAfter.Seconds()), int(notCachedRetryAfter.Seconds()), int(errorRetryAfter.Seconds()), parserVersion)
	var enqueue bool
	err := s.db.NewRaw(requestSQL,
		k.TenantID, k.RegistryID, k.Name, k.Digest,
		ann.BaseName, ann.BaseDigest, ann.Source, ann.Revision,
		requeue, requeue,
	).Scan(ctx, &enqueue)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return enqueue, err
}

// Get implements ocibuild.Store.
func (s *Store) Get(ctx context.Context, k ocibuild.Key) (ocibuild.Record, bool, error) {
	row := new(dbRecord)
	err := s.db.NewSelect().Model(row).
		Where("b.tenant_id = ?", k.TenantID).
		Where("b.registry_id = ?", k.RegistryID).
		Where("b.name = ?", k.Name).
		Where("b.manifest_digest = ?", k.Digest).
		Scan(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return ocibuild.Record{}, false, nil
	}
	if err != nil {
		return ocibuild.Record{}, false, err
	}
	return row.toDomain(), true, nil
}

// List implements ocibuild.Store.
func (s *Store) List(ctx context.Context, tenantID, name, digest string) ([]ocibuild.Record, error) {
	var rows []dbRecord
	err := s.db.NewSelect().Model(&rows).
		Where("b.tenant_id = ?", tenantID).
		Where("b.name = ?", name).
		Where("b.manifest_digest = ?", digest).
		OrderExpr("b.registry_id").
		Scan(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]ocibuild.Record, len(rows))
	for i := range rows {
		out[i] = rows[i].toDomain()
	}
	return out, nil
}

// attestationForSQL looks through every recorded index of the repository
// that lists the image for the attestation manifest that names it. An
// unknown/unknown entry with no ref_digest is one recorded before the link
// was kept.
const attestationForSQL = `
WITH parents AS (
    SELECT DISTINCT manifest_digest FROM oci_manifest_entries
    WHERE tenant_id = ? AND upstream_id = ? AND name = ? AND role = ? AND digest = ?
)
SELECT
    EXISTS (SELECT 1 FROM parents) AS parent_seen,
    coalesce(max(e.digest) FILTER (WHERE e.ref_digest = ?), '') AS attestation_digest,
    coalesce(bool_or(e.platform = 'unknown/unknown' AND e.ref_digest IS NULL), false) AS unlinked
FROM oci_manifest_entries e
WHERE e.tenant_id = ? AND e.upstream_id = ? AND e.name = ? AND e.role = ?
    AND e.manifest_digest IN (SELECT manifest_digest FROM parents)`

// AttestationFor implements ocibuild.Store.
func (s *Store) AttestationFor(ctx context.Context, k ocibuild.Key) (ocibuild.Link, error) {
	role := string(ociimage.RoleManifest)
	var link ocibuild.Link
	err := s.db.NewRaw(attestationForSQL,
		k.TenantID, k.RegistryID, k.Name, role, k.Digest,
		k.Digest,
		k.TenantID, k.RegistryID, k.Name, role,
	).Scan(ctx, &link.ParentSeen, &link.AttestationDigest, &link.Unlinked)
	if err != nil {
		return ocibuild.Link{}, err
	}
	if link.AttestationDigest != "" {
		link.Unlinked = false
	}
	return link, nil
}

// Save implements ocibuild.Store.
func (s *Store) Save(ctx context.Context, rec ocibuild.Record) error {
	row := &dbRecord{
		TenantID: rec.TenantID, RegistryID: rec.RegistryID, Name: rec.Name, ManifestDigest: rec.Digest,
		State: string(rec.State), Reason: rec.Reason, Attempts: rec.Attempts,
		ParserVersion: rec.ParserVersion, Materials: []ocibuild.Material{},
		CheckedAt:         bun.NullTime{Time: rec.CheckedAt},
		AttestationDigest: rec.AttestationDigest, StatementDigest: rec.StatementDigest,
	}
	if a := rec.Att; a != nil {
		row.AttestationDigest = a.ManifestDigest
		row.StatementDigest = a.StatementDigest
		row.PredicateType = a.PredicateType
		row.BuilderID = a.BuilderID
		row.SourceRepository = a.SourceRepository
		row.SourceRef = a.SourceRef
		row.SourcePath = a.SourcePath
		if a.Materials != nil {
			row.Materials = a.Materials
		}
		row.Dockerfile = a.Dockerfile
		row.DockerfileTruncated = a.DockerfileTruncated
		row.SubjectMatches = a.SubjectMatches
	}
	_, err := s.db.NewUpdate().Model(row).
		Column("state", "reason", "attempts", "checked_at",
			"attestation_digest", "statement_digest", "predicate_type", "parser_version",
			"builder_id", "source_repository", "source_ref", "source_path",
			"materials", "dockerfile", "dockerfile_truncated", "subject_matches").
		WherePK().
		Where("b.tenant_id = ?", rec.TenantID).
		Exec(ctx)
	return err
}

// ForgetRegistry implements ocibuild.Store.
func (s *Store) ForgetRegistry(ctx context.Context, tenantID, registryID string) error {
	_, err := s.db.NewDelete().Model((*dbRecord)(nil)).
		Where("b.tenant_id = ?", tenantID).
		Where("b.registry_id = ?", registryID).
		Exec(ctx)
	return err
}
