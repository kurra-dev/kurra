// oci_image_history.go extracts an OCI/Docker image's per-layer build
// history — the command that produced each layer — from the one place
// the wire format actually carries it: the image config blob's "history"
// array (OCI image-spec config.json, and the identical Docker v1 schema
// it's descended from). This is the same field
// github.com/P3GLEG/Whaler reads to reconstruct a Dockerfile-shaped view
// of an image; kurra's own reader here is a clean-room decode of the
// documented schema, not a derivative of Whaler's (GPL-licensed) code.
//
// Extraction is transparent and piggybacked on a real pull: it only ever
// runs the moment kurra downloads a config blob from upstream for the
// first time (see maybeRecordOCIConfigMetadata's caller, ociBlobGetHandler)
// — never as a proactive upstream fetch of its own. A config cached some
// other way is read back from the cache when its history is first asked
// for (backfillOCIImageHistory). Helm's
// own config-blob metadata (Chart.yaml, not a "history" array) shares that
// same entry point — see oci_helm_chart_metadata.go.
package api

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strings"

	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/catalog"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/ociimage"
	"github.com/kurra-dev/kurra/internal/storage"
)

// ociMaxConfigBytesForHistory bounds how large a blob kurra will buffer in
// memory to extract history from — real image configs are KB-sized; this
// is generous headroom, not a real limit. A config blob over this is still served to the client normally,
// just without history extraction — best-effort, never a request failure.
const ociMaxConfigBytesForHistory = 8 << 20

// ociImageConfigHistoryEntry decodes exactly the fields this file needs
// off one entry of an image config's "history" array.
type ociImageConfigHistoryEntry struct {
	Created    string `json:"created"`
	CreatedBy  string `json:"created_by"`
	Author     string `json:"author"`
	Comment    string `json:"comment"`
	EmptyLayer bool   `json:"empty_layer"`
}

// ociImageConfig decodes only the "history" field off an image config
// blob — the same partial-decode, schema-drift-resistant approach
// ociManifestStructure/ociManifestEnvelope already use elsewhere in this
// package.
type ociImageConfig struct {
	History []ociImageConfigHistoryEntry `json:"history"`
}

// parseOCIImageHistory decodes body (an image config blob) into the
// HistoryEntry rows oci_image_config_history records, in the order they
// appear. ok is false for anything that doesn't decode as valid JSON —
// same "skip recording, never fail the request" contract as
// parseOCIManifestEntries. A config with no "history" field at all (valid,
// if unusual) decodes to a nil/empty slice with ok true, same as an empty
// array would.
func parseOCIImageHistory(body []byte) (entries []ociimage.HistoryEntry, ok bool) {
	var cfg ociImageConfig
	if err := json.Unmarshal(body, &cfg); err != nil {
		return nil, false
	}
	entries = make([]ociimage.HistoryEntry, len(cfg.History))
	for i, h := range cfg.History {
		entries[i] = ociimage.HistoryEntry{
			Position:   i,
			Created:    h.Created,
			CreatedBy:  h.CreatedBy,
			Author:     h.Author,
			Comment:    h.Comment,
			EmptyLayer: h.EmptyLayer,
		}
	}
	return entries, true
}

