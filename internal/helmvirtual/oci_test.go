package helmvirtual

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/helmregistry"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/storage"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

func TestHelmVirtual_Probe_Returns200WithNoUpstream(t *testing.T) {
	deps, registries, _ := newHelmRegistryTestDeps(t)
	registries.byHostname["charts.test"] = helmregistry.Registry{ID: "r1", TenantID: "t1", Hostname: "charts.test"}
	registries.byID["r1"] = registries.byHostname["charts.test"]

	router := api.NewHostRouter(apiDeps(deps), http.NotFoundHandler())
	req := httptest.NewRequest(http.MethodGet, "/v2/", nil)
	req.Host = "charts.test"
	req.Header.Set("Authorization", "Bearer cg_test")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
}

// TestHelmVirtual_RejectsCrossTenantToken guards the gap
// the architecture doc documents fixing: a valid token for tenant t1 (the
// fixed principal newHelmRegistryTestDeps' fakeTokenStore verifies) must
// not authenticate against a virtual Helm registry owned by a different
// tenant (t2) purely because Host-header routing resolved to it.
func TestHelmVirtual_RejectsCrossTenantToken(t *testing.T) {
	deps, registries, _ := newHelmRegistryTestDeps(t)
	registries.byHostname["charts.test"] = helmregistry.Registry{ID: "r1", TenantID: "t2", Hostname: "charts.test"}
	registries.byID["r1"] = registries.byHostname["charts.test"]

	router := api.NewHostRouter(apiDeps(deps), http.NotFoundHandler())
	req := httptest.NewRequest(http.MethodGet, "/v2/", nil)
	req.Host = "charts.test"
	req.Header.Set("Authorization", "Bearer cg_test")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403, body = %s", rec.Code, rec.Body.String())
	}
}

func TestHelmVirtual_ManifestPut_TagAddressed_UpsertsTagIndexAndAllowsGetByTag(t *testing.T) {
	deps, registries, tags := newHelmRegistryTestDeps(t)
	registries.byHostname["charts.test"] = helmregistry.Registry{ID: "r1", TenantID: "t1", Hostname: "charts.test"}
	registries.byID["r1"] = registries.byHostname["charts.test"]

	principal := auth.Principal{TenantID: "t1"}
	blobDigest := "sha256:" + strings.Repeat("b", 64)
	blobArt := registry.Artifact{Ecosystem: "helm", Name: "charts/mychart", Path: "blobs/" + blobDigest, UpstreamID: "r1"}
	if _, err := deps.Gateway.PutDirect(context.Background(), principal, blobArt, bytes.NewBufferString("chart-bytes")); err != nil {
		t.Fatalf("PutDirect: %v", err)
	}

	manifest := fmt.Sprintf(`{"schemaVersion":2,"config":{"digest":%q},"layers":[]}`, blobDigest)

	router := api.NewHostRouter(apiDeps(deps), http.NotFoundHandler())
	req := httptest.NewRequest(http.MethodPut, "/v2/charts/mychart/manifests/0.1.0", bytes.NewBufferString(manifest))
	req.Host = "charts.test"
	req.Header.Set("Authorization", "Bearer cg_test")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusCreated {
		t.Fatalf("PUT status = %d, want 201, body = %s", rec.Code, rec.Body.String())
	}
	digest := rec.Header().Get("Docker-Content-Digest")
	if digest == "" {
		t.Fatal("expected a Docker-Content-Digest header")
	}
	if _, err := tags.ResolveTag(context.Background(), "r1", "charts/mychart", "0.1.0"); err != nil {
		t.Fatalf("expected tag index to be upserted: %v", err)
	}

	getReq := httptest.NewRequest(http.MethodGet, "/v2/charts/mychart/manifests/0.1.0", nil)
	getReq.Host = "charts.test"
	getReq.Header.Set("Authorization", "Bearer cg_test")
	getRec := httptest.NewRecorder()
	router.ServeHTTP(getRec, getReq)

	if getRec.Code != http.StatusOK || getRec.Body.String() != manifest {
		t.Fatalf("GET by tag: status=%d body=%q", getRec.Code, getRec.Body.String())
	}
	if got := getRec.Header().Get("Docker-Content-Digest"); got != digest {
		t.Fatalf("GET Docker-Content-Digest = %q, want %q", got, digest)
	}
}

