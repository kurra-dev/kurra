package api

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/catalog"
	"github.com/kurra-dev/kurra/internal/ociimage"
	"github.com/kurra-dev/kurra/internal/storage/memstore"
	"github.com/kurra-dev/kurra/internal/storage/storagetest"
	"github.com/kurra-dev/kurra/internal/tenancy"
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

type ociImageHistoryCall struct {
	tenantID, upstreamID, ecosystem, name, configDigest string
	entries                                             []ociimage.HistoryEntry
}

type ociChartMetadataCall struct {
	tenantID, upstreamID, ecosystem, name, configDigest string
	meta                                                ociimage.ChartMetadata
}

// fakeOCIImageStore is an in-memory ociimage.Store — canned ListTags/
// GetManifest/GetImageHistory results for handler tests, canned
// ConfigDigestSize results for oci_image_history.go's extraction hook,
// and call-recording for RecordTag/RecordManifest/RecordImageHistory so
// oci.go's recording hooks can be asserted on directly.
type fakeOCIImageStore struct {
	tags            []ociimage.Tag
	listTagsErr     error
	entries         []ociimage.ManifestEntry
	entriesByDigest map[string][]ociimage.ManifestEntry // when set, GetManifest answers from it instead of entries
	getManifestErr  error
	history         []ociimage.HistoryEntry
	getHistoryErr   error
	chartMetadata   ociimage.ChartMetadata
	chartMetaFound  bool
	getChartMetaErr error

	tagCalls           []ociImageTagCall
	recordTagErr       error
	manifestCalls      []ociImageManifestCall
	recordManifestErr  error
	historyCalls       []ociImageHistoryCall
	recordHistoryErr   error
	chartMetaCalls     []ociChartMetadataCall
	recordChartMetaErr error

	configSizeBytes     int64
	configSizeMediaType string
	configSizeOK        bool
	configSizeErr       error

	// resolveEcosystemOK false (the zero value) makes ResolveEcosystem
	// behave as "never seen this digest" — the caller's own ecosystem
	// passes through unchanged, matching every test below that doesn't
	// care about ecosystem resolution.
	resolveEcosystem    string
	resolveEcosystemOK  bool
	resolveEcosystemErr error
}

func (f *fakeOCIImageStore) RecordTag(ctx context.Context, tenantID, upstreamID, ecosystem, name, tag, digest, mediaType string) error {
	f.tagCalls = append(f.tagCalls, ociImageTagCall{tenantID, upstreamID, ecosystem, name, tag, digest, mediaType})
	return f.recordTagErr
}

func (f *fakeOCIImageStore) RecordManifest(ctx context.Context, tenantID, upstreamID, ecosystem, name, digest string, entries []ociimage.ManifestEntry) error {
	f.manifestCalls = append(f.manifestCalls, ociImageManifestCall{tenantID, upstreamID, ecosystem, name, digest, entries})
	return f.recordManifestErr
}

func (f *fakeOCIImageStore) ListTags(ctx context.Context, tenantID, ecosystem, name string, filter ociimage.TagListFilter) (ociimage.TagPage, error) {
	return ociimage.TagPage{Records: f.tags}, f.listTagsErr
}

func (f *fakeOCIImageStore) GetManifest(ctx context.Context, tenantID, ecosystem, name, digest string) ([]ociimage.ManifestEntry, error) {
	if f.entriesByDigest != nil {
		return f.entriesByDigest[digest], f.getManifestErr
	}
	return f.entries, f.getManifestErr
}

func (f *fakeOCIImageStore) RecordImageHistory(ctx context.Context, tenantID, upstreamID, ecosystem, name, configDigest string, entries []ociimage.HistoryEntry) error {
	f.historyCalls = append(f.historyCalls, ociImageHistoryCall{tenantID, upstreamID, ecosystem, name, configDigest, entries})
	return f.recordHistoryErr
}

func (f *fakeOCIImageStore) ConfigDigestSize(ctx context.Context, tenantID, upstreamID, ecosystem, name, digest string) (int64, string, bool, error) {
	return f.configSizeBytes, f.configSizeMediaType, f.configSizeOK, f.configSizeErr
}

func (f *fakeOCIImageStore) GetImageHistory(ctx context.Context, tenantID, ecosystem, name, configDigest string) ([]ociimage.HistoryEntry, error) {
	return f.history, f.getHistoryErr
}

func (f *fakeOCIImageStore) RecordChartMetadata(ctx context.Context, tenantID, upstreamID, ecosystem, name, configDigest string, meta ociimage.ChartMetadata) error {
	f.chartMetaCalls = append(f.chartMetaCalls, ociChartMetadataCall{tenantID, upstreamID, ecosystem, name, configDigest, meta})
	return f.recordChartMetaErr
}

