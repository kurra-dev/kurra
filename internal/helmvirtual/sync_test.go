package helmvirtual

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/helmchart"
	"github.com/kurra-dev/kurra/internal/registry"
)

// --- syncClassicCatalogFromOCIPush --------------------------------------

func TestSyncClassicCatalogFromOCIPush_PopulatesClassicCatalog(t *testing.T) {
	deps, _, _ := newHelmRegistryTestDeps(t)
	chartStore := newFakeHelmChartStore()
	deps.HelmCharts = chartStore
	ctx := context.Background()
	principal := auth.Principal{TenantID: "t1"}

	archive := buildTestChartArchive(t, "name: mychart\nversion: 0.1.0\ndescription: from OCI\n")
	contentDigest := gcTestDigest(0xaa)
	mustPutDirect(t, deps, principal, "charts/mychart", "blobs/"+contentDigest, string(archive))
	manifest := gcTestManifestWithChartContentLayer(contentDigest)

	syncClassicCatalogFromOCIPush(ctx, deps, principal, "r1", "charts/mychart", []byte(manifest))

	chart, err := chartStore.GetChart(ctx, "r1", "mychart", "0.1.0")
	if err != nil {
		t.Fatalf("expected the chart to appear in the classic catalog: %v", err)
	}
	if chart.ContentDigest != contentDigest || chart.Description != "from OCI" {
		t.Fatalf("unexpected chart: %+v", chart)
	}
	// The bytes must also be reachable under the classic (name-scoped)
	// storage key, not just the OCI (repository-scoped) one.
	assertPresent(t, deps, principal, "mychart", "blobs/"+contentDigest)
}

func TestSyncClassicCatalogFromOCIPush_IgnoresManifestWithNoChartContentLayer(t *testing.T) {
	deps, _, _ := newHelmRegistryTestDeps(t)
	chartStore := newFakeHelmChartStore()
	deps.HelmCharts = chartStore
	ctx := context.Background()
	principal := auth.Principal{TenantID: "t1"}

	// A manifest whose only layer is some other artifact type — not a
	// Helm chart, nothing to sync.
	manifest := `{"schemaVersion":2,"config":{"digest":"sha256:aa"},"layers":[{"mediaType":"application/vnd.oci.image.layer.v1.tar","digest":"sha256:bb"}]}`

	syncClassicCatalogFromOCIPush(ctx, deps, principal, "r1", "charts/other", []byte(manifest))

	if _, err := chartStore.GetChart(ctx, "r1", "mychart", "0.1.0"); !errors.Is(err, helmchart.ErrNotFound) {
		t.Fatalf("expected nothing synced, got %v", err)
	}
}

func TestSyncClassicCatalogFromOCIPush_GCsOldClassicBlobOnRepush(t *testing.T) {
	deps, _, _ := newHelmRegistryTestDeps(t)
	chartStore := newFakeHelmChartStore()
	deps.HelmCharts = chartStore
	ctx := context.Background()
	principal := auth.Principal{TenantID: "t1"}

	archive1 := buildTestChartArchive(t, "name: mychart\nversion: 0.1.0\ndescription: v1\n")
	digest1 := gcTestDigest(0xaa)
	mustPutDirect(t, deps, principal, "charts/mychart", "blobs/"+digest1, string(archive1))
	syncClassicCatalogFromOCIPush(ctx, deps, principal, "r1", "charts/mychart", []byte(gcTestManifestWithChartContentLayer(digest1)))
	assertPresent(t, deps, principal, "mychart", "blobs/"+digest1)

	archive2 := buildTestChartArchive(t, "name: mychart\nversion: 0.1.0\ndescription: v2\n")
	digest2 := gcTestDigest(0xbb)
	mustPutDirect(t, deps, principal, "charts/mychart", "blobs/"+digest2, string(archive2))
	syncClassicCatalogFromOCIPush(ctx, deps, principal, "r1", "charts/mychart", []byte(gcTestManifestWithChartContentLayer(digest2)))

	assertGone(t, deps, principal, "r1", "mychart", "blobs/"+digest1)
	assertPresent(t, deps, principal, "mychart", "blobs/"+digest2)
}

// --- syncOCICatalogFromClassicUpload -------------------------------------

