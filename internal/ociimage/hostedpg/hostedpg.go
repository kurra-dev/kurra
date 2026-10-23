// Package hostedpg is the PostgreSQL implementation of ociimage.HostedSource,
// reading the tables of the hosted OCI engine.
package hostedpg

import (
	"context"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/uptrace/bun"
	"github.com/uptrace/bun/dialect/pgdialect"

	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/ociimage"
	"github.com/kurra-dev/kurra/internal/pagination"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/storage"
)

// maxManifestBytes bounds a manifest read for its structure.
const maxManifestBytes = 4 << 20

// Store implements ociimage.HostedSource.
type Store struct {
	db      *bun.DB
	storage func(ctx context.Context, tenantID string) (storage.Store, error)
}

var _ ociimage.HostedSource = (*Store)(nil)

// New reads rows from database and objects from the tenant's bucket.
func New(database *bun.DB, bucket func(ctx context.Context, tenantID string) (storage.Store, error)) *Store {
	return &Store{db: database, storage: bucket}
}

// repoIDs returns the ids of the repositories of the tenant's active hosted
// registries of ecosystem that hold name: the repository of that name for
// Docker, the repository the chart is bound to for Helm.
func (s *Store) repoIDs(ctx context.Context, tenantID, eco, name string) ([]string, error) {
	var ids []string
	var err error
	if eco == string(ecosystem.Helm) {
		err = s.db.NewRaw(`SELECT r.id FROM helm_chart_repos c
			JOIN registries g ON g.id = c.registry_id
			JOIN oci_repos r ON r.registry_id = c.registry_id AND r.name = c.repo
			WHERE c.tenant_id = ? AND c.chart_name = ? AND g.kind = 'hosted' AND g.state = ?`,
			tenantID, name, registries.StateActive).Scan(ctx, &ids)
	} else {
		err = s.db.NewRaw(`SELECT r.id FROM oci_repos r
			JOIN registries g ON g.id = r.registry_id
			WHERE r.tenant_id = ? AND r.name = ? AND g.ecosystem = ? AND g.kind = 'hosted' AND g.state = ?`,
			tenantID, name, eco, registries.StateActive).Scan(ctx, &ids)
	}
	return ids, err
}

type tagRow struct {
	Tag            string    `bun:"tag"`
	ManifestDigest string    `bun:"manifest_digest"`
	MediaType      string    `bun:"media_type"`
	UpdatedAt      time.Time `bun:"updated_at"`
}

// ListTags implements ociimage.HostedSource.
func (s *Store) ListTags(ctx context.Context, tenantID, ecosystem, name string, filter ociimage.TagListFilter) (ociimage.TagPage, error) {
	limit := pagination.BoundLimit(filter.Limit, pagination.DefaultLimit, pagination.MaxLimit)
	ids, err := s.repoIDs(ctx, tenantID, ecosystem, name)
	if err != nil || len(ids) == 0 {
		return ociimage.TagPage{}, err
	}
	q := s.db.NewSelect().
		TableExpr("oci_tags AS t").
		ColumnExpr("t.tag, t.manifest_digest, m.media_type, t.updated_at").
		Join("JOIN oci_manifests m ON m.registry_id = t.registry_id AND m.digest = t.manifest_digest").
		Where("t.tenant_id = ?", tenantID).
		Where("t.repo_id::text = ANY (?)", pgdialect.Array(ids)).
		Where("t.removed_at IS NULL")
	if filter.Cursor != "" {
		fields, err := pagination.Decode(filter.Cursor, 2)
		if err != nil {
			return ociimage.TagPage{}, fmt.Errorf("ociimage: %w", err)
		}
		at, err := time.Parse(time.RFC3339Nano, fields[0])
		if err != nil {
			return ociimage.TagPage{}, fmt.Errorf("ociimage: %w", pagination.ErrInvalidCursor)
		}
		q = q.Where(`(t.updated_at, t.tag) < (?, ? COLLATE "C")`, at, fields[1])
	}
	var rows []tagRow
	if err := q.OrderExpr(`t.updated_at DESC, t.tag COLLATE "C" DESC`).Limit(limit+1).Scan(ctx, &rows); err != nil {
		return ociimage.TagPage{}, err
	}
	hasMore := len(rows) > limit
	if hasMore {
		rows = rows[:limit]
	}
	page := ociimage.TagPage{Records: make([]ociimage.Tag, len(rows)), HasMore: hasMore}
	for i, r := range rows {
		page.Records[i] = ociimage.Tag{Tag: r.Tag, ManifestDigest: r.ManifestDigest, MediaType: r.MediaType, ResolvedAt: r.UpdatedAt}
	}
	if hasMore {
		last := rows[len(rows)-1]
		page.NextCursor = pagination.Encode(last.UpdatedAt.Format(time.RFC3339Nano), last.Tag)
	}
	return page, nil
}

