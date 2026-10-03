package helmvirtual

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"strings"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/helmchart"
	"github.com/kurra-dev/kurra/internal/registry"
)

// Two catalogs exist for a virtual Helm registry — the OCI tag index
// (internal/manifesttag, populated by `helm push oci://...`) and the
// classic index.yaml catalog (internal/helmchart, populated by the
// multipart chart-upload endpoint) — and until now, each protocol only
// ever saw what came in through its own door. This file closes that:
// every successful write to either catalog also tries to populate the
// other, so `helm push` makes a chart show up in `helm repo update` too,
// and a classic upload makes it `helm pull`-able. Both directions are
// best-effort and run detached from the request that triggered them
// (context.WithoutCancel, same posture as gc.go) — a failure here never
// affects the push/upload that already succeeded, since sync is additive
// on top of it, not a dependency of it.
const (
	helmChartContentMediaType = "application/vnd.cncf.helm.chart.content.v1.tar+gzip"
	helmChartConfigMediaType  = "application/vnd.cncf.helm.config.v1+json"
	ociImageManifestMediaType = "application/vnd.oci.image.manifest.v1+json"
)

// syncClassicCatalogFromOCIPush finds the chart-content layer in a
// just-pushed manifest, parses Chart.yaml out of it, and upserts it into
// the classic catalog under the chart's own name/version (from Chart.yaml
// itself, not the OCI repository/tag strings, which don't have to match
// it). The chart bytes get written to a second storage key in the
// process (registry.Artifact.Name differs — repository-scoped for OCI,
// chart-name-scoped for classic) rather than teaching
// helmChartDownloadHandler to resolve the OCI-scoped one instead, so
// both download paths keep working exactly as they already do. Does
// nothing (silently) if the manifest has no Helm chart-content layer, or
// its content isn't a valid Helm chart archive — not every OCI push
// against a virtual Helm registry is guaranteed to be a well-formed
// chart, even though in practice it always will be.
func syncClassicCatalogFromOCIPush(ctx context.Context, deps Deps, principal auth.Principal, registryID, repository string, manifestBody []byte) {
	var envelope struct {
		Layers []struct {
			MediaType string `json:"mediaType"`
			Digest    string `json:"digest"`
		} `json:"layers"`
	}
	if err := json.Unmarshal(manifestBody, &envelope); err != nil {
		return
	}
	var contentDigest string
	for _, l := range envelope.Layers {
		if l.MediaType == helmChartContentMediaType {
			contentDigest = l.Digest
			break
		}
	}
	if contentDigest == "" {
		return
	}

	srcArt := registry.Artifact{Ecosystem: "helm", Name: repository, Path: "blobs/" + contentDigest, UpstreamID: registryID}
	rc, err := deps.Gateway.GetDirect(ctx, principal, srcArt)
	if err != nil {
		slog.WarnContext(ctx, "helm catalog sync: read chart-content blob failed", "registry_id", registryID, "repository", repository, "err", err)
		return
	}
	body, err := io.ReadAll(rc)
	_ = rc.Close()
	if err != nil {
		slog.WarnContext(ctx, "helm catalog sync: read chart-content blob failed", "registry_id", registryID, "repository", repository, "err", err)
		return
	}

	md, err := helmchart.ParseArchive(bytes.NewReader(body))
	if err != nil {
		return // not a valid Helm chart archive — nothing to sync
	}

	dstArt := registry.Artifact{Ecosystem: "helm", Name: md.Name, Path: "blobs/" + contentDigest, UpstreamID: registryID}
	if _, err := deps.Gateway.PutDirect(ctx, principal, dstArt, bytes.NewReader(body)); err != nil {
		slog.WarnContext(ctx, "helm catalog sync: write classic blob failed", "registry_id", registryID, "name", md.Name, "err", err)
		return
	}

	// Same GC-eligible-old-digest pattern as UploadChartHandler.
	var oldDigest string
	if old, err := deps.HelmCharts.GetChart(ctx, registryID, md.Name, md.Version); err == nil {
		oldDigest = old.ContentDigest
	}
	if _, err := deps.HelmCharts.UpsertChart(ctx, registryID, md, contentDigest, int64(len(body))); err != nil {
		slog.WarnContext(ctx, "helm catalog sync: upsert classic chart failed", "registry_id", registryID, "name", md.Name, "err", err)
		return
	}
	if oldDigest != "" && oldDigest != contentDigest {
		gcClassicChartBlob(ctx, deps, principal, registryID, md.Name, oldDigest)
	}
}

