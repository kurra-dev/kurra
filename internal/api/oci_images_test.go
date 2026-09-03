package api

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/ociimage"
	"github.com/kurra-dev/kurra/internal/tenancy"
	"github.com/kurra-dev/kurra/internal/upstream"
)

// ociImageTagCall/ociImageManifestCall record one fakeOCIImageStore write,
// for tests asserting recordOCITag/recordOCIManifest called it with the
// right arguments.
type ociImageTagCall struct {
	tenantID, upstreamID, ecosystem, name, tag, digest, mediaType string
}

type ociImageManifestCall struct {
	tenantID, upstreamID, ecosystem, name, digest string
	entries                                       []ociimage.ManifestEntry
}

// fakeOCIImageStore is an in-memory ociimage.Store — canned ListTags/
// GetManifest results for handler tests, and call-recording for
// RecordTag/RecordManifest so oci.go's recording hooks can be asserted
// on directly.
type fakeOCIImageStore struct {
	tags           []ociimage.Tag
	listTagsErr    error
	entries        []ociimage.ManifestEntry
	getManifestErr error

	tagCalls          []ociImageTagCall
	recordTagErr      error
	manifestCalls     []ociImageManifestCall
	recordManifestErr error
}

func (f *fakeOCIImageStore) RecordTag(ctx context.Context, tenantID, upstreamID, ecosystem, name, tag, digest, mediaType string) error {
	f.tagCalls = append(f.tagCalls, ociImageTagCall{tenantID, upstreamID, ecosystem, name, tag, digest, mediaType})
	return f.recordTagErr
}

func (f *fakeOCIImageStore) RecordManifest(ctx context.Context, tenantID, upstreamID, ecosystem, name, digest string, entries []ociimage.ManifestEntry) error {
	f.manifestCalls = append(f.manifestCalls, ociImageManifestCall{tenantID, upstreamID, ecosystem, name, digest, entries})
	return f.recordManifestErr
}

func (f *fakeOCIImageStore) ListTags(ctx context.Context, tenantID, ecosystem, name string) ([]ociimage.Tag, error) {
	return f.tags, f.listTagsErr
}

func (f *fakeOCIImageStore) GetManifest(ctx context.Context, tenantID, ecosystem, name, digest string) ([]ociimage.ManifestEntry, error) {
	return f.entries, f.getManifestErr
}

var _ ociimage.Store = (*fakeOCIImageStore)(nil)

func TestListOCITagsHandler(t *testing.T) {
	t.Run("returns the data envelope from a real list", func(t *testing.T) {
		store := &fakeOCIImageStore{tags: []ociimage.Tag{
			{Tag: "latest", ManifestDigest: "sha256:aaaa", MediaType: "application/vnd.oci.image.manifest.v1+json"},
		}}
		deps := Deps{OCIImages: store}

		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/tenants/t1/oci-images/tags?ecosystem=docker&name=library/alpine", nil)
		c.Params = gin.Params{{Key: "tenant_id", Value: "t1"}}
		c.Set(principalContextKey, auth.Principal{TenantID: "t1", Role: tenancy.RoleReadOnly})

		listOCITagsHandler(deps)(c)

		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body: %s)", rec.Code, rec.Body.String())
		}
		var body struct {
			Data []ociTagSummary `json:"data"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("unmarshal response: %v", err)
		}
		if len(body.Data) != 1 || body.Data[0].Tag != "latest" || body.Data[0].ManifestDigest != "sha256:aaaa" {
			t.Fatalf("unexpected data: %+v", body.Data)
		}
	})

	t.Run("400s when ecosystem or name is missing", func(t *testing.T) {
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/tenants/t1/oci-images/tags?ecosystem=docker", nil)
		c.Params = gin.Params{{Key: "tenant_id", Value: "t1"}}
		c.Set(principalContextKey, auth.Principal{TenantID: "t1", Role: tenancy.RoleReadOnly})

		listOCITagsHandler(Deps{})(c)

		if rec.Code != http.StatusBadRequest {
			t.Fatalf("status = %d, want 400 (body: %s)", rec.Code, rec.Body.String())
		}
	})

	t.Run("degrades to an empty list when OCIImages is unconfigured", func(t *testing.T) {
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/tenants/t1/oci-images/tags?ecosystem=docker&name=library/alpine", nil)
		c.Params = gin.Params{{Key: "tenant_id", Value: "t1"}}
		c.Set(principalContextKey, auth.Principal{TenantID: "t1", Role: tenancy.RoleReadOnly})

		listOCITagsHandler(Deps{})(c)

		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body: %s)", rec.Code, rec.Body.String())
		}
		var body struct {
			Data []ociTagSummary `json:"data"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("unmarshal response: %v", err)
		}
		if len(body.Data) != 0 {
			t.Fatalf("expected an empty list, got %+v", body.Data)
		}
	})

	t.Run("rejects a different tenant's admin token", func(t *testing.T) {
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/tenants/t1/oci-images/tags?ecosystem=docker&name=library/alpine", nil)
		c.Params = gin.Params{{Key: "tenant_id", Value: "t1"}}
		c.Set(principalContextKey, auth.Principal{TenantID: "other-tenant", Role: tenancy.RoleReadOnly})

		listOCITagsHandler(Deps{OCIImages: &fakeOCIImageStore{}})(c)

		if rec.Code != http.StatusForbidden {
			t.Fatalf("status = %d, want 403 (body: %s)", rec.Code, rec.Body.String())
		}
	})
}

