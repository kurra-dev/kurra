package helmvirtual

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/helmchart"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

// --- gcOrphanedOCIManifest --------------------------------------------

func TestGCOrphanedOCIManifest_DeletesUnreferencedManifestAndBlob(t *testing.T) {
	deps, _, tags := newHelmRegistryTestDeps(t)
	ctx := context.Background()
	principal := auth.Principal{TenantID: "t1"}

	blobDigest := gcTestDigest(0xaa)
	manifestDigest := gcTestDigest(0xbb)
	manifest := gcTestManifest(blobDigest)

	mustPutDirect(t, deps, principal, "charts/mychart", "blobs/"+blobDigest, "blob-bytes")
	mustPutDirect(t, deps, principal, "charts/mychart", "manifests/"+manifestDigest, manifest)

	// No live tag references manifestDigest — it's a true orphan.
	gcOrphanedOCIManifest(ctx, deps, principal, "r1", "charts/mychart", manifestDigest)

	assertGone(t, deps, principal, "r1", "charts/mychart", "manifests/"+manifestDigest)
	assertGone(t, deps, principal, "r1", "charts/mychart", "blobs/"+blobDigest)
	_ = tags
}

func TestGCOrphanedOCIManifest_PreservesStillReferencedManifest(t *testing.T) {
	deps, _, tags := newHelmRegistryTestDeps(t)
	ctx := context.Background()
	principal := auth.Principal{TenantID: "t1"}

	blobDigest := gcTestDigest(0xaa)
	manifestDigest := gcTestDigest(0xbb)
	manifest := gcTestManifest(blobDigest)

	mustPutDirect(t, deps, principal, "charts/mychart", "blobs/"+blobDigest, "blob-bytes")
	mustPutDirect(t, deps, principal, "charts/mychart", "manifests/"+manifestDigest, manifest)

	// A live tag still points at this digest (e.g. "1.0.0" while "latest"
	// just got repointed elsewhere) — GC must be a no-op.
	if _, err := tags.UpsertTag(ctx, "r1", "charts/mychart", "1.0.0", manifestDigest, "", 1); err != nil {
		t.Fatalf("UpsertTag: %v", err)
	}

	gcOrphanedOCIManifest(ctx, deps, principal, "r1", "charts/mychart", manifestDigest)

	assertPresent(t, deps, principal, "charts/mychart", "manifests/"+manifestDigest)
	assertPresent(t, deps, principal, "charts/mychart", "blobs/"+blobDigest)
}

func TestGCOrphanedOCIManifest_PreservesBlobSharedWithAnotherLiveManifest(t *testing.T) {
	deps, _, tags := newHelmRegistryTestDeps(t)
	ctx := context.Background()
	principal := auth.Principal{TenantID: "t1"}

	sharedBlob := gcTestDigest(0xaa)
	oldManifestDigest := gcTestDigest(0xbb)
	keepManifestDigest := gcTestDigest(0xcc)
	oldManifest := gcTestManifest(sharedBlob)
	keepManifest := gcTestManifest(sharedBlob)

	mustPutDirect(t, deps, principal, "charts/mychart", "blobs/"+sharedBlob, "blob-bytes")
	mustPutDirect(t, deps, principal, "charts/mychart", "manifests/"+oldManifestDigest, oldManifest)
	mustPutDirect(t, deps, principal, "charts/mychart", "manifests/"+keepManifestDigest, keepManifest)

	// "keep" tag still references keepManifestDigest, which references
	// the same blob oldManifestDigest also references.
	if _, err := tags.UpsertTag(ctx, "r1", "charts/mychart", "keep", keepManifestDigest, "", 1); err != nil {
		t.Fatalf("UpsertTag: %v", err)
	}

	gcOrphanedOCIManifest(ctx, deps, principal, "r1", "charts/mychart", oldManifestDigest)

	assertGone(t, deps, principal, "r1", "charts/mychart", "manifests/"+oldManifestDigest)
	assertPresent(t, deps, principal, "charts/mychart", "manifests/"+keepManifestDigest)
	assertPresent(t, deps, principal, "charts/mychart", "blobs/"+sharedBlob)
}

