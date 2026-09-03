// Package ociimage records OCI-protocol structure kurra's byte-cache
// (internal/catalog) has no concept of: which tag currently points at
// which manifest digest, and what a manifest is made of (config/layers,
// or per-platform child manifests for a multi-arch index).
//
// This is deliberately separate from internal/catalog: catalog only
// knows opaque cached bytes, keyed by ecosystem/name/version/path, and a
// tag-addressed manifest pull is always live-proxied and never cached
// (see internal/api/oci.go's ociProxyGetAuthenticated) — most real pulls
// (`docker pull foo:latest`) leave no cached_artifacts row for the
// manifest at all, only for the blobs it references. Store is the
// authoritative source for "what does this tag point at" and "what is
// this manifest made of" regardless of whether the manifest's own bytes
// were ever durably cached.
package ociimage

import (
	"context"
	"time"
)

// Role distinguishes what a ManifestEntry's digest points at.
type Role string

const (
	// RoleConfig is a manifest's single config blob — always position 0.
	RoleConfig Role = "config"
	// RoleLayer is one filesystem layer blob.
	RoleLayer Role = "layer"
	// RoleManifest is one child manifest of a multi-arch index/manifest
	// list — Platform is set, SizeBytes/MediaType describe the child
	// manifest itself, not a layer.
	RoleManifest Role = "manifest"
)

// Tag is a repo's tag currently pointing at ManifestDigest — mutable, a
// tag can be repointed by a later push/pull.
type Tag struct {
	Tag            string
	ManifestDigest string
	MediaType      string
	ResolvedAt     time.Time
}

// ManifestEntry is one descriptor a manifest/index references. A
// manifest's structure is immutable once recorded — digest-addressed
// content can't legitimately change — so entries are write-once per
// (ecosystem, name, manifest digest).
type ManifestEntry struct {
	Role      Role
	Position  int // index within its own JSON array; RoleConfig is always 0
	Digest    string
	MediaType string
	SizeBytes int64
	Platform  string // set only for RoleManifest
}

// Store records and reads back tag/manifest-structure bookkeeping for
// one tenant's OCI-family repos (docker, helm, or any other
// distribution-spec mirror).
type Store interface {
	// RecordTag upserts name's current tag->digest pointer.
	RecordTag(ctx context.Context, tenantID, upstreamID, ecosystem, name, tag, digest, mediaType string) error
	// RecordManifest persists digest's structure. A no-op if digest is
	// already recorded — manifests are content-addressed, so an existing
	// row's entries never need updating, only a cheap existence check.
	RecordManifest(ctx context.Context, tenantID, upstreamID, ecosystem, name, digest string, entries []ManifestEntry) error
	// ListTags returns every known tag for one repo, most-recently
	// resolved first.
	ListTags(ctx context.Context, tenantID, ecosystem, name string) ([]Tag, error)
	// GetManifest returns digest's recorded structure, ordered by role
	// then position. Returns an empty, nil-error slice if nothing has
	// been recorded for it yet (a manifest kurra has never actually seen
	// the bytes of) — there's no real distinction between "digest
	// unknown" and "digest known but has no entries," so unlike
	// catalog.Get this has no ErrNotFound of its own.
	GetManifest(ctx context.Context, tenantID, ecosystem, name, digest string) ([]ManifestEntry, error)
}