func TestSyncOCICatalogFromClassicUpload_PopulatesOCICatalog(t *testing.T) {
	deps, _, tags := newHelmRegistryTestDeps(t)
	ctx := context.Background()
	principal := auth.Principal{TenantID: "t1"}

	md := helmchart.Metadata{
		Name: "mychart", Version: "0.1.0",
		Rest: map[string]any{"name": "mychart", "version": "0.1.0", "description": "from classic"},
	}
	contentDigest := gcTestDigest(0xaa)
	mustPutDirect(t, deps, principal, "mychart", "blobs/"+contentDigest, "chart-bytes")

	syncOCICatalogFromClassicUpload(ctx, deps, principal, "r1", md, contentDigest, 11)

	tag, err := tags.ResolveTag(ctx, "r1", "mychart", "0.1.0")
	if err != nil {
		t.Fatalf("expected an OCI tag pointing at the synthesized manifest: %v", err)
	}

	rc, err := deps.Gateway.GetDirect(ctx, principal, registry.Artifact{Ecosystem: "helm", Name: "mychart", Path: "manifests/" + tag.Digest, UpstreamID: "r1"})
	if err != nil {
		t.Fatalf("expected the synthesized manifest to be readable: %v", err)
	}
	defer rc.Close()
	var manifest struct {
		SchemaVersion int `json:"schemaVersion"`
		Config        struct {
			MediaType string `json:"mediaType"`
			Digest    string `json:"digest"`
		} `json:"config"`
		Layers []struct {
			MediaType string `json:"mediaType"`
			Digest    string `json:"digest"`
		} `json:"layers"`
	}
	if err := json.NewDecoder(rc).Decode(&manifest); err != nil {
		t.Fatalf("synthesized manifest isn't valid JSON: %v", err)
	}
	if manifest.SchemaVersion != 2 || len(manifest.Layers) != 1 || manifest.Layers[0].Digest != contentDigest || manifest.Layers[0].MediaType != helmChartContentMediaType {
		t.Fatalf("unexpected synthesized manifest: %+v", manifest)
	}
	if manifest.Config.MediaType != helmChartConfigMediaType {
		t.Fatalf("unexpected config media type: %q", manifest.Config.MediaType)
	}
}

func TestSyncOCICatalogFromClassicUpload_GCsOldManifestOnOverwrite(t *testing.T) {
	deps, _, tags := newHelmRegistryTestDeps(t)
	ctx := context.Background()
	principal := auth.Principal{TenantID: "t1"}

	md := helmchart.Metadata{Name: "mychart", Version: "0.1.0", Rest: map[string]any{"name": "mychart", "version": "0.1.0"}}

	digest1 := gcTestDigest(0xaa)
	mustPutDirect(t, deps, principal, "mychart", "blobs/"+digest1, "v1")
	syncOCICatalogFromClassicUpload(ctx, deps, principal, "r1", md, digest1, 2)
	oldManifestDigest := mustResolveTagDigest(t, tags, "r1", "mychart", "0.1.0")

	digest2 := gcTestDigest(0xbb)
	mustPutDirect(t, deps, principal, "mychart", "blobs/"+digest2, "v2")
	syncOCICatalogFromClassicUpload(ctx, deps, principal, "r1", md, digest2, 2)

	assertGone(t, deps, principal, "r1", "mychart", "manifests/"+oldManifestDigest)
}

// --- wired end-to-end (real handlers, async) ------------------------------

func TestHelmVirtual_ManifestPut_SyncsClassicCatalogAsync(t *testing.T) {
	deps, registries, _ := newHelmRegistryTestDeps(t)
	chartStore := newFakeHelmChartStore()
	deps.HelmCharts = chartStore
	reg := registerFakeHelmRegistry(t, registries)

	archive := buildTestChartArchive(t, "name: mychart\nversion: 0.1.0\ndescription: pushed via oci\n")
	principal := auth.Principal{TenantID: "t1"}
	contentDigest := gcTestDigest(0xaa)
	blobArt := registry.Artifact{Ecosystem: "helm", Name: "charts/mychart", Path: "blobs/" + contentDigest, UpstreamID: reg.ID}
	if _, err := deps.Gateway.PutDirect(context.Background(), principal, blobArt, bytes.NewReader(archive)); err != nil {
		t.Fatalf("PutDirect: %v", err)
	}

	router := api.NewHostRouter(apiDeps(deps), http.NotFoundHandler())
	req := httptest.NewRequest(http.MethodPut, "/v2/charts/mychart/manifests/0.1.0", bytes.NewBufferString(gcTestManifestWithChartContentLayer(contentDigest)))
	req.Host = "charts.test"
	req.Header.Set("Authorization", "Bearer cg_test")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("push status = %d, body = %s", rec.Code, rec.Body.String())
	}

	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		if _, err := chartStore.GetChart(context.Background(), reg.ID, "mychart", "0.1.0"); err == nil {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("expected the OCI push to sync into the classic catalog within 1s")
}

func TestHelmClassic_Upload_SyncsOCICatalogAsync(t *testing.T) {
	deps, registries, tags := newHelmRegistryTestDeps(t)
	deps.HelmCharts = newFakeHelmChartStore()
	reg := registerFakeHelmRegistry(t, registries)

	archive := buildTestChartArchive(t, "name: mychart\nversion: 0.1.0\ndescription: uploaded classic\n")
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

	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		if _, err := tags.ResolveTag(context.Background(), reg.ID, "mychart", "0.1.0"); err == nil {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("expected the classic upload to sync into the OCI catalog within 1s")
}