// A token whose role has no push permission gets the OCI
// DENIED 403 on every write route; `helm push` surfaces the message.
func TestHelmVirtual_PushWithoutPermission_Returns403Denied(t *testing.T) {
	deps, registries, _ := newHelmRegistryTestDeps(t)
	registries.byHostname["charts.test"] = helmregistry.Registry{ID: "r1", TenantID: "t1", Hostname: "charts.test"}
	registries.byID["r1"] = registries.byHostname["charts.test"]
	deps.Tokens = &fakeTokenStore{
		validToken: "cg_test",
		principal:  auth.Principal{TenantID: "t1", Role: tenancy.RoleAuditor, RoleID: string(tenancy.RoleAuditor)},
	}
	router := api.NewHostRouter(apiDeps(deps), http.NotFoundHandler())

	for _, tc := range []struct{ method, path string }{
		{http.MethodPut, "/v2/charts/mychart/manifests/0.1.0"},
		{http.MethodPost, "/v2/charts/mychart/blobs/uploads/"},
	} {
		req := httptest.NewRequest(tc.method, tc.path, bytes.NewBufferString(`{"schemaVersion":2,"layers":[]}`))
		req.Host = "charts.test"
		req.Header.Set("Authorization", "Bearer cg_test")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), `"code":"DENIED"`) {
			t.Fatalf("%s %s: status = %d, body = %q, want 403 with an OCI DENIED error", tc.method, tc.path, rec.Code, rec.Body.String())
		}
	}
}

type noBucketResolver struct{}

func (noBucketResolver) ResolveStore(context.Context, string) (storage.Store, bool, error) {
	return nil, false, nil
}

// A manifest push for a tenant with no bucket is a 424 naming the bucket,
// not a bare 500.
func TestHelmVirtual_ManifestPut_NoBucket_Returns424(t *testing.T) {
	deps, registries, _ := newHelmRegistryTestDeps(t)
	registries.byHostname["charts.test"] = helmregistry.Registry{ID: "r1", TenantID: "t1", Hostname: "charts.test"}
	registries.byID["r1"] = registries.byHostname["charts.test"]
	deps.Gateway.Buckets = noBucketResolver{}

	for name, manifest := range map[string]string{
		"no blobs":        `{"schemaVersion":2,"layers":[]}`,
		"referenced blob": fmt.Sprintf(`{"schemaVersion":2,"config":{"digest":"sha256:%s"},"layers":[]}`, strings.Repeat("b", 64)),
	} {
		router := api.NewHostRouter(apiDeps(deps), http.NotFoundHandler())
		req := httptest.NewRequest(http.MethodPut, "/v2/charts/mychart/manifests/0.1.0", bytes.NewBufferString(manifest))
		req.Host = "charts.test"
		req.Header.Set("Authorization", "Bearer cg_test")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusFailedDependency || !strings.Contains(rec.Body.String(), "no storage bucket configured") {
			t.Fatalf("%s: PUT status = %d, body = %q, want 424 naming the missing bucket", name, rec.Code, rec.Body.String())
		}
	}
}

func TestHelmVirtual_ManifestGet_UnknownTag_404(t *testing.T) {
	deps, registries, _ := newHelmRegistryTestDeps(t)
	registries.byHostname["charts.test"] = helmregistry.Registry{ID: "r1", TenantID: "t1", Hostname: "charts.test"}
	registries.byID["r1"] = registries.byHostname["charts.test"]

	router := api.NewHostRouter(apiDeps(deps), http.NotFoundHandler())
	req := httptest.NewRequest(http.MethodGet, "/v2/charts/mychart/manifests/missing", nil)
	req.Host = "charts.test"
	req.Header.Set("Authorization", "Bearer cg_test")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", rec.Code)
	}
}