// maybeRecordOCIConfigMetadata inspects a blob that's just been fetched
// from upstream for the first time and, if it's a manifest's
// already-recorded config blob (per deps.OCIImages.ConfigDigestSize —
// populated by an earlier recordOCIManifest call for the manifest that
// references it) within ociMaxConfigBytesForHistory, reads it fully,
// extracts+records whatever that config blob actually carries — a
// Docker/OCI image's build history, or a Helm chart's Chart.yaml fields
// (see parseHelmChartMetadata) — and hands the bytes back for the caller
// to serve directly — rc has already been drained in that case, so the
// caller must not stream it again. Which parser runs is decided by the
// config blob's own recorded media type (ociimage.HelmConfigMediaType),
// never by the upstream's Ecosystem label: a registry like ghcr.io can
// serve both container images and Helm charts under the same hostname,
// so an upstream configured as "docker" can still front a repo whose
// config blob is genuinely a Chart.yaml. buffered is false for every
// other blob (an ordinary layer, a config kurra hasn't seen a manifest
// for yet, one that's too large, or any lookup/read error along the
// way), in which case rc is untouched and the caller should stream it as
// usual — this is always best-effort bookkeeping piggybacked on a real
// pull, never something that should change how the blob itself gets
// served.
//
// err is set once rc has been read from: a read error, or bytes that are not
// the config its manifest named (size or sha256 digest). The caller answers
// it without serving anything.
func maybeRecordOCIConfigMetadata(ctx context.Context, deps Deps, tenantID, upstreamID string, ecosystem ecosystem.Ecosystem, repo, digest string, rc io.Reader) (body []byte, buffered bool, err error) {
	if deps.OCIImages == nil {
		return nil, false, nil
	}

	sizeBytes, configMediaType, ok, err := deps.OCIImages.ConfigDigestSize(ctx, tenantID, upstreamID, string(ecosystem), repo, digest)
	if err != nil {
		slog.WarnContext(ctx, "oci config digest lookup failed", "ecosystem", ecosystem, "name", repo, "digest", digest, "err", err)
		return nil, false, nil
	}
	if !ok || sizeBytes <= 0 || sizeBytes > ociMaxConfigBytesForHistory {
		return nil, false, nil
	}

	// Read one byte past the recorded size: a body that is not exactly the
	// config the manifest named never reaches its digest check (that runs at
	// EOF), so it is checked here before anything is served or recorded.
	body, err = io.ReadAll(io.LimitReader(rc, sizeBytes+1))
	if err != nil {
		slog.WarnContext(ctx, "oci config blob read failed", "ecosystem", ecosystem, "name", repo, "digest", digest, "err", err)
		return nil, false, err
	}
	if !configBlobMatches(body, sizeBytes, digest) {
		return nil, false, fmt.Errorf("%w: config blob %s is not the bytes its manifest names", cache.ErrIntegrity, digest)
	}

	if configMediaType == ociimage.HelmConfigMediaType {
		if meta, ok := parseHelmChartMetadata(body); ok {
			if err := deps.OCIImages.RecordChartMetadata(ctx, tenantID, upstreamID, string(ecosystem), repo, digest, meta); err != nil {
				slog.WarnContext(ctx, "record helm chart metadata failed", "ecosystem", ecosystem, "name", repo, "digest", digest, "err", err)
			}
		}
	} else if entries, ok := parseOCIImageHistory(body); ok {
		if err := deps.OCIImages.RecordImageHistory(ctx, tenantID, upstreamID, string(ecosystem), repo, digest, entries); err != nil {
			slog.WarnContext(ctx, "record oci image history failed", "ecosystem", ecosystem, "name", repo, "digest", digest, "err", err)
		}
	}
	return body, true, nil
}

// backfillOCIImageHistory reads a mirror image's config blob from the
// tenant's cache and records its history, for a config cached by a path
// that never passed through ociBlobGetHandler (an SBOM build fetching the
// image itself) or cached before history was recorded. Nil when the tenant
// has not cached that config, or on any error: the history stays empty.
func backfillOCIImageHistory(ctx context.Context, deps Deps, tenantID, ecosystem, name, configDigest string) []ociimage.HistoryEntry {
	if deps.OCIImages == nil || deps.Catalog == nil || deps.Gateway == nil || !ociimage.ValidDigest(configDigest) {
		return nil
	}
	rec, err := deps.Catalog.Get(ctx, tenantID, ecosystem, name, "", "blobs/"+configDigest)
	if err != nil {
		if !errors.Is(err, catalog.ErrNotFound) && !errors.Is(err, catalog.ErrAmbiguous) {
			slog.WarnContext(ctx, "oci config lookup for history failed", "ecosystem", ecosystem, "name", name, "digest", configDigest, "err", err)
		}
		return nil
	}
	size, mediaType, ok, err := deps.OCIImages.ConfigDigestSize(ctx, tenantID, rec.UpstreamID, ecosystem, name, configDigest)
	if err != nil || !ok || mediaType == ociimage.HelmConfigMediaType || size <= 0 || size > ociMaxConfigBytesForHistory {
		return nil
	}
	store, err := deps.Gateway.TenantStorage(ctx, tenantID)
	if err != nil {
		return nil
	}
	rc, err := store.Get(ctx, rec.StorageKey)
	if err != nil {
		if !errors.Is(err, storage.ErrNotFound) {
			slog.WarnContext(ctx, "oci config read for history failed", "ecosystem", ecosystem, "name", name, "digest", configDigest, "err", err)
		}
		return nil
	}
	defer func() { _ = rc.Close() }()
	body, err := io.ReadAll(io.LimitReader(rc, size+1))
	if err != nil || !configBlobMatches(body, size, configDigest) {
		return nil
	}
	entries, ok := parseOCIImageHistory(body)
	if !ok {
		return nil
	}
	if err := deps.OCIImages.RecordImageHistory(ctx, tenantID, rec.UpstreamID, ecosystem, name, configDigest, entries); err != nil {
		slog.WarnContext(ctx, "record oci image history failed", "ecosystem", ecosystem, "name", name, "digest", configDigest, "err", err)
	}
	return entries
}

// configBlobMatches reports whether body is size bytes long and, for a sha256
// digest, hashes to it.
func configBlobMatches(body []byte, size int64, digest string) bool {
	if int64(len(body)) != size {
		return false
	}
	want, ok := strings.CutPrefix(digest, "sha256:")
	if !ok {
		return true
	}
	sum := sha256.Sum256(body)
	return hex.EncodeToString(sum[:]) == want
}