func (f *fakeOCIImageStore) GetChartMetadata(ctx context.Context, tenantID, ecosystem, name, configDigest string) (ociimage.ChartMetadata, bool, error) {
	return f.chartMetadata, f.chartMetaFound, f.getChartMetaErr
}

func (f *fakeOCIImageStore) ResolveEcosystem(ctx context.Context, tenantID, upstreamID, ecosystem, name, digest string) (string, bool, error) {
	if f.resolveEcosystemErr != nil {
		return "", false, f.resolveEcosystemErr
	}
	if !f.resolveEcosystemOK {
		return "", false, nil
	}
	return f.resolveEcosystem, true, nil
}

var _ ociimage.Store = (*fakeOCIImageStore)(nil)

func TestListOCITagsHandler(t *testing.T) {
	t.Run("returns the data envelope from a real list", func(t *testing.T) {
		store := &fakeOCIImageStore{tags: []ociimage.Tag{
			{Tag: "latest", ManifestDigest: "sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", MediaType: "application/vnd.oci.image.manifest.v1+json"},
		}}
		deps := Deps{OCIImages: store}

		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/tenants/t1/oci-images/tags?ecosystem=docker&name=library/alpine", nil)
		c.Params = gin.Params{{Key: "tenant_id", Value: "t1"}}
		c.Set(principalContextKey, auth.Principal{TenantID: "t1", Role: tenancy.RoleReader})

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
		if len(body.Data) != 1 || body.Data[0].Tag != "latest" || body.Data[0].ManifestDigest != "sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa" {
			t.Fatalf("unexpected data: %+v", body.Data)
		}
	})

	t.Run("400s when ecosystem or name is missing", func(t *testing.T) {
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/tenants/t1/oci-images/tags?ecosystem=docker", nil)
		c.Params = gin.Params{{Key: "tenant_id", Value: "t1"}}
		c.Set(principalContextKey, auth.Principal{TenantID: "t1", Role: tenancy.RoleReader})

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
		c.Set(principalContextKey, auth.Principal{TenantID: "t1", Role: tenancy.RoleReader})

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
		c.Set(principalContextKey, auth.Principal{TenantID: "other-tenant", Role: tenancy.RoleReader})

		listOCITagsHandler(Deps{OCIImages: &fakeOCIImageStore{}})(c)

		if rec.Code != http.StatusForbidden {
			t.Fatalf("status = %d, want 403 (body: %s)", rec.Code, rec.Body.String())
		}
	})
}