func TestGCOrphanedOCIManifest_IgnoresOtherRepositories(t *testing.T) {
	deps, _, tags := newHelmRegistryTestDeps(t)
	ctx := context.Background()
	principal := auth.Principal{TenantID: "t1"}

	blobDigest := gcTestDigest(0xaa)
	manifestDigest := gcTestDigest(0xbb)
	manifest := gcTestManifest(blobDigest)

	mustPutDirect(t, deps, principal, "charts/mychart", "blobs/"+blobDigest, "blob-bytes")
	mustPutDirect(t, deps, principal, "charts/mychart", "manifests/"+manifestDigest, manifest)

	// A tag in a *different* repository happens to share the same digest
	// string — must not count as a referrer for charts/mychart's copy
	// (different repository means a different storage key regardless).
	if _, err := tags.UpsertTag(ctx, "r1", "charts/other", "v1", manifestDigest, "", 1); err != nil {
		t.Fatalf("UpsertTag: %v", err)
	}

	gcOrphanedOCIManifest(ctx, deps, principal, "r1", "charts/mychart", manifestDigest)

	assertGone(t, deps, principal, "r1", "charts/mychart", "manifests/"+manifestDigest)
}

// --- gcClassicChartBlob -------------------------------------------------

func TestGCClassicChartBlob_DeletesUnreferencedBlob(t *testing.T) {
	deps, _, _ := newHelmRegistryTestDeps(t)
	deps.HelmCharts = newFakeHelmChartStore()
	ctx := context.Background()
	principal := auth.Principal{TenantID: "t1"}

	digest := gcTestDigest(0xaa)
	mustPutDirect(t, deps, principal, "mychart", "blobs/"+digest, "chart-bytes")

	gcClassicChartBlob(ctx, deps, principal, "r1", "mychart", digest)

	assertGone(t, deps, principal, "r1", "mychart", "blobs/"+digest)
}

func TestGCClassicChartBlob_PreservesBlobSharedByAnotherVersion(t *testing.T) {
	deps, _, _ := newHelmRegistryTestDeps(t)
	chartStore := newFakeHelmChartStore()
	deps.HelmCharts = chartStore
	ctx := context.Background()
	principal := auth.Principal{TenantID: "t1"}

	digest := gcTestDigest(0xaa)
	mustPutDirect(t, deps, principal, "mychart", "blobs/"+digest, "chart-bytes")

	// Version 0.2.0 happens to have byte-identical content to whatever
	// 0.1.0 (being overwritten) used to.
	if _, err := chartStore.UpsertChart(ctx, "r1", helmchart.Metadata{Name: "mychart", Version: "0.2.0"}, digest, 1); err != nil {
		t.Fatalf("UpsertChart: %v", err)
	}

	gcClassicChartBlob(ctx, deps, principal, "r1", "mychart", digest)

	assertPresent(t, deps, principal, "mychart", "blobs/"+digest)
}

// --- gcRegistryStorage ---------------------------------------------------

func TestGCRegistryStorage_DeletesEverythingCurrentlyReferenced(t *testing.T) {
	deps, _, tags := newHelmRegistryTestDeps(t)
	chartStore := newFakeHelmChartStore()
	deps.HelmCharts = chartStore
	ctx := context.Background()
	principal := auth.Principal{TenantID: "t1"}

	ociBlob := gcTestDigest(0xaa)
	ociManifest := gcTestDigest(0xbb)
	classicBlob := gcTestDigest(0xcc)

	mustPutDirect(t, deps, principal, "charts/mychart", "blobs/"+ociBlob, "oci-blob")
	mustPutDirect(t, deps, principal, "charts/mychart", "manifests/"+ociManifest, gcTestManifest(ociBlob))
	mustPutDirect(t, deps, principal, "mychart", "blobs/"+classicBlob, "classic-blob")

	if _, err := tags.UpsertTag(ctx, "r1", "charts/mychart", "0.1.0", ociManifest, "", 1); err != nil {
		t.Fatalf("UpsertTag: %v", err)
	}
	if _, err := chartStore.UpsertChart(ctx, "r1", helmchart.Metadata{Name: "mychart", Version: "0.1.0"}, classicBlob, 1); err != nil {
		t.Fatalf("UpsertChart: %v", err)
	}

	gcRegistryStorage(ctx, deps, principal, "r1")

	assertGone(t, deps, principal, "r1", "charts/mychart", "manifests/"+ociManifest)
	assertGone(t, deps, principal, "r1", "charts/mychart", "blobs/"+ociBlob)
	assertGone(t, deps, principal, "r1", "mychart", "blobs/"+classicBlob)
}

// --- wired end-to-end (async paths) --------------------------------------

