package api

import (
	"context"
	"encoding/json"
	"log/slog"

	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/ocibuild"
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
	Annotations map[string]string `json:"annotations"`
}

// refDigest is, for an index's attestation manifest, the platform manifest
// digest it describes; empty for any other descriptor.
func (d ociDescriptor) refDigest() string {
	if d.Annotations[ocibuild.AnnotationReferenceType] != ocibuild.ReferenceTypeAttestation {
		return ""
	}
	if ref := d.Annotations[ocibuild.AnnotationReferenceDigest]; ociimage.ValidDigest(ref) {
		return ref
	}
	return ""
}

// ociManifestStructure decodes exactly the fields this file needs off a
// manifest or index body — config/layers for a single-platform manifest,
// manifests for a multi-arch index. A real body only ever populates one
// side of that split, so this can be one struct handling both variants,
// the same schema-drift-resistant partial-decode approach
// ociManifestEnvelope already uses for Content-Type sniffing.
type ociManifestStructure struct {
	Config      *ociDescriptor    `json:"config"`
	Layers      []ociDescriptor   `json:"layers"`
	Manifests   []ociDescriptor   `json:"manifests"`
	Annotations map[string]string `json:"annotations"`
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
// ok is false for anything that doesn't decode as valid JSON, or whose
// digest isn't a well-formed sha256 content digest
// (ociimage.ValidDigest); callers treat either as "skip recording," never
// as a request failure, since this is always best-effort bookkeeping
// piggybacked on a real pull/push. The digest check matters even though
// it's "just" bookkeeping: a manifest's digest is upstream-controlled
// (the response body of whatever host the tenant's upstream/hostname-routed
// mirror actually points at — see internal/upstream), and a recorded
// digest later becomes a filesystem path when enterprise/sbom stages the
// image (ocilayout.go's fetchOrGetBlob) — a `../`-laden or otherwise
// malformed digest must never be persisted in the first place, not just
// rejected at that later use site.
func parseOCIManifestEntries(body []byte) (entries []ociimage.ManifestEntry, ok bool) {
	var m ociManifestStructure
	if err := json.Unmarshal(body, &m); err != nil {
		return nil, false
	}

	if m.Config != nil {
		if !ociimage.ValidDigest(m.Config.Digest) {
			return nil, false
		}
		entries = append(entries, ociimage.ManifestEntry{
			Role:      ociimage.RoleConfig,
			Position:  0,
			Digest:    m.Config.Digest,
			MediaType: m.Config.MediaType,
			SizeBytes: m.Config.Size,
		})
	}
	for i, l := range m.Layers {
		if !ociimage.ValidDigest(l.Digest) {
			return nil, false
		}
		entries = append(entries, ociimage.ManifestEntry{
			Role:      ociimage.RoleLayer,
			Position:  i,
			Digest:    l.Digest,
			MediaType: l.MediaType,
			SizeBytes: l.Size,
		})
	}
	for i, c := range m.Manifests {
		if !ociimage.ValidDigest(c.Digest) {
			return nil, false
		}
		entries = append(entries, ociimage.ManifestEntry{
			Role:      ociimage.RoleManifest,
			Position:  i,
			Digest:    c.Digest,
			MediaType: c.MediaType,
			SizeBytes: c.Size,
			Platform:  c.platformLabel(),
			RefDigest: c.refDigest(),
		})
	}
	return entries, true
}

// resolvedOCIEcosystem detects a chart from entries' own config media
// type (ociimage.HelmConfigMediaType), falling back to the upstream's
// static Ecosystem label (fallback) when entries don't say otherwise. A
// registry like ghcr.io can serve both container images and Helm charts
// under the same hostname, so an upstream's own label is never
// authoritative once its actual manifest content has been seen — see
// HelmConfigMediaType's doc.
func resolvedOCIEcosystem(fallback string, entries []ociimage.ManifestEntry) string {
	for _, e := range entries {
		if e.Role == ociimage.RoleConfig && e.MediaType == ociimage.HelmConfigMediaType {
			return "helm"
		}
	}
	return fallback
}

// recordOCIManifest best-effort persists digest's structure via
// deps.OCIImages (see ociimage.Store.RecordManifest's doc) — a no-op
// when OCIImages isn't wired up, when body doesn't parse, or when the
// store call itself fails, logged and swallowed rather than returned:
// this is always bookkeeping piggybacked on a real pull/push, and must
// never fail the request it's attached to. Returns the ecosystem it
// actually recorded under (resolvedOCIEcosystem's result) — ecosystem
// unchanged for every early-return case, since there's nothing to detect
// from body in either — so a caller that also records a tag or caches a
// blob under the same manifest uses the same resolved value, not the
// raw upstream label it was called with.
func recordOCIManifest(ctx context.Context, deps Deps, tenantID, upstreamID string, ecosystem ecosystem.Ecosystem, repo, digest string, body []byte) string {
	if deps.OCIImages == nil {
		return string(ecosystem)
	}
	entries, ok := parseOCIManifestEntries(body)
	if !ok {
		return string(ecosystem)
	}
	resolved := resolvedOCIEcosystem(string(ecosystem), entries)
	if err := deps.OCIImages.RecordManifest(ctx, tenantID, upstreamID, resolved, repo, digest, entries); err != nil {
		slog.WarnContext(ctx, "record oci manifest structure failed", "ecosystem", resolved, "name", repo, "digest", digest, "err", err)
	}
	return resolved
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