func TestGetOCIManifestHandler(t *testing.T) {
	t.Run("returns the data envelope from a real manifest", func(t *testing.T) {
		store := &fakeOCIImageStore{entries: []ociimage.ManifestEntry{
			{Role: ociimage.RoleConfig, Position: 0, Digest: "sha256:cf90000000000000000000000000000000000000000000000000000000000000", SizeBytes: 100},
			{Role: ociimage.RoleLayer, Position: 0, Digest: "sha256:1a1e400100000000000000000000000000000000000000000000000000000000", SizeBytes: 200},
		}}
		deps := Deps{OCIImages: store}

		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/tenants/t1/oci-images/manifest?ecosystem=docker&name=library/alpine&digest=sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", nil)
		c.Params = gin.Params{{Key: "tenant_id", Value: "t1"}}
		c.Set(principalContextKey, auth.Principal{TenantID: "t1", Role: tenancy.RoleReader})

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
		if len(body.Data) != 2 || body.Data[0].Role != "config" || body.Data[1].Digest != "sha256:1a1e400100000000000000000000000000000000000000000000000000000000" {
			t.Fatalf("unexpected data: %+v", body.Data)
		}
	})

	t.Run("sizes the index children kurra has recorded", func(t *testing.T) {
		const (
			index    = "sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
			pulled   = "sha256:bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
			unpulled = "sha256:cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc"
		)
		store := &fakeOCIImageStore{entriesByDigest: map[string][]ociimage.ManifestEntry{
			index: {
				{Role: ociimage.RoleManifest, Position: 0, Digest: pulled, SizeBytes: 1000, Platform: "linux/arm64"},
				{Role: ociimage.RoleManifest, Position: 1, Digest: unpulled, SizeBytes: 1000, Platform: "linux/amd64"},
			},
			pulled: {
				{Role: ociimage.RoleConfig, Digest: "sha256:cf90000000000000000000000000000000000000000000000000000000000000", SizeBytes: 100},
				{Role: ociimage.RoleLayer, Position: 0, Digest: "sha256:1a1e400100000000000000000000000000000000000000000000000000000000", SizeBytes: 200},
				{Role: ociimage.RoleLayer, Position: 1, Digest: "sha256:1a1e400200000000000000000000000000000000000000000000000000000000", SizeBytes: 300},
			},
		}}

		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/tenants/t1/oci-images/manifest?ecosystem=docker&name=library/nginx&digest="+index, nil)
		c.Params = gin.Params{{Key: "tenant_id", Value: "t1"}}
		c.Set(principalContextKey, auth.Principal{TenantID: "t1", Role: tenancy.RoleReader})

		getOCIManifestHandler(Deps{OCIImages: store})(c)

		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body: %s)", rec.Code, rec.Body.String())
		}
		var body struct {
			Data []ociManifestEntrySummary `json:"data"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("unmarshal response: %v", err)
		}
		if len(body.Data) != 2 {
			t.Fatalf("unexpected data: %+v", body.Data)
		}
		if got := body.Data[0].ImageSizeBytes; got == nil || *got != 600 {
			t.Errorf("pulled child image size = %v, want 600", got)
		}
		if got := body.Data[1].ImageSizeBytes; got != nil {
			t.Errorf("unpulled child image size = %d, want absent", *got)
		}
	})

	t.Run("400s when ecosystem/name/digest is missing", func(t *testing.T) {
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/tenants/t1/oci-images/manifest?ecosystem=docker&name=library/alpine", nil)
		c.Params = gin.Params{{Key: "tenant_id", Value: "t1"}}
		c.Set(principalContextKey, auth.Principal{TenantID: "t1", Role: tenancy.RoleReader})

		getOCIManifestHandler(Deps{})(c)

		if rec.Code != http.StatusBadRequest {
			t.Fatalf("status = %d, want 400 (body: %s)", rec.Code, rec.Body.String())
		}
	})

	t.Run("degrades to an empty list when OCIImages is unconfigured", func(t *testing.T) {
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/tenants/t1/oci-images/manifest?ecosystem=docker&name=library/alpine&digest=sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", nil)
		c.Params = gin.Params{{Key: "tenant_id", Value: "t1"}}
		c.Set(principalContextKey, auth.Principal{TenantID: "t1", Role: tenancy.RoleReader})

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
	`"config":{"mediaType":"application/vnd.oci.image.config.v1+json","digest":"sha256:cf90000000000000000000000000000000000000000000000000000000000000","size":100},` +
	`"layers":[` +
	`{"mediaType":"application/vnd.oci.image.layer.v1.tar+gzip","digest":"sha256:1a1e400100000000000000000000000000000000000000000000000000000000","size":200},` +
	`{"mediaType":"application/vnd.oci.image.layer.v1.tar+gzip","digest":"sha256:1a1e400200000000000000000000000000000000000000000000000000000000","size":300}]}`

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
	upstreams.byHostname["mirror.test"] = ociTestUpstream{ID: "u1", TenantID: "t1", Ecosystem: "docker", UpstreamHost: "registry-1.docker.io"}

	router := ociTestHostRouter(deps, upstreams)
	req := httptest.NewRequest(http.MethodGet, "/v2/library/alpine/manifests/latest", nil)
	req.Host = "mirror.test"
	req.Header.Set("Authorization", "Bearer kurra_test")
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
	if entries[0].Role != ociimage.RoleConfig || entries[0].Digest != "sha256:cf90000000000000000000000000000000000000000000000000000000000000" {
		t.Fatalf("entries[0] = %+v, want the config descriptor", entries[0])
	}
	if entries[1].Role != ociimage.RoleLayer || entries[1].Digest != "sha256:1a1e400100000000000000000000000000000000000000000000000000000000" || entries[1].SizeBytes != 200 {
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
	upstreams.byHostname["mirror.test"] = ociTestUpstream{ID: "u1", TenantID: "t1", Ecosystem: "docker", UpstreamHost: "registry-1.docker.io"}

	router := ociTestHostRouter(deps, upstreams)
	req := httptest.NewRequest(http.MethodGet, "/v2/library/alpine/tags/list", nil)
	req.Host = "mirror.test"
	req.Header.Set("Authorization", "Bearer kurra_test")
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
	upstreams.byHostname["mirror.test"] = ociTestUpstream{ID: "u1", TenantID: "t1", Ecosystem: "docker", UpstreamHost: "registry-1.docker.io"}

	router := ociTestHostRouter(deps, upstreams)
	manifestDigest := ociDigestOf(ociManifestBodyWithLayers)
	req := httptest.NewRequest(http.MethodGet, "/v2/library/alpine/manifests/"+manifestDigest, nil)
	req.Host = "mirror.test"
	req.Header.Set("Authorization", "Bearer kurra_test")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	if len(images.tagCalls) != 0 {
		t.Fatalf("expected no RecordTag call for a digest-addressed pull, got %+v", images.tagCalls)
	}
	if len(images.manifestCalls) != 1 || images.manifestCalls[0].digest != manifestDigest {
		t.Fatalf("unexpected RecordManifest calls: %+v", images.manifestCalls)
	}
}

// --- getOCIImageHistoryHandler ----------------------------------------------

func TestGetOCIImageHistoryHandler(t *testing.T) {
	// A config this tenant cached without its history being recorded, holding body.
	cachedConfig := func(t *testing.T, body string) (Deps, *fakeOCIImageStore, string) {
		t.Helper()
		cfgDigest := ociDigestOf(ociImageConfigBodyWithHistory)
		store := &fakeOCIImageStore{
			configSizeBytes:     int64(len(body)),
			configSizeMediaType: "application/vnd.oci.image.config.v1+json",
			configSizeOK:        true,
		}
		blobs := memstore.New()
		if _, err := blobs.Put(context.Background(), "t1/docker/cfg", strings.NewReader(body)); err != nil {
			t.Fatal(err)
		}
		deps := Deps{
			OCIImages: store,
			Gateway:   cache.New(storagetest.Shared{Store: blobs}),
			Catalog: &fakeCatalogReader{records: map[string]catalog.Record{
				"docker/library/alpine//blobs/" + cfgDigest: {StorageKey: "t1/docker/cfg", UpstreamID: "u1"},
			}},
		}
		return deps, store, cfgDigest
	}
	getHistory := func(deps Deps, cfgDigest string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/tenants/t1/oci-images/history?ecosystem=docker&name=library/alpine&config_digest="+cfgDigest, nil)
		c.Params = gin.Params{{Key: "tenant_id", Value: "t1"}}
		c.Set(principalContextKey, auth.Principal{TenantID: "t1", Role: tenancy.RoleReader})
		getOCIImageHistoryHandler(deps)(c)
		return rec
	}

	t.Run("reads and records the history of a config cached without it", func(t *testing.T) {
		deps, store, cfgDigest := cachedConfig(t, ociImageConfigBodyWithHistory)
		rec := getHistory(deps, cfgDigest)

		var body struct {
			Data []ociImageHistoryEntrySummary `json:"data"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("unmarshal response: %v", err)
		}
		if rec.Code != http.StatusOK || len(body.Data) != 2 || !body.Data[1].EmptyLayer {
			t.Fatalf("status = %d, data = %+v", rec.Code, body.Data)
		}
		if len(store.historyCalls) != 1 || store.historyCalls[0].upstreamID != "u1" || store.historyCalls[0].configDigest != cfgDigest {
			t.Fatalf("RecordImageHistory calls = %+v", store.historyCalls)
		}
	})

	t.Run("leaves the history empty when the cached config is not the digest's bytes", func(t *testing.T) {
		deps, store, cfgDigest := cachedConfig(t, strings.Replace(ociImageConfigBodyWithHistory, "abc", "xyz", 1))
		rec := getHistory(deps, cfgDigest)

		if rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != `{"data":[]}` || len(store.historyCalls) != 0 {
			t.Fatalf("status = %d, body = %s, calls = %+v", rec.Code, rec.Body.String(), store.historyCalls)
		}
	})

	t.Run("returns the data envelope from a real history", func(t *testing.T) {
		store := &fakeOCIImageStore{history: []ociimage.HistoryEntry{
			{Position: 0, CreatedBy: "/bin/sh -c #(nop) ADD file:abc in / "},
			{Position: 1, CreatedBy: `/bin/sh -c #(nop)  CMD ["/bin/sh"]`, EmptyLayer: true},
		}}
		deps := Deps{OCIImages: store}

		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/tenants/t1/oci-images/history?ecosystem=docker&name=library/alpine&config_digest=sha256:cf90000000000000000000000000000000000000000000000000000000000000", nil)
		c.Params = gin.Params{{Key: "tenant_id", Value: "t1"}}
		c.Set(principalContextKey, auth.Principal{TenantID: "t1", Role: tenancy.RoleReader})

		getOCIImageHistoryHandler(deps)(c)

		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body: %s)", rec.Code, rec.Body.String())
		}
		var body struct {
			Data []ociImageHistoryEntrySummary `json:"data"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("unmarshal response: %v", err)
		}
		if len(body.Data) != 2 || body.Data[1].CreatedBy == "" || !body.Data[1].EmptyLayer {
			t.Fatalf("unexpected data: %+v", body.Data)
		}
	})

	t.Run("400s when ecosystem/name/config_digest is missing", func(t *testing.T) {
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/tenants/t1/oci-images/history?ecosystem=docker&name=library/alpine", nil)
		c.Params = gin.Params{{Key: "tenant_id", Value: "t1"}}
		c.Set(principalContextKey, auth.Principal{TenantID: "t1", Role: tenancy.RoleReader})

		getOCIImageHistoryHandler(Deps{})(c)

		if rec.Code != http.StatusBadRequest {
			t.Fatalf("status = %d, want 400 (body: %s)", rec.Code, rec.Body.String())
		}
	})

	t.Run("degrades to an empty list when OCIImages is unconfigured", func(t *testing.T) {
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/tenants/t1/oci-images/history?ecosystem=docker&name=library/alpine&config_digest=sha256:cf90000000000000000000000000000000000000000000000000000000000000", nil)
		c.Params = gin.Params{{Key: "tenant_id", Value: "t1"}}
		c.Set(principalContextKey, auth.Principal{TenantID: "t1", Role: tenancy.RoleReader})

		getOCIImageHistoryHandler(Deps{})(c)

		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body: %s)", rec.Code, rec.Body.String())
		}
	})
}

// --- ociBlobGetHandler: image config history extraction ---------------------

// ociImageConfigBodyWithHistory is a minimal, realistic image config blob —
// two history entries, one ("CMD") producing no layer — shared by the tests
// below.
const ociImageConfigBodyWithHistory = `{"created":"2024-01-01T00:00:00Z","history":[` +
	`{"created":"2024-01-01T00:00:00Z","created_by":"/bin/sh -c #(nop) ADD file:abc in / "},` +
	`{"created":"2024-01-01T00:00:01Z","created_by":"/bin/sh -c #(nop)  CMD [\"/bin/sh\"]","empty_layer":true}]}`

// TestOCIBlobGetHandler_ExtractsImageHistoryOnFirstConfigDownload guards the
// actual feature: the first time kurra downloads a blob it already knows
// (via an earlier RecordManifest) is a manifest's config, it transparently
// extracts and records that config's build history, and still serves the
// exact same bytes to the client. A second, cached pull of the same blob
// must not re-extract.
func TestOCIBlobGetHandler_ExtractsImageHistoryOnFirstConfigDownload(t *testing.T) {
	deps, upstreams, usageStore := newOCITestDeps(t)
	images := &fakeOCIImageStore{
		configSizeBytes:     int64(len(ociImageConfigBodyWithHistory)),
		configSizeMediaType: "application/vnd.oci.image.config.v1+json",
		configSizeOK:        true,
	}
	deps.OCIImages = images
	adapter := &fakeOCIAdapter{ecosystem: "docker", body: ociImageConfigBodyWithHistory}
	stubOCIAdapterFactory(t, adapter)
	upstreams.byHostname["mirror.test"] = ociTestUpstream{ID: "u1", TenantID: "t1", Ecosystem: "docker", UpstreamHost: "registry-1.docker.io"}

	router := ociTestHostRouter(deps, upstreams)
	cfgDigest := ociDigestOf(ociImageConfigBodyWithHistory)
	req := httptest.NewRequest(http.MethodGet, "/v2/library/alpine/blobs/"+cfgDigest, nil)
	req.Host = "mirror.test"
	req.Header.Set("Authorization", "Bearer kurra_test")

	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || rec.Body.String() != ociImageConfigBodyWithHistory {
		t.Fatalf("first request: status=%d body=%q", rec.Code, rec.Body.String())
	}
	if len(images.historyCalls) != 1 {
		t.Fatalf("RecordImageHistory calls = %d, want 1 (calls: %+v)", len(images.historyCalls), images.historyCalls)
	}
	call := images.historyCalls[0]
	if call.tenantID != "t1" || call.upstreamID != "u1" || call.ecosystem != "docker" ||
		call.name != "library/alpine" || call.configDigest != cfgDigest {
		t.Fatalf("unexpected RecordImageHistory call: %+v", call)
	}
	if len(call.entries) != 2 || call.entries[0].EmptyLayer || !call.entries[1].EmptyLayer {
		t.Fatalf("unexpected recorded entries: %+v", call.entries)
	}
	if len(usageStore.calls) != 1 || usageStore.calls[0] != "docker" {
		t.Fatalf("unexpected usage calls: %v", usageStore.calls)
	}
	if adapter.calls != 1 {
		t.Fatalf("expected exactly 1 upstream fetch, got %d", adapter.calls)
	}

	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || rec.Body.String() != ociImageConfigBodyWithHistory {
		t.Fatalf("second request: status=%d body=%q", rec.Code, rec.Body.String())
	}
	if len(images.historyCalls) != 1 {
		t.Fatalf("expected no additional RecordImageHistory call on a cache hit, got %+v", images.historyCalls)
	}
	if adapter.calls != 1 {
		t.Fatalf("expected the second request to be a cache hit (no second upstream fetch), got %d calls", adapter.calls)
	}
}

// TestOCIBlobGetHandler_SkipsHistoryExtractionForOrdinaryLayerBlob checks
// that a blob kurra has never recorded as a manifest's config (an ordinary
// filesystem layer, the common case) is streamed straight through with no
// buffering or store interaction beyond the one lookup.
func TestOCIBlobGetHandler_SkipsHistoryExtractionForOrdinaryLayerBlob(t *testing.T) {
	deps, upstreams, _ := newOCITestDeps(t)
	images := &fakeOCIImageStore{configSizeOK: false}
	deps.OCIImages = images
	adapter := &fakeOCIAdapter{ecosystem: "docker", body: "layer-bytes"}
	stubOCIAdapterFactory(t, adapter)
	upstreams.byHostname["mirror.test"] = ociTestUpstream{ID: "u1", TenantID: "t1", Ecosystem: "docker", UpstreamHost: "registry-1.docker.io"}

	router := ociTestHostRouter(deps, upstreams)
	req := httptest.NewRequest(http.MethodGet, "/v2/library/alpine/blobs/"+ociDigestOf("layer-bytes"), nil)
	req.Host = "mirror.test"
	req.Header.Set("Authorization", "Bearer kurra_test")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK || rec.Body.String() != "layer-bytes" {
		t.Fatalf("status=%d body=%q", rec.Code, rec.Body.String())
	}
	if len(images.historyCalls) != 0 {
		t.Fatalf("expected no RecordImageHistory call for an ordinary layer blob, got %+v", images.historyCalls)
	}
}

// TestOCIBlobGetHandler_SkipsHistoryExtractionWhenConfigTooLarge checks the
// ociMaxConfigBytesForHistory bound: a config blob declared larger than it
// is still served normally, just without extraction.
func TestOCIBlobGetHandler_SkipsHistoryExtractionWhenConfigTooLarge(t *testing.T) {
	deps, upstreams, _ := newOCITestDeps(t)
	images := &fakeOCIImageStore{configSizeBytes: ociMaxConfigBytesForHistory + 1, configSizeOK: true}
	deps.OCIImages = images
	adapter := &fakeOCIAdapter{ecosystem: "docker", body: ociImageConfigBodyWithHistory}
	stubOCIAdapterFactory(t, adapter)
	upstreams.byHostname["mirror.test"] = ociTestUpstream{ID: "u1", TenantID: "t1", Ecosystem: "docker", UpstreamHost: "registry-1.docker.io"}

	router := ociTestHostRouter(deps, upstreams)
	req := httptest.NewRequest(http.MethodGet, "/v2/library/alpine/blobs/"+ociDigestOf(ociImageConfigBodyWithHistory), nil)
	req.Host = "mirror.test"
	req.Header.Set("Authorization", "Bearer kurra_test")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK || rec.Body.String() != ociImageConfigBodyWithHistory {
		t.Fatalf("status=%d body=%q", rec.Code, rec.Body.String())
	}
	if len(images.historyCalls) != 0 {
		t.Fatalf("expected no RecordImageHistory call when declared size exceeds the bound, got %+v", images.historyCalls)
	}
}

// --- getOCIChartMetadataHandler / helm chart metadata extraction -----------

func TestGetOCIChartMetadataHandler(t *testing.T) {
	t.Run("returns the data envelope from real chart metadata", func(t *testing.T) {
		store := &fakeOCIImageStore{
			chartMetadata: ociimage.ChartMetadata{
				Version:     "18.11.701+up18.11.7",
				AppVersion:  "3.1.0",
				Description: "Loki: like Prometheus, but for logs.",
				Maintainers: []ociimage.ChartMaintainer{{Name: "grafana-loki", Email: "loki@grafana.com"}},
			},
			chartMetaFound: true,
		}
		deps := Deps{OCIImages: store}

		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/tenants/t1/oci-images/chart-metadata?ecosystem=helm&name=grafana/loki&config_digest=sha256:cf90000000000000000000000000000000000000000000000000000000000000", nil)
		c.Params = gin.Params{{Key: "tenant_id", Value: "t1"}}
		c.Set(principalContextKey, auth.Principal{TenantID: "t1", Role: tenancy.RoleReader})

		getOCIChartMetadataHandler(deps)(c)

		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body: %s)", rec.Code, rec.Body.String())
		}
		var body struct {
			Found bool                    `json:"found"`
			Data  ociChartMetadataSummary `json:"data"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("unmarshal response: %v", err)
		}
		if !body.Found || body.Data.Version != "18.11.701+up18.11.7" || len(body.Data.Maintainers) != 1 {
			t.Fatalf("unexpected data: %+v", body.Data)
		}
	})

	t.Run("400s when ecosystem/name/config_digest is missing", func(t *testing.T) {
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/tenants/t1/oci-images/chart-metadata?ecosystem=helm&name=grafana/loki", nil)
		c.Params = gin.Params{{Key: "tenant_id", Value: "t1"}}
		c.Set(principalContextKey, auth.Principal{TenantID: "t1", Role: tenancy.RoleReader})

		getOCIChartMetadataHandler(Deps{})(c)

		if rec.Code != http.StatusBadRequest {
			t.Fatalf("status = %d, want 400 (body: %s)", rec.Code, rec.Body.String())
		}
	})

	t.Run("degrades to found=false when OCIImages is unconfigured", func(t *testing.T) {
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/tenants/t1/oci-images/chart-metadata?ecosystem=helm&name=grafana/loki&config_digest=sha256:cf90000000000000000000000000000000000000000000000000000000000000", nil)
		c.Params = gin.Params{{Key: "tenant_id", Value: "t1"}}
		c.Set(principalContextKey, auth.Principal{TenantID: "t1", Role: tenancy.RoleReader})

		getOCIChartMetadataHandler(Deps{})(c)

		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body: %s)", rec.Code, rec.Body.String())
		}
		var body struct {
			Found bool `json:"found"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("unmarshal response: %v", err)
		}
		if body.Found {
			t.Fatal("expected found = false when OCIImages is unconfigured")
		}
	})
}

// ociHelmChartConfigBody is a minimal, realistic Helm chart config blob —
// the JSON form of Chart.yaml the Helm OCI Support spec defines that blob's
// content as — shared by the tests below.
const ociHelmChartConfigBody = `{"name":"loki","version":"18.11.701+up18.11.7","appVersion":"3.1.0",` +
	`"description":"Loki: like Prometheus, but for logs.",` +
	`"maintainers":[{"name":"grafana-loki","email":"loki@grafana.com"}]}`

// TestOCIBlobGetHandler_ExtractsChartMetadataOnFirstConfigDownload is
// TestOCIBlobGetHandler_ExtractsImageHistoryOnFirstConfigDownload's
// helm-ecosystem counterpart: the first time kurra downloads a blob it
// already knows is a chart manifest's config, it transparently extracts
// and records Chart.yaml's fields (RecordChartMetadata, not
// RecordImageHistory) — and never both for the same blob.
func TestOCIBlobGetHandler_ExtractsChartMetadataOnFirstConfigDownload(t *testing.T) {
	deps, upstreams, usageStore := newOCITestDeps(t)
	images := &fakeOCIImageStore{
		configSizeBytes:     int64(len(ociHelmChartConfigBody)),
		configSizeMediaType: ociimage.HelmConfigMediaType,
		configSizeOK:        true,
	}
	deps.OCIImages = images
	adapter := &fakeOCIAdapter{ecosystem: "helm", body: ociHelmChartConfigBody}
	stubOCIAdapterFactory(t, adapter)
	upstreams.byHostname["mirror.test"] = ociTestUpstream{ID: "u1", TenantID: "t1", Ecosystem: "helm", UpstreamHost: "ghcr.io"}

	router := ociTestHostRouter(deps, upstreams)
	cfgDigest := ociDigestOf(ociHelmChartConfigBody)
	req := httptest.NewRequest(http.MethodGet, "/v2/grafana/loki/blobs/"+cfgDigest, nil)
	req.Host = "mirror.test"
	req.Header.Set("Authorization", "Bearer kurra_test")

	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || rec.Body.String() != ociHelmChartConfigBody {
		t.Fatalf("first request: status=%d body=%q", rec.Code, rec.Body.String())
	}
	if len(images.chartMetaCalls) != 1 {
		t.Fatalf("RecordChartMetadata calls = %d, want 1 (calls: %+v)", len(images.chartMetaCalls), images.chartMetaCalls)
	}
	call := images.chartMetaCalls[0]
	if call.tenantID != "t1" || call.upstreamID != "u1" || call.ecosystem != "helm" ||
		call.name != "grafana/loki" || call.configDigest != cfgDigest {
		t.Fatalf("unexpected RecordChartMetadata call: %+v", call)
	}
	if call.meta.Version != "18.11.701+up18.11.7" || call.meta.AppVersion != "3.1.0" || len(call.meta.Maintainers) != 1 {
		t.Fatalf("unexpected recorded metadata: %+v", call.meta)
	}
	if len(images.historyCalls) != 0 {
		t.Fatalf("expected no RecordImageHistory call for a helm config blob, got %+v", images.historyCalls)
	}
	if len(usageStore.calls) != 1 || usageStore.calls[0] != "helm" {
		t.Fatalf("unexpected usage calls: %v", usageStore.calls)
	}

	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || rec.Body.String() != ociHelmChartConfigBody {
		t.Fatalf("second request: status=%d body=%q", rec.Code, rec.Body.String())
	}
	if len(images.chartMetaCalls) != 1 {
		t.Fatalf("expected no additional RecordChartMetadata call on a cache hit, got %+v", images.chartMetaCalls)
	}
}

// TestOCIBlobGetHandler_ExtractsChartMetadataThroughDockerLabeledUpstream
// guards the actual bug end to end: a registry like ghcr.io can serve
// both container images and Helm charts under the same hostname, so a
// tenant's upstream row commonly stays labeled Ecosystem "docker" (the
// common case) even while fronting a repo whose config blob is genuinely
// a Chart.yaml. resolveEcosystem/resolveEcosystemOK simulate what an
// earlier tag-addressed manifest fetch (ociProxyGetAuthenticated) would
// already have recorded this digest's owning manifest under —
// resolvedOCIEcosystem's "helm" — a real client always fetches the
// manifest before any of its blobs, so this is the state ociBlobGetHandler
// actually sees. Both the parse decision (ConfigDigestSize's media type)
// and every downstream record/usage call must land under the *resolved*
// "helm", never the upstream's raw "docker" label — otherwise a chart
// pulled through a "docker" upstream keeps splitting its bookkeeping
// across two mismatched partitions forever.
func TestOCIBlobGetHandler_ExtractsChartMetadataThroughDockerLabeledUpstream(t *testing.T) {
	deps, upstreams, usageStore := newOCITestDeps(t)
	images := &fakeOCIImageStore{
		configSizeBytes:     int64(len(ociHelmChartConfigBody)),
		configSizeMediaType: ociimage.HelmConfigMediaType,
		configSizeOK:        true,
		resolveEcosystem:    "helm",
		resolveEcosystemOK:  true,
	}
	deps.OCIImages = images
	adapter := &fakeOCIAdapter{ecosystem: "docker", body: ociHelmChartConfigBody}
	stubOCIAdapterFactory(t, adapter)
	upstreams.byHostname["mirror.test"] = ociTestUpstream{ID: "u1", TenantID: "t1", Ecosystem: "docker", UpstreamHost: "ghcr.io"}

	router := ociTestHostRouter(deps, upstreams)
	req := httptest.NewRequest(http.MethodGet, "/v2/grafana/loki/blobs/"+ociDigestOf(ociHelmChartConfigBody), nil)
	req.Host = "mirror.test"
	req.Header.Set("Authorization", "Bearer kurra_test")

	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || rec.Body.String() != ociHelmChartConfigBody {
		t.Fatalf("status=%d body=%q", rec.Code, rec.Body.String())
	}
	if len(images.chartMetaCalls) != 1 {
		t.Fatalf("RecordChartMetadata calls = %d, want 1 (calls: %+v)", len(images.chartMetaCalls), images.chartMetaCalls)
	}
	if call := images.chartMetaCalls[0]; call.ecosystem != "helm" || call.meta.Version != "18.11.701+up18.11.7" {
		t.Fatalf("unexpected RecordChartMetadata call: %+v", call)
	}
	if len(images.historyCalls) != 0 {
		t.Fatalf("expected no RecordImageHistory call for a chart's config blob, got %+v", images.historyCalls)
	}
	// The blob's own cache key (registry.Artifact.Ecosystem, via
	// Usage.RecordRequest using that same resolved value) must resolve
	// to "helm" too — not the upstream's raw "docker" label — or a
	// second GET would land on a different partition than this first
	// one wrote to.
	if len(usageStore.calls) != 1 || usageStore.calls[0] != "helm" {
		t.Fatalf("unexpected usage calls: %v", usageStore.calls)
	}
}

// TestOCIBlobGetHandler_FallsBackToUpstreamLabelForAnUnresolvedDigest
// covers ResolveEcosystem's ok=false case — a digest kurra has never
// seen a manifest reference for yet (the fake's zero value) — where the
// upstream's own raw ecosystem label is the only signal available and
// must pass through unchanged, exactly today's pre-fix behavior.
func TestOCIBlobGetHandler_FallsBackToUpstreamLabelForAnUnresolvedDigest(t *testing.T) {
	deps, upstreams, usageStore := newOCITestDeps(t)
	images := &fakeOCIImageStore{configSizeOK: false}
	deps.OCIImages = images
	adapter := &fakeOCIAdapter{ecosystem: "docker", body: "layer-bytes"}
	stubOCIAdapterFactory(t, adapter)
	upstreams.byHostname["mirror.test"] = ociTestUpstream{ID: "u1", TenantID: "t1", Ecosystem: "docker", UpstreamHost: "registry-1.docker.io"}

	router := ociTestHostRouter(deps, upstreams)
	req := httptest.NewRequest(http.MethodGet, "/v2/library/alpine/blobs/"+ociDigestOf("layer-bytes"), nil)
	req.Host = "mirror.test"
	req.Header.Set("Authorization", "Bearer kurra_test")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK || rec.Body.String() != "layer-bytes" {
		t.Fatalf("status=%d body=%q", rec.Code, rec.Body.String())
	}
	if len(usageStore.calls) != 1 || usageStore.calls[0] != "docker" {
		t.Fatalf("unexpected usage calls: %v", usageStore.calls)
	}
}
