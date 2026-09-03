package api

import (
	"context"
	"encoding/json"
	"log/slog"

	"github.com/kurra-dev/kurra/internal/ociimage"
)

// ociDescriptor is the OCI/Docker "content descriptor" shape shared by a
// manifest's config, each of its layers, and (for a multi-arch index)
// each child manifest reference.
type ociDescriptor struct {
	MediaType string `json:"mediaType"`
	Digest    string `json:"digest"`
	Size      int64  `json:"size"`
	Platform  *struct {
		Architecture string `json:"architecture"`
		OS           string `json:"os"`
		Variant      string `json:"variant"`
	} `json:"platform"`
}

// ociManifestStructure decodes exactly the fields this file needs off a
// manifest or index body — config/layers for a single-platform manifest,
// manifests for a multi-arch index. A real body only ever populates one
// side of that split, so this can be one struct handling both variants,
// the same schema-drift-resistant partial-decode approach
// ociManifestEnvelope already uses for Content-Type sniffing.
type ociManifestStructure struct {
	Config    *ociDescriptor  `json:"config"`
	Layers    []ociDescriptor `json:"layers"`
	Manifests []ociDescriptor `json:"manifests"`
}

// platformLabel renders d.Platform as "os/arch[/variant]" — empty for a
// descriptor with none (every case but an index's child manifests).
func (d ociDescriptor) platformLabel() string {
	if d.Platform == nil {
		return ""
	}
	label := d.Platform.OS + "/" + d.Platform.Architecture
	if d.Platform.Variant != "" {
		label += "/" + d.Platform.Variant
	}
	return label
}

// parseOCIManifestEntries decodes body into the ManifestEntry rows
// oci_manifest_entries records: the config blob (position 0), each layer
// in order, or — for a multi-arch index — each child manifest in order.
// ok is false for anything that doesn't decode as valid JSON; callers
// treat that as "skip recording," never as a request failure, since this
// is always best-effort bookkeeping piggybacked on a real pull/push.
func parseOCIManifestEntries(body []byte) (entries []ociimage.ManifestEntry, ok bool) {
	var m ociManifestStructure
	if err := json.Unmarshal(body, &m); err != nil {
		return nil, false
	}

	if m.Config != nil {
		entries = append(entries, ociimage.ManifestEntry{
			Role:      ociimage.RoleConfig,
			Position:  0,
			Digest:    m.Config.Digest,
			MediaType: m.Config.MediaType,
			SizeBytes: m.Config.Size,
		})
	}
	for i, l := range m.Layers {
		entries = append(entries, ociimage.ManifestEntry{
			Role:      ociimage.RoleLayer,
			Position:  i,
			Digest:    l.Digest,
			MediaType: l.MediaType,
			SizeBytes: l.Size,
		})
	}
	for i, c := range m.Manifests {
		entries = append(entries, ociimage.ManifestEntry{
			Role:      ociimage.RoleManifest,
			Position:  i,
			Digest:    c.Digest,
			MediaType: c.MediaType,
			SizeBytes: c.Size,
			Platform:  c.platformLabel(),
		})
	}
	return entries, true
}

// recordOCIManifest best-effort persists digest's structure via
// deps.OCIImages (see ociimage.Store.RecordManifest's doc) — a no-op
// when OCIImages isn't wired up, when body doesn't parse, or when the
// store call itself fails, logged and swallowed rather than returned:
// this is always bookkeeping piggybacked on a real pull/push, and must
// never fail the request it's attached to.
func recordOCIManifest(ctx context.Context, deps Deps, tenantID, upstreamID, ecosystem, repo, digest string, body []byte) {
	if deps.OCIImages == nil {
		return
	}
	entries, ok := parseOCIManifestEntries(body)
	if !ok {
		return
	}
	if err := deps.OCIImages.RecordManifest(ctx, tenantID, upstreamID, ecosystem, repo, digest, entries); err != nil {
		slog.WarnContext(ctx, "record oci manifest structure failed", "ecosystem", ecosystem, "name", repo, "digest", digest, "err", err)
	}
}

// recordOCITag best-effort persists tag's resolution to digest via
// deps.OCIImages — same never-fails-the-request posture as
// recordOCIManifest, for the same reason.
func recordOCITag(ctx context.Context, deps Deps, tenantID, upstreamID, ecosystem, repo, tag, digest, mediaType string) {
	if deps.OCIImages == nil {
		return
	}
	if err := deps.OCIImages.RecordTag(ctx, tenantID, upstreamID, ecosystem, repo, tag, digest, mediaType); err != nil {
		slog.WarnContext(ctx, "record oci tag failed", "ecosystem", ecosystem, "name", repo, "tag", tag, "err", err)
	}
}
