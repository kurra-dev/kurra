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
	RefDigest      string `bun:"ref_digest,nullzero"`
}

func (r dbManifestEntry) toDomain() ociimage.ManifestEntry {
	return ociimage.ManifestEntry{
		Role:      ociimage.Role(r.Role),
		Position:  r.Position,
		Digest:    r.Digest,
		MediaType: r.MediaType,
		SizeBytes: r.SizeBytes,
		Platform:  r.Platform,
		RefDigest: r.RefDigest,
	}
}

// dbHistoryEntry is the oci_image_config_history row model.
type dbHistoryEntry struct {
	bun.BaseModel `bun:"table:oci_image_config_history,alias:h"`

	ID           int64  `bun:"id,pk,autoincrement"`
	TenantID     string `bun:"tenant_id,notnull"`
	UpstreamID   string `bun:"upstream_id,notnull"`
	Ecosystem    string `bun:"ecosystem,notnull"`
	Name         string `bun:"name,notnull"`
	ConfigDigest string `bun:"config_digest,notnull"`
	Position     int    `bun:"position,notnull"`
	Created      string `bun:"created,notnull"`
	CreatedBy    string `bun:"created_by,notnull"`
	Author       string `bun:"author,notnull"`
	Comment      string `bun:"comment,notnull"`
	EmptyLayer   bool   `bun:"empty_layer,notnull"`
}

func (r dbHistoryEntry) toDomain() ociimage.HistoryEntry {
	return ociimage.HistoryEntry{
		Position:   r.Position,
		Created:    r.Created,
		CreatedBy:  r.CreatedBy,
		Author:     r.Author,
		Comment:    r.Comment,
		EmptyLayer: r.EmptyLayer,
	}
}

// dbChartMetadata is the oci_helm_chart_metadata row model. Maintainers/
// Dependencies are jsonb — bun marshals/unmarshals a tagged Go slice
// automatically, the same way tenancy/postgres's Settings map does for
// its own jsonb column.
type dbChartMetadata struct {
	bun.BaseModel `bun:"table:oci_helm_chart_metadata,alias:cm"`

	ID           int64                      `bun:"id,pk,autoincrement"`
	TenantID     string                     `bun:"tenant_id,notnull"`
	UpstreamID   string                     `bun:"upstream_id,notnull"`
	Ecosystem    string                     `bun:"ecosystem,notnull"`
	Name         string                     `bun:"name,notnull"`
	ConfigDigest string                     `bun:"config_digest,notnull"`
	ChartVersion string                     `bun:"chart_version,notnull"`
	AppVersion   string                     `bun:"app_version,notnull"`
	Description  string                     `bun:"description,notnull"`
	Maintainers  []ociimage.ChartMaintainer `bun:"maintainers,type:jsonb,notnull"`
	Dependencies []ociimage.ChartDependency `bun:"dependencies,type:jsonb,notnull"`
}

func (r dbChartMetadata) toDomain() ociimage.ChartMetadata {
	return ociimage.ChartMetadata{
		Version:      r.ChartVersion,
		AppVersion:   r.AppVersion,
		Description:  r.Description,
		Maintainers:  r.Maintainers,
		Dependencies: r.Dependencies,
	}
}
