package postgres

import (
	"time"

	"github.com/uptrace/bun"

	"github.com/kurra-dev/kurra/internal/ociimage"
)

// dbTag is the oci_image_tags row model.
type dbTag struct {
	bun.BaseModel `bun:"table:oci_image_tags,alias:t"`

	ID             int64     `bun:"id,pk,autoincrement"`
	TenantID       string    `bun:"tenant_id,notnull"`
	UpstreamID     string    `bun:"upstream_id,notnull"`
	Ecosystem      string    `bun:"ecosystem,notnull"`
	Name           string    `bun:"name,notnull"`
	Tag            string    `bun:"tag,notnull"`
	ManifestDigest string    `bun:"manifest_digest,notnull"`
	MediaType      string    `bun:"media_type,notnull"`
	ResolvedAt     time.Time `bun:"resolved_at,notnull,default:now()"`
}

func (r dbTag) toDomain() ociimage.Tag {
	return ociimage.Tag{
		Tag:            r.Tag,
		ManifestDigest: r.ManifestDigest,
		MediaType:      r.MediaType,
		ResolvedAt:     r.ResolvedAt,
	}
}

// dbManifestEntry is the oci_manifest_entries row model.
type dbManifestEntry struct {
	bun.BaseModel `bun:"table:oci_manifest_entries,alias:e"`

	ID             int64  `bun:"id,pk,autoincrement"`
	TenantID       string `bun:"tenant_id,notnull"`
	UpstreamID     string `bun:"upstream_id,notnull"`
	Ecosystem      string `bun:"ecosystem,notnull"`
	Name           string `bun:"name,notnull"`
	ManifestDigest string `bun:"manifest_digest,notnull"`
	Role           string `bun:"role,notnull"`
	Position       int    `bun:"position,notnull"`
	Digest         string `bun:"digest,notnull"`
	MediaType      string `bun:"media_type,notnull"`
	SizeBytes      int64  `bun:"size_bytes,notnull"`
	Platform       string `bun:"platform,notnull"`
}

func (r dbManifestEntry) toDomain() ociimage.ManifestEntry {
	return ociimage.ManifestEntry{
		Role:      ociimage.Role(r.Role),
		Position:  r.Position,
		Digest:    r.Digest,
		MediaType: r.MediaType,
		SizeBytes: r.SizeBytes,
		Platform:  r.Platform,
	}
}