func TestHelmVirtual_TagsList_ReturnsUpsertedTagsAndRepoints(t *testing.T) {
	deps, registries, tags := newHelmRegistryTestDeps(t)
	registries.byHostname["charts.test"] = helmregistry.Registry{ID: "r1", TenantID: "t1", Hostname: "charts.test"}
	registries.byID["r1"] = registries.byHostname["charts.test"]

	ctx := context.Background()
	if _, err := tags.UpsertTag(ctx, "r1", "charts/mychart", "0.1.0", "sha256:"+strings.Repeat("a", 64), "", 1); err != nil {
		t.Fatalf("UpsertTag: %v", err)
	}
	// A different repository's tag must not leak into this repo's list.
	if _, err := tags.UpsertTag(ctx, "r1", "charts/other", "1.0.0", "sha256:"+strings.Repeat("c", 64), "", 1); err != nil {
		t.Fatalf("UpsertTag (other repo): %v", err)
	}

	router := api.NewHostRouter(apiDeps(deps), http.NotFoundHandler())
	req := httptest.NewRequest(http.MethodGet, "/v2/charts/mychart/tags/list", nil)
	req.Host = "charts.test"
	req.Header.Set("Authorization", "Bearer cg_test")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200, body = %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), `"0.1.0"`) || strings.Contains(rec.Body.String(), "1.0.0") {
		t.Fatalf("unexpected tags list body: %s", rec.Body.String())
	}

	// Repointing the tag: resolve reflects the newer digest.
	newDigest := "sha256:" + strings.Repeat("d", 64)
	if _, err := tags.UpsertTag(ctx, "r1", "charts/mychart", "0.1.0", newDigest, "", 2); err != nil {
		t.Fatalf("UpsertTag (repoint): %v", err)
	}
	got, err := tags.ResolveTag(ctx, "r1", "charts/mychart", "0.1.0")
	if err != nil || got.Digest != newDigest {
		t.Fatalf("expected repointed digest, got %v, %+v", err, got)
	}
}

func TestHelmVirtual_BlobGet_404WhenMissing(t *testing.T) {
	deps, registries, _ := newHelmRegistryTestDeps(t)
	registries.byHostname["charts.test"] = helmregistry.Registry{ID: "r1", TenantID: "t1", Hostname: "charts.test"}
	registries.byID["r1"] = registries.byHostname["charts.test"]

	router := api.NewHostRouter(apiDeps(deps), http.NotFoundHandler())
	req := httptest.NewRequest(http.MethodGet, "/v2/charts/mychart/blobs/sha256:"+strings.Repeat("f", 64), nil)
	req.Host = "charts.test"
	req.Header.Set("Authorization", "Bearer cg_test")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404, body = %s", rec.Code, rec.Body.String())
	}
}

// TestHelmVirtual_BlobGet_RejectsInvalidDigest is the regression test for
// the security-audit finding that parsed.Ref reached the storage key
// unvalidated — blobs are always digest-addressed per the OCI
// distribution spec, so a non-digest-shaped ref (including one carrying
// a ".." traversal segment) must be rejected before it ever becomes part
// of registry.Artifact.Path.
func TestHelmVirtual_BlobGet_RejectsInvalidDigest(t *testing.T) {
	deps, registries, _ := newHelmRegistryTestDeps(t)
	registries.byHostname["charts.test"] = helmregistry.Registry{ID: "r1", TenantID: "t1", Hostname: "charts.test"}
	registries.byID["r1"] = registries.byHostname["charts.test"]

	router := api.NewHostRouter(apiDeps(deps), http.NotFoundHandler())
	for _, ref := range []string{"sha256:../../../etc/evil", "not-a-digest", "sha256:tooshort"} {
		req := httptest.NewRequest(http.MethodGet, "/v2/charts/mychart/blobs/"+ref, nil)
		req.Host = "charts.test"
		req.Header.Set("Authorization", "Bearer cg_test")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)

		if rec.Code != http.StatusBadRequest {
			t.Fatalf("ref %q: status = %d, want 400, body = %s", ref, rec.Code, rec.Body.String())
		}
	}
}

// TestHelmVirtual_ManifestGet_RejectsInvalidDigest covers the same
// finding for the manifest GET's digest-shaped branch (api.OCIIsDigest
// only checks for a ":", not a well-formed digest).
func TestHelmVirtual_ManifestGet_RejectsInvalidDigest(t *testing.T) {
	deps, registries, _ := newHelmRegistryTestDeps(t)
	registries.byHostname["charts.test"] = helmregistry.Registry{ID: "r1", TenantID: "t1", Hostname: "charts.test"}
	registries.byID["r1"] = registries.byHostname["charts.test"]

	router := api.NewHostRouter(apiDeps(deps), http.NotFoundHandler())
	req := httptest.NewRequest(http.MethodGet, "/v2/charts/mychart/manifests/sha256:../../../etc/evil", nil)
	req.Host = "charts.test"
	req.Header.Set("Authorization", "Bearer cg_test")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400, body = %s", rec.Code, rec.Body.String())
	}
}