// syncOCICatalogFromClassicUpload is the reverse direction: it
// synthesizes a minimal, valid OCI manifest (a config blob built from
// the chart's own parsed Chart.yaml, plus the chart-content layer
// already sitting at contentDigest under this same chart-name-scoped
// storage key) and upserts the OCI tag index under repository ==
// md.Name — the natural default when nothing else picked a repository
// path. A tenant who also explicitly `helm push`es the same chart under
// a nested repository (e.g. "team/mychart") ends up with two independent
// OCI repository entries for it, not a conflict — repository is part of
// OCI's own addressing, and classic uploads never had one to begin with.
// Cheaper than the other direction: the chart bytes already live at the
// right storage key (repository defaults to the chart name), so nothing
// needs to be re-fetched or duplicated, only the config blob and
// manifest are new writes.
func syncOCICatalogFromClassicUpload(ctx context.Context, deps Deps, principal auth.Principal, registryID string, md helmchart.Metadata, contentDigest string, sizeBytes int64) {
	configJSON, err := json.Marshal(md.Rest)
	if err != nil {
		slog.WarnContext(ctx, "helm catalog sync: marshal chart config failed", "registry_id", registryID, "name", md.Name, "err", err)
		return
	}
	configSum := sha256.Sum256(configJSON)
	configDigest := "sha256:" + hex.EncodeToString(configSum[:])
	configArt := registry.Artifact{Ecosystem: "helm", Name: md.Name, Path: "blobs/" + configDigest, UpstreamID: registryID}
	if _, err := deps.Gateway.PutDirect(ctx, principal, configArt, bytes.NewReader(configJSON)); err != nil {
		slog.WarnContext(ctx, "helm catalog sync: write config blob failed", "registry_id", registryID, "name", md.Name, "err", err)
		return
	}

	manifest := fmt.Sprintf(
		`{"schemaVersion":2,"config":{"mediaType":%q,"digest":%q,"size":%d},"layers":[{"mediaType":%q,"digest":%q,"size":%d}]}`,
		helmChartConfigMediaType, configDigest, len(configJSON),
		helmChartContentMediaType, contentDigest, sizeBytes,
	)
	manifestSum := sha256.Sum256([]byte(manifest))
	manifestDigest := "sha256:" + hex.EncodeToString(manifestSum[:])
	manifestArt := registry.Artifact{Ecosystem: "helm", Name: md.Name, Path: "manifests/" + manifestDigest, UpstreamID: registryID}
	if _, err := deps.Gateway.PutDirect(ctx, principal, manifestArt, strings.NewReader(manifest)); err != nil {
		slog.WarnContext(ctx, "helm catalog sync: write synthesized manifest failed", "registry_id", registryID, "name", md.Name, "err", err)
		return
	}

	var oldDigest string
	if old, err := deps.ManifestTags.ResolveTag(ctx, registryID, md.Name, md.Version); err == nil {
		oldDigest = old.Digest
	}
	if _, err := deps.ManifestTags.UpsertTag(ctx, registryID, md.Name, md.Version, manifestDigest, ociImageManifestMediaType, int64(len(manifest))); err != nil {
		slog.WarnContext(ctx, "helm catalog sync: upsert OCI tag failed", "registry_id", registryID, "name", md.Name, "err", err)
		return
	}
	if oldDigest != "" && oldDigest != manifestDigest {
		gcOrphanedOCIManifest(ctx, deps, principal, registryID, md.Name, oldDigest)
	}
}