func TestHelmVirtual_ManifestRepoint_GCsOldManifestAsync(t *testing.T) {
	deps, registries, _ := newHelmRegistryTestDeps(t)
	reg := registerFakeHelmRegistry(t, registries)

	principal := auth.Principal{TenantID: "t1"}
	push := func(blobByte byte) string {
		blobDigest := gcTestDigest(blobByte)
		blobArt := registry.Artifact{Ecosystem: "helm", Name: "charts/mychart", Path: "blobs/" + blobDigest, UpstreamID: reg.ID}
		if _, err := deps.Gateway.PutDirect(context.Background(), principal, blobArt, bytes.NewBufferString("chart-bytes")); err != nil {
			t.Fatalf("PutDirect blob: %v", err)
		}
		manifest := gcTestManifest(blobDigest)
		router := api.NewHostRouter(apiDeps(deps), http.NotFoundHandler())
		req := httptest.NewRequest(http.MethodPut, "/v2/charts/mychart/manifests/0.1.0", bytes.NewBufferString(manifest))
		req.Host = "charts.test"
		req.Header.Set("Authorization", "Bearer cg_test")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusCreated {
			t.Fatalf("push status = %d, body = %s", rec.Code, rec.Body.String())
		}
		return rec.Header().Get("Docker-Content-Digest")
	}

	oldManifestDigest := push(0x01)
	push(0x02) // repoints "0.1.0" to new content — orphans oldManifestDigest

	oldArt := registry.Artifact{Ecosystem: "helm", Name: "charts/mychart", Path: "manifests/" + oldManifestDigest, UpstreamID: reg.ID}
	waitForGone(t, deps, principal, oldArt)
}

func TestHelmClassic_ChartOverwrite_GCsOldBlobAsync(t *testing.T) {
	deps, registries, _ := newHelmRegistryTestDeps(t)
	chartStore := newFakeHelmChartStore()
	deps.HelmCharts = chartStore
	reg := registerFakeHelmRegistry(t, registries)

	upload := func(chartYAML string) {
		archive := buildTestChartArchive(t, chartYAML)
		body, contentType := multipartChartBody(t, "mychart-0.1.0.tgz", archive)
		router := api.NewRouter(apiDeps(deps))
		req := httptest.NewRequest(http.MethodPost, "/api/v1/tenants/t1/helm-registries/"+reg.ID+"/charts", body)
		req.Header.Set("Authorization", "Bearer cg_test")
		req.Header.Set("Content-Type", contentType)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusCreated {
			t.Fatalf("upload status = %d, body = %s", rec.Code, rec.Body.String())
		}
	}

	upload("name: mychart\nversion: 0.1.0\ndescription: v1\n")
	oldDigest := chartStore.charts[chartKey(reg.ID, "mychart", "0.1.0")].ContentDigest

	upload("name: mychart\nversion: 0.1.0\ndescription: v2 (different bytes)\n")

	principal := auth.Principal{TenantID: "t1"}
	oldArt := registry.Artifact{Ecosystem: "helm", Name: "mychart", Path: "blobs/" + oldDigest, UpstreamID: reg.ID}
	waitForGone(t, deps, principal, oldArt)
}

func TestDeleteHelmRegistry_GCsStorageSynchronously(t *testing.T) {
	deps, registries, tags := newHelmRegistryTestDeps(t)
	deps.HelmCharts = newFakeHelmChartStore()
	deps.Tenancy = newFakeTenancyStore(tenancy.Tenant{ID: "t1", MaxUpstreams: 5})
	adminTokenFor(&deps)
	reg := registerFakeHelmRegistry(t, registries)

	principal := auth.Principal{TenantID: "t1"}
	blobDigest := gcTestDigest(0xaa)
	manifestDigest := gcTestDigest(0xbb)
	blobArt := registry.Artifact{Ecosystem: "helm", Name: "charts/mychart", Path: "blobs/" + blobDigest, UpstreamID: reg.ID}
	manifestArt := registry.Artifact{Ecosystem: "helm", Name: "charts/mychart", Path: "manifests/" + manifestDigest, UpstreamID: reg.ID}
	if _, err := deps.Gateway.PutDirect(context.Background(), principal, blobArt, bytes.NewBufferString("blob")); err != nil {
		t.Fatalf("PutDirect blob: %v", err)
	}
	if _, err := deps.Gateway.PutDirect(context.Background(), principal, manifestArt, bytes.NewBufferString(gcTestManifest(blobDigest))); err != nil {
		t.Fatalf("PutDirect manifest: %v", err)
	}
	if _, err := tags.UpsertTag(context.Background(), reg.ID, "charts/mychart", "0.1.0", manifestDigest, "", 1); err != nil {
		t.Fatalf("UpsertTag: %v", err)
	}

	router := api.NewRouter(apiDeps(deps))
	req := httptest.NewRequest(http.MethodDelete, "/api/v1/tenants/t1/helm-registries/"+reg.ID, nil)
	req.Header.Set("Authorization", "Bearer cg_test")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("delete status = %d, body = %s", rec.Code, rec.Body.String())
	}

	// Synchronous — no polling needed, unlike the repoint paths.
	assertGone(t, deps, principal, reg.ID, "charts/mychart", "blobs/"+blobDigest)
	assertGone(t, deps, principal, reg.ID, "charts/mychart", "manifests/"+manifestDigest)
}