func TestGetOCIManifestHandler(t *testing.T) {
	t.Run("returns the data envelope from a real manifest", func(t *testing.T) {
		store := &fakeOCIImageStore{entries: []ociimage.ManifestEntry{
			{Role: ociimage.RoleConfig, Position: 0, Digest: "sha256:cfg", SizeBytes: 100},
			{Role: ociimage.RoleLayer, Position: 0, Digest: "sha256:layer1", SizeBytes: 200},
		}}
		deps := Deps{OCIImages: store}

		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/tenants/t1/oci-images/manifest?ecosystem=docker&name=library/alpine&digest=sha256:aaaa", nil)
		c.Params = gin.Params{{Key: "tenant_id", Value: "t1"}}
		c.Set(principalContextKey, auth.Principal{TenantID: "t1", Role: tenancy.RoleReadOnly})

		getOCIManifestHandler(deps)(c)

		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body: %s)", rec.Code, rec.Body.String())
		}
		var body struct {
			Data []ociManifestEntrySummary `json:"data"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("unmarshal response: %v", err)
		}
		if len(body.Data) != 2 || body.Data[0].Role != "config" || body.Data[1].Digest != "sha256:layer1" {
			t.Fatalf("unexpected data: %+v", body.Data)
		}
	})

	t.Run("400s when ecosystem/name/digest is missing", func(t *testing.T) {
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/tenants/t1/oci-images/manifest?ecosystem=docker&name=library/alpine", nil)
		c.Params = gin.Params{{Key: "tenant_id", Value: "t1"}}
		c.Set(principalContextKey, auth.Principal{TenantID: "t1", Role: tenancy.RoleReadOnly})

		getOCIManifestHandler(Deps{})(c)

		if rec.Code != http.StatusBadRequest {
			t.Fatalf("status = %d, want 400 (body: %s)", rec.Code, rec.Body.String())
		}
	})

	t.Run("degrades to an empty list when OCIImages is unconfigured", func(t *testing.T) {
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/tenants/t1/oci-images/manifest?ecosystem=docker&name=library/alpine&digest=sha256:aaaa", nil)
		c.Params = gin.Params{{Key: "tenant_id", Value: "t1"}}
		c.Set(principalContextKey, auth.Principal{TenantID: "t1", Role: tenancy.RoleReadOnly})

		getOCIManifestHandler(Deps{})(c)

		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body: %s)", rec.Code, rec.Body.String())
		}
	})
}

// --- recording hooks: internal/api/oci.go's three manifest touch points ---

// ociManifestBodyWithLayers is a realistic single-platform manifest —
// one config blob, two layers — shared by the recording tests below.
const ociManifestBodyWithLayers = `{"schemaVersion":2,"mediaType":"application/vnd.oci.image.manifest.v1+json",` +
	`"config":{"mediaType":"application/vnd.oci.image.config.v1+json","digest":"sha256:cfg","size":100},` +
	`"layers":[` +
	`{"mediaType":"application/vnd.oci.image.layer.v1.tar+gzip","digest":"sha256:layer1","size":200},` +
	`{"mediaType":"application/vnd.oci.image.layer.v1.tar+gzip","digest":"sha256:layer2","size":300}]}`

// TestOCIProxyGetAuthenticated_RecordsTagAndManifestStructure guards the
// fix this whole feature is for: a tag-addressed pull is the only place
// a tag ever resolves to a digest (see recordOCITag's doc) — before this,
// nothing recorded that resolution at all.
func TestOCIProxyGetAuthenticated_RecordsTagAndManifestStructure(t *testing.T) {
	deps, upstreams, _ := newOCITestDeps(t)
	images := &fakeOCIImageStore{}
	deps.OCIImages = images
	adapter := &fakeOCIAdapter{ecosystem: "docker", body: ociManifestBodyWithLayers}
	stubOCIAdapterFactory(t, adapter)
	upstreams.byHostname["mirror.test"] = upstream.Upstream{ID: "u1", TenantID: "t1", Ecosystem: "docker", UpstreamHost: "registry-1.docker.io"}

	router := NewHostRouter(deps, http.NotFoundHandler())
	req := httptest.NewRequest(http.MethodGet, "/v2/library/alpine/manifests/latest", nil)
	req.Host = "mirror.test"
	req.Header.Set("Authorization", "Bearer cg_test")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}

	if len(images.tagCalls) != 1 {
		t.Fatalf("RecordTag calls = %d, want 1 (calls: %+v)", len(images.tagCalls), images.tagCalls)
	}
	// No Docker-Content-Digest header on this fake response — the digest
	// has to be computed from the body itself, same as a client would.
	sum := sha256.Sum256([]byte(ociManifestBodyWithLayers))
	wantDigest := "sha256:" + hex.EncodeToString(sum[:])
	call := images.tagCalls[0]
	if call.tenantID != "t1" || call.upstreamID != "u1" || call.ecosystem != "docker" ||
		call.name != "library/alpine" || call.tag != "latest" || call.digest != wantDigest {
		t.Fatalf("unexpected RecordTag call: %+v (want digest %s)", call, wantDigest)
	}

	if len(images.manifestCalls) != 1 {
		t.Fatalf("RecordManifest calls = %d, want 1 (calls: %+v)", len(images.manifestCalls), images.manifestCalls)
	}
	entries := images.manifestCalls[0].entries
	if len(entries) != 3 {
		t.Fatalf("recorded entries = %+v, want 1 config + 2 layers", entries)
	}
	if entries[0].Role != ociimage.RoleConfig || entries[0].Digest != "sha256:cfg" {
		t.Fatalf("entries[0] = %+v, want the config descriptor", entries[0])
	}
	if entries[1].Role != ociimage.RoleLayer || entries[1].Digest != "sha256:layer1" || entries[1].SizeBytes != 200 {
		t.Fatalf("entries[1] = %+v", entries[1])
	}
}

// TestOCIProxyGetAuthenticated_TagsListDoesNotRecord guards the branch
// guard in ociProxyGetAuthenticated's recording hook: tags/list shares
// this same live-proxy function but has no digest to record against.
func TestOCIProxyGetAuthenticated_TagsListDoesNotRecord(t *testing.T) {
	deps, upstreams, _ := newOCITestDeps(t)
	images := &fakeOCIImageStore{}
	deps.OCIImages = images
	adapter := &fakeOCIAdapter{ecosystem: "docker", body: `{"name":"library/alpine","tags":["latest"]}`}
	stubOCIAdapterFactory(t, adapter)
	upstreams.byHostname["mirror.test"] = upstream.Upstream{ID: "u1", TenantID: "t1", Ecosystem: "docker", UpstreamHost: "registry-1.docker.io"}

	router := NewHostRouter(deps, http.NotFoundHandler())
	req := httptest.NewRequest(http.MethodGet, "/v2/library/alpine/tags/list", nil)
	req.Host = "mirror.test"
	req.Header.Set("Authorization", "Bearer cg_test")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	if len(images.tagCalls) != 0 || len(images.manifestCalls) != 0 {
		t.Fatalf("expected no recording on tags/list, got tagCalls=%+v manifestCalls=%+v", images.tagCalls, images.manifestCalls)
	}
}

// TestOCIManifestGetHandler_RecordsManifestStructure covers the
// digest-addressed cached path — parsed.Ref is already the digest, so
// only RecordManifest fires, never RecordTag.
func TestOCIManifestGetHandler_RecordsManifestStructure(t *testing.T) {
	deps, upstreams, _ := newOCITestDeps(t)
	images := &fakeOCIImageStore{}
	deps.OCIImages = images
	adapter := &fakeOCIAdapter{ecosystem: "docker", body: ociManifestBodyWithLayers}
	stubOCIAdapterFactory(t, adapter)
	upstreams.byHostname["mirror.test"] = upstream.Upstream{ID: "u1", TenantID: "t1", Ecosystem: "docker", UpstreamHost: "registry-1.docker.io"}

	router := NewHostRouter(deps, http.NotFoundHandler())
	req := httptest.NewRequest(http.MethodGet, "/v2/library/alpine/manifests/sha256:bbbb", nil)
	req.Host = "mirror.test"
	req.Header.Set("Authorization", "Bearer cg_test")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	if len(images.tagCalls) != 0 {
		t.Fatalf("expected no RecordTag call for a digest-addressed pull, got %+v", images.tagCalls)
	}
	if len(images.manifestCalls) != 1 || images.manifestCalls[0].digest != "sha256:bbbb" {
		t.Fatalf("unexpected RecordManifest calls: %+v", images.manifestCalls)
	}
}
