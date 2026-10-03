package helmvirtual

import (
	"context"
	"io"
	"log/slog"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/registry"
)

// This file closes a storage-leak gap: deleting a registry, repointing an OCI tag, or overwriting
// a classic chart version all leave the superseded blob bytes in storage
// forever. Two different postures, deliberately:
//
//   - Registry deletion (gcRegistryStorage) runs synchronously, before
//     the registry's DB rows are deleted, and needs no orphan-checking at
//     all: every blob/manifest this registry's rows reference is uniquely
//     scoped to it (registry.Artifact.UpstreamID), so once the registry
//     is gone nothing else could ever reference that storage again.
//   - A tag repoint or chart-version overwrite (gcOrphanedOCIManifest /
//     gcClassicChartBlob) runs in a goroutine, detached from the request
//     that triggered it, so a slow or failing GC pass never adds latency
//     to (or fails) a push/upload that already succeeded. Content-addressed
//     storage means two tags/versions can legitimately share identical
//     bytes, so this checks for other live referrers before deleting
//     anything.
//
// Neither path attempts real mark-and-sweep across a registry's full
// history — only what a single operation just orphaned. A blob orphaned
// by some means other than these three (there isn't one today) would
// still leak; that's consistent with this being a bounded fix for the
// specific gaps that were called out, not a general GC subsystem.

// gcReadManifestBody reads a manifest's raw bytes back from storage, or
// "" if it's already gone (nothing to inspect — treated as an error by
// every caller, which just stops there).
func gcReadManifestBody(ctx context.Context, deps Deps, principal auth.Principal, registryID, repository, digest string) (string, error) {
	art := registry.Artifact{Ecosystem: "helm", Name: repository, Path: "manifests/" + digest, UpstreamID: registryID}
	rc, err := deps.Gateway.GetDirect(ctx, principal, art)
	if err != nil {
		return "", err
	}
	defer func() { _ = rc.Close() }()

	body, err := io.ReadAll(rc)
	if err != nil {
		return "", err
	}
	return string(body), nil
}

// gcDeleteManifestAndBlobs deletes the manifest at digest plus every
// blob it references, except any digest present in keep (still reachable
// through another live manifest in the same repository — nil means
// nothing to preserve, the whole-registry-deletion case). Best-effort:
// every failure is logged and skipped, never returned — the operation
// that orphaned this content has already succeeded by the time this
// runs.
func gcDeleteManifestAndBlobs(ctx context.Context, deps Deps, principal auth.Principal, registryID, repository, digest string, keep map[string]bool) {
	body, err := gcReadManifestBody(ctx, deps, principal, registryID, repository, digest)
	if err != nil {
		return // already gone, or unreadable — nothing more to do
	}

	for _, m := range api.OCIManifestDigestPattern.FindAllStringSubmatch(body, -1) {
		blobDigest := m[1]
		if keep[blobDigest] {
			continue
		}
		blobArt := registry.Artifact{Ecosystem: "helm", Name: repository, Path: "blobs/" + blobDigest, UpstreamID: registryID}
		if err := deps.Gateway.DeleteDirect(ctx, principal, blobArt); err != nil {
			slog.WarnContext(ctx, "helm gc: delete blob failed", "registry_id", registryID, "repository", repository, "digest", blobDigest, "err", err)
		}
	}

	manifestArt := registry.Artifact{Ecosystem: "helm", Name: repository, Path: "manifests/" + digest, UpstreamID: registryID}
	if err := deps.Gateway.DeleteDirect(ctx, principal, manifestArt); err != nil {
		slog.WarnContext(ctx, "helm gc: delete manifest failed", "registry_id", registryID, "repository", repository, "digest", digest, "err", err)
	}
}