// TagsOf implements ociimage.HostedSource.
func (s *Store) TagsOf(ctx context.Context, tenantID, ecosystem, name, digest string) ([]string, error) {
	ids, err := s.repoIDs(ctx, tenantID, ecosystem, name)
	if err != nil || len(ids) == 0 {
		return nil, err
	}
	var tags []string
	err = s.db.NewRaw(`SELECT tag FROM oci_tags
		WHERE tenant_id = ? AND repo_id::text = ANY (?) AND manifest_digest = ? AND removed_at IS NULL
		ORDER BY updated_at DESC, tag COLLATE "C" DESC`, tenantID, pgdialect.Array(ids), digest).Scan(ctx, &tags)
	return tags, err
}

// ManifestBody implements ociimage.HostedSource.
func (s *Store) ManifestBody(ctx context.Context, tenantID, ecosystem, name, digest string) ([]byte, bool, error) {
	ids, err := s.repoIDs(ctx, tenantID, ecosystem, name)
	if err != nil || len(ids) == 0 {
		return nil, false, err
	}
	var keys []string
	err = s.db.NewRaw(`SELECT m.storage_key FROM oci_manifests m
		JOIN oci_repo_manifests rm ON rm.registry_id = m.registry_id AND rm.digest = m.digest
		WHERE rm.tenant_id = ? AND rm.repo_id::text = ANY (?) AND rm.digest = ? AND rm.removed_at IS NULL
		LIMIT 1`, tenantID, pgdialect.Array(ids), digest).Scan(ctx, &keys)
	if err != nil || len(keys) == 0 {
		return nil, false, err
	}
	return s.read(ctx, tenantID, keys[0], maxManifestBytes)
}

// BlobBody implements ociimage.HostedSource.
func (s *Store) BlobBody(ctx context.Context, tenantID, ecosystem, name, digest string, limit int64) ([]byte, bool, error) {
	ids, err := s.repoIDs(ctx, tenantID, ecosystem, name)
	if err != nil || len(ids) == 0 {
		return nil, false, err
	}
	var keys []string
	err = s.db.NewRaw(`SELECT b.storage_key FROM oci_blobs b
		JOIN oci_repo_blobs l ON l.registry_id = b.registry_id AND l.digest = b.digest
		WHERE l.tenant_id = ? AND l.repo_id::text = ANY (?) AND l.digest = ? AND l.hidden_at IS NULL AND b.size <= ?
		LIMIT 1`, tenantID, pgdialect.Array(ids), digest, limit).Scan(ctx, &keys)
	if err != nil || len(keys) == 0 {
		return nil, false, err
	}
	return s.read(ctx, tenantID, keys[0], limit)
}

// read returns the object at key, found false when it is absent.
func (s *Store) read(ctx context.Context, tenantID, key string, limit int64) ([]byte, bool, error) {
	store, err := s.storage(ctx, tenantID)
	if err != nil {
		return nil, false, err
	}
	rc, err := store.Get(ctx, key)
	if errors.Is(err, storage.ErrNotFound) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	defer func() { _ = rc.Close() }()
	body, err := io.ReadAll(io.LimitReader(rc, limit+1))
	if err != nil {
		return nil, false, err
	}
	if int64(len(body)) > limit {
		return nil, false, nil
	}
	return body, true, nil
}