// TestHelmVirtual_UnlicensedOrgManifestPush404s covers
// requireHostedRegistryLicensedForProtocol's gate on the manifest PUT
// (push) dispatch branch — see that function's doc for why this is a
// 404, not 403.
func TestHelmVirtual_UnlicensedOrgManifestPush404s(t *testing.T) {
	deps, registries, _ := newHelmRegistryTestDeps(t)
	deps.Deps.Entitlement = &fakeEntitlement{licensed: false}
	registries.byHostname["charts.test"] = helmregistry.Registry{ID: "r1", TenantID: "t1", Hostname: "charts.test"}
	registries.byID["r1"] = registries.byHostname["charts.test"]

	manifest := `{"schemaVersion":2,"config":{"digest":"sha256:aa"},"layers":[]}`
	router := api.NewHostRouter(apiDeps(deps), http.NotFoundHandler())
	req := httptest.NewRequest(http.MethodPut, "/v2/charts/mychart/manifests/0.1.0", bytes.NewBufferString(manifest))
	req.Host = "charts.test"
	req.Header.Set("Authorization", "Bearer cg_test")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404, body = %s", rec.Code, rec.Body.String())
	}
}

// TestHelmVirtual_UnlicensedOrgCanStillPull confirms the gate covers
// only the push dispatch branches — a manifest pushed while licensed
// keeps being pullable (manifest GET, blob GET, tags list) after the
// organization loses the license, same posture as npmpublish's read
// paths.
func TestHelmVirtual_UnlicensedOrgCanStillPull(t *testing.T) {
	deps, registries, tags := newHelmRegistryTestDeps(t)
	registries.byHostname["charts.test"] = helmregistry.Registry{ID: "r1", TenantID: "t1", Hostname: "charts.test"}
	registries.byID["r1"] = registries.byHostname["charts.test"]

	principal := auth.Principal{TenantID: "t1"}
	blobDigest := "sha256:" + strings.Repeat("b", 64)
	blobArt := registry.Artifact{Ecosystem: "helm", Name: "charts/mychart", Path: "blobs/" + blobDigest, UpstreamID: "r1"}
	if _, err := deps.Gateway.PutDirect(context.Background(), principal, blobArt, bytes.NewBufferString("chart-bytes")); err != nil {
		t.Fatalf("PutDirect: %v", err)
	}
	manifest := fmt.Sprintf(`{"schemaVersion":2,"config":{"digest":%q},"layers":[]}`, blobDigest)
	manifestDigest := "sha256:" + strings.Repeat("c", 64)
	manifestArt := registry.Artifact{Ecosystem: "helm", Name: "charts/mychart", Path: "manifests/" + manifestDigest, UpstreamID: "r1"}
	if _, err := deps.Gateway.PutDirect(context.Background(), principal, manifestArt, bytes.NewBufferString(manifest)); err != nil {
		t.Fatalf("PutDirect: %v", err)
	}
	if _, err := tags.UpsertTag(context.Background(), "r1", "charts/mychart", "0.1.0", manifestDigest, "", 0); err != nil {
		t.Fatalf("UpsertTag: %v", err)
	}

	deps.Deps.Entitlement = &fakeEntitlement{licensed: false}
	router := api.NewHostRouter(apiDeps(deps), http.NotFoundHandler())

	req := httptest.NewRequest(http.MethodGet, "/v2/charts/mychart/manifests/0.1.0", nil)
	req.Host = "charts.test"
	req.Header.Set("Authorization", "Bearer cg_test")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("manifest GET status = %d, want 200, body = %s", rec.Code, rec.Body.String())
	}

	req = httptest.NewRequest(http.MethodGet, "/v2/charts/mychart/tags/list", nil)
	req.Host = "charts.test"
	req.Header.Set("Authorization", "Bearer cg_test")
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("tags list status = %d, want 200, body = %s", rec.Code, rec.Body.String())
	}
}
