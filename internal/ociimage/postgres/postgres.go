// Package postgres is the PostgreSQL implementation of ociimage.Store,
// built on bun (github.com/uptrace/bun).
package postgres

import (
	"context"

	"github.com/uptrace/bun"

	"github.com/kurra-dev/kurra/internal/ociimage"
)

// Store implements ociimage.Store against a *bun.DB opened with
// internal/db.Connect, after internal/db.Migrate has applied the schema.
type Store struct {
	db *bun.DB
}

// New wraps an already-connected, already-migrated database.
func New(database *bun.DB) *Store {
	return &Store{db: database}
}

// RecordTag upserts (tenant, upstream, ecosystem, name, tag)'s current
// pointer — a tag is mutable, so a later resolution always overwrites.
func (s *Store) RecordTag(ctx context.Context, tenantID, upstreamID, ecosystem, name, tag, digest, mediaType string) error {
	row := &dbTag{
		TenantID:       tenantID,
		UpstreamID:     upstreamID,
		Ecosystem:      ecosystem,
		Name:           name,
		Tag:            tag,
		ManifestDigest: digest,
		MediaType:      mediaType,
	}
	// "t" is the model's bun alias (dbTag's bun.BaseModel tag), not the
	// literal table name — same gotcha catalog/postgres's RecordCache
	// documents for its own ON CONFLICT clause.
	_, err := s.db.NewInsert().
		Model(row).
		On("CONFLICT (tenant_id, upstream_id, ecosystem, name, tag) DO UPDATE").
		Set("manifest_digest = EXCLUDED.manifest_digest").
		Set("media_type = EXCLUDED.media_type").
		Set("resolved_at = now()").
		Exec(ctx)
	return err
}

// RecordManifest persists digest's structure, skipping entirely if a row
// already exists for it — manifests are content-addressed, so an
// existing digest's entries can never legitimately differ from what's
// already stored, making a full rewrite on every repeat pull wasted
// work. Not wrapped in the same transaction as the existence check plus
// insert racing another request recording the same digest concurrently:
// the unique index on (tenant, upstream, ecosystem, name, digest, role,
// position) makes that race a harmless conflict, not a correctness bug —
// so a plain existence check followed by a best-effort bulk insert is
// enough, without RunInTx's added round trip.
func (s *Store) RecordManifest(ctx context.Context, tenantID, upstreamID, ecosystem, name, digest string, entries []ociimage.ManifestEntry) error {
	if len(entries) == 0 {
		return nil
	}

	exists, err := s.db.NewSelect().
		Model((*dbManifestEntry)(nil)).
		Where("tenant_id = ?", tenantID).
		Where("upstream_id = ?", upstreamID).
		Where("ecosystem = ?", ecosystem).
		Where("name = ?", name).
		Where("manifest_digest = ?", digest).
		Exists(ctx)
	if err != nil {
		return err
	}
	if exists {
		return nil
	}

	rows := make([]*dbManifestEntry, len(entries))
	for i, e := range entries {
		rows[i] = &dbManifestEntry{
			TenantID:       tenantID,
			UpstreamID:     upstreamID,
			Ecosystem:      ecosystem,
			Name:           name,
			ManifestDigest: digest,
			Role:           string(e.Role),
			Position:       e.Position,
			Digest:         e.Digest,
			MediaType:      e.MediaType,
			SizeBytes:      e.SizeBytes,
			Platform:       e.Platform,
		}
	}
	// A concurrent recorder losing the race above hits the unique index
	// instead — ignore that conflict rather than erroring, since it means
	// the structure is already recorded, exactly the outcome this call
	// wanted anyway.
	_, err = s.db.NewInsert().Model(&rows).On("CONFLICT DO NOTHING").Exec(ctx)
	return err
}

func (s *Store) ListTags(ctx context.Context, tenantID, ecosystem, name string) ([]ociimage.Tag, error) {
	var rows []dbTag
	err := s.db.NewSelect().Model(&rows).
		Where("tenant_id = ?", tenantID).
		Where("ecosystem = ?", ecosystem).
		Where("name = ?", name).
		Order("resolved_at DESC").
		Scan(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]ociimage.Tag, len(rows))
	for i, r := range rows {
		out[i] = r.toDomain()
	}
	return out, nil
}

func (s *Store) GetManifest(ctx context.Context, tenantID, ecosystem, name, digest string) ([]ociimage.ManifestEntry, error) {
	var rows []dbManifestEntry
	err := s.db.NewSelect().Model(&rows).
		Where("tenant_id = ?", tenantID).
		Where("ecosystem = ?", ecosystem).
		Where("name = ?", name).
		Where("manifest_digest = ?", digest).
		Order("role", "position").
		Scan(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]ociimage.ManifestEntry, len(rows))
	for i, r := range rows {
		out[i] = r.toDomain()
	}
	return out, nil
}

var _ ociimage.Store = (*Store)(nil)