// gcOrphanedOCIManifest deletes the manifest that used to sit at
// (registryID, repository, digest) — the value a tag just got repointed
// away from — along with any blob it alone referenced. Does nothing if
// digest is still pointed to by some other live tag in the same
// repository (repointing "latest" while "1.0.0" still points at the same
// manifest is entirely normal), and preserves any blob still reachable
// through one of those other live manifests. If any of those other
// manifests can't be read, this bails without deleting anything —
// wrongly leaking a blob is a far smaller problem than wrongly deleting
// one still in use.
func gcOrphanedOCIManifest(ctx context.Context, deps Deps, principal auth.Principal, registryID, repository, digest string) {
	live, err := deps.ManifestTags.ListTags(ctx, registryID)
	if err != nil {
		slog.WarnContext(ctx, "helm gc: list tags failed", "registry_id", registryID, "err", err)
		return
	}

	keep := map[string]bool{}
	for _, t := range live {
		if t.Repository != repository {
			continue
		}
		if t.Digest == digest {
			return // still referenced — nothing to GC
		}
		body, err := gcReadManifestBody(ctx, deps, principal, registryID, repository, t.Digest)
		if err != nil {
			return // can't prove what this live manifest needs — skip the whole pass
		}
		for _, m := range api.OCIManifestDigestPattern.FindAllStringSubmatch(body, -1) {
			keep[m[1]] = true
		}
	}

	gcDeleteManifestAndBlobs(ctx, deps, principal, registryID, repository, digest, keep)
}

// gcClassicChartBlob deletes the blob at digest for a classic chart
// (registryID, name) — the value a chart version just got overwritten
// away from — unless some other live version of that same chart still
// references the identical digest (content-addressed storage means two
// versions can legitimately share identical bytes).
func gcClassicChartBlob(ctx context.Context, deps Deps, principal auth.Principal, registryID, name, digest string) {
	charts, err := deps.HelmCharts.ListCharts(ctx, registryID)
	if err != nil {
		slog.WarnContext(ctx, "helm gc: list charts failed", "registry_id", registryID, "err", err)
		return
	}
	for _, c := range charts {
		if c.Name == name && c.ContentDigest == digest {
			return // still referenced — nothing to GC
		}
	}

	art := registry.Artifact{Ecosystem: "helm", Name: name, Path: "blobs/" + digest, UpstreamID: registryID}
	if err := deps.Gateway.DeleteDirect(ctx, principal, art); err != nil {
		slog.WarnContext(ctx, "helm gc: delete chart blob failed", "registry_id", registryID, "name", name, "digest", digest, "err", err)
	}
}

// gcRegistryStorage deletes every OCI manifest+blob and every classic
// chart blob a registry's rows currently reference — called
// synchronously by DeleteRegistryHandler, before the registry's DB rows
// (and therefore this function's only source of what to delete) are
// removed. No orphan-checking needed, unlike the repoint paths: once
// the registry itself is gone, nothing could ever reference this
// storage again.
func gcRegistryStorage(ctx context.Context, deps Deps, principal auth.Principal, registryID string) {
	tags, err := deps.ManifestTags.ListTags(ctx, registryID)
	if err != nil {
		slog.WarnContext(ctx, "helm gc: list tags failed", "registry_id", registryID, "err", err)
	} else {
		seen := map[string]bool{}
		for _, t := range tags {
			key := t.Repository + "@" + t.Digest
			if seen[key] {
				continue
			}
			seen[key] = true
			gcDeleteManifestAndBlobs(ctx, deps, principal, registryID, t.Repository, t.Digest, nil)
		}
	}

	charts, err := deps.HelmCharts.ListCharts(ctx, registryID)
	if err != nil {
		slog.WarnContext(ctx, "helm gc: list charts failed", "registry_id", registryID, "err", err)
		return
	}
	seen := map[string]bool{}
	for _, c := range charts {
		key := c.Name + "@" + c.ContentDigest
		if seen[key] {
			continue
		}
		seen[key] = true
		art := registry.Artifact{Ecosystem: "helm", Name: c.Name, Path: "blobs/" + c.ContentDigest, UpstreamID: registryID}
		if err := deps.Gateway.DeleteDirect(ctx, principal, art); err != nil {
			slog.WarnContext(ctx, "helm gc: delete chart blob failed", "registry_id", registryID, "name", c.Name, "digest", c.ContentDigest, "err", err)
		}
	}
}
