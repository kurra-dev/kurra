package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/ociimage"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

// fakeHostedSource is an ociimage.HostedSource over canned data. It records
// the ecosystem and name it was asked about.
type fakeHostedSource struct {
	tags      []ociimage.Tag
	tagsOf    []string
	manifest  []byte
	blob      []byte
	blobFound bool

	ecosystem, name string
}

func (f *fakeHostedSource) ListTags(_ context.Context, _, ecosystem, name string, _ ociimage.TagListFilter) (ociimage.TagPage, error) {
	f.ecosystem, f.name = ecosystem, name
	return ociimage.TagPage{Records: f.tags}, nil
}

func (f *fakeHostedSource) TagsOf(_ context.Context, _, ecosystem, name, _ string) ([]string, error) {
	f.ecosystem, f.name = ecosystem, name
	return f.tagsOf, nil
}

func (f *fakeHostedSource) ManifestBody(_ context.Context, _, ecosystem, name, _ string) ([]byte, bool, error) {
	f.ecosystem, f.name = ecosystem, name
	return f.manifest, f.manifest != nil, nil
}

func (f *fakeHostedSource) BlobBody(_ context.Context, _, ecosystem, name, _ string, _ int64) ([]byte, bool, error) {
	f.ecosystem, f.name = ecosystem, name
	return f.blob, f.blobFound, nil
}

func getOCI(t *testing.T, handler gin.HandlerFunc, target string) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodGet, target, nil)
	c.Params = gin.Params{{Key: "tenant_id", Value: "t1"}}
	c.Set(principalContextKey, auth.Principal{TenantID: "t1", Role: tenancy.RoleReader})
	handler(c)
	return rec
}

// A package published to a hosted registry, named with hosted=true, is read
// from that registry under its ecosystem; a mirror's package still comes from
// the recorded bookkeeping.
func TestOCIImages_AHostedPackageIsReadFromTheHostedRegistry(t *testing.T) {
	hosted := &fakeHostedSource{tags: []ociimage.Tag{{Tag: "v1", ManifestDigest: "sha256:aaaa", MediaType: "m"}}}
	mirror := &fakeOCIImageStore{tags: []ociimage.Tag{{Tag: "mirror", ManifestDigest: "sha256:bbbb"}}}
	deps := Deps{OCIImages: mirror, OCIHostedImages: hosted}

	tagsOf := func(query string) []string {
		rec := getOCI(t, listOCITagsHandler(deps), "/api/v1/tenants/t1/oci-images/tags?"+query+"&name=team/app")
		var body struct {
			Data []ociTagSummary `json:"data"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || rec.Code != http.StatusOK {
			t.Fatalf("%s: %d %s", query, rec.Code, rec.Body)
		}
		var out []string
		for _, tag := range body.Data {
			out = append(out, tag.Tag)
		}
		return out
	}

	if got := tagsOf("ecosystem=docker&hosted=true"); len(got) != 1 || got[0] != "v1" || hosted.ecosystem != "docker" || hosted.name != "team/app" {
		t.Fatalf("hosted tags = %v from %q %q", got, hosted.ecosystem, hosted.name)
	}
	if got := tagsOf("ecosystem=docker"); len(got) != 1 || got[0] != "mirror" {
		t.Fatalf("mirror tags = %v", got)
	}

	rec := getOCI(t, listOCITagsHandler(deps), "/api/v1/tenants/t1/oci-images/tags?ecosystem=docker-published&name=team/app")
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("ecosystem=docker-published: %d %s, want 400", rec.Code, rec.Body)
	}
}

// Without a hosted source, or for an ecosystem a hosted registry cannot hold
// as OCI, the endpoints answer empty rather than reading a mirror's rows.
func TestOCIImages_AHostedPackageWithNothingToReadIsEmpty(t *testing.T) {
	mirror := &fakeOCIImageStore{tags: []ociimage.Tag{{Tag: "mirror", ManifestDigest: "sha256:bbbb"}}}
	for name, deps := range map[string]Deps{
		"no hosted source": {OCIImages: mirror},
		"not an OCI one":   {OCIImages: mirror, OCIHostedImages: &fakeHostedSource{}},
	} {
		ecosystem := "docker"
		if name == "not an OCI one" {
			ecosystem = "npm"
		}
		rec := getOCI(t, listOCITagsHandler(deps), "/api/v1/tenants/t1/oci-images/tags?ecosystem="+ecosystem+"&hosted=true&name=x")
		var body struct {
			Data []ociTagSummary `json:"data"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || rec.Code != http.StatusOK || len(body.Data) != 0 {
			t.Fatalf("%s: %d %s", name, rec.Code, rec.Body)
		}
	}
}

func TestOCIImages_HostedStructureIsParsedFromTheStoredBytes(t *testing.T) {
	manifest := `{"schemaVersion":2,"mediaType":"application/vnd.oci.image.manifest.v1+json",` +
		`"config":{"mediaType":"application/vnd.cncf.helm.config.v1+json","digest":"sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","size":83},` +
		`"layers":[{"mediaType":"application/vnd.cncf.helm.chart.content.v1.tar+gzip","digest":"sha256:bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb","size":272}]}`
	src := &fakeHostedSource{manifest: []byte(manifest), blob: []byte(`{"name":"mychart","version":"1.2.3","description":"a chart"}`), blobFound: true}
	deps := Deps{OCIHostedImages: src}

	rec := getOCI(t, getOCIManifestHandler(deps), "/api/v1/tenants/t1/oci-images/manifest?ecosystem=helm&hosted=true&name=mychart&digest=sha256:m")
	var entries struct {
		Data []ociManifestEntrySummary `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &entries); err != nil || len(entries.Data) != 2 || entries.Data[0].Role != "config" || entries.Data[1].Role != "layer" || entries.Data[1].SizeBytes != 272 {
		t.Fatalf("manifest = %d %s", rec.Code, rec.Body)
	}

	rec = getOCI(t, getOCIChartMetadataHandler(deps), "/api/v1/tenants/t1/oci-images/chart-metadata?ecosystem=helm&hosted=true&name=mychart&config_digest=sha256:cfg")
	var meta struct {
		Found bool                    `json:"found"`
		Data  ociChartMetadataSummary `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &meta); err != nil || !meta.Found || meta.Data.Version != "1.2.3" || meta.Data.Description != "a chart" {
		t.Fatalf("chart metadata = %d %s", rec.Code, rec.Body)
	}

	// A manifest the registry does not hold live is empty, not an error.
	src.manifest = nil
	rec = getOCI(t, getOCIManifestHandler(deps), "/api/v1/tenants/t1/oci-images/manifest?ecosystem=helm&hosted=true&name=mychart&digest=sha256:gone")
	if err := json.Unmarshal(rec.Body.Bytes(), &entries); err != nil || rec.Code != http.StatusOK || len(entries.Data) != 0 {
		t.Fatalf("missing manifest = %d %s", rec.Code, rec.Body)
	}
}

// The detail page asks for a hosted image by the digest of its manifest, as it
// does a mirror's; the catalog names the file by its tag or chart version.
func TestHostedOCIFile(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		name                          string
		ecosystem, pkg, version, path string
		tags                          []string
		wantVersion, wantPath         string
	}{
		{"docker tag", "docker-published", "team/app", "", "manifests/sha256:aa", []string{"v1", "latest"}, "v1", "manifests/v1"},
		{"helm version", "helm-published", "mychart", "", "manifests/sha256:aa", []string{"1.0.0"}, "1.0.0", "mychart-1.0.0.tgz"},
		{"helm build metadata", "helm-published", "mychart", "", "manifests/sha256:aa", []string{"1.0.0_build.1"}, "1.0.0+build.1", "mychart-1.0.0+build.1.tgz"},
		{"no tag points at it", "docker-published", "team/app", "", "manifests/sha256:aa", nil, "", "manifests/sha256:aa"},
		{"a blob", "docker-published", "team/app", "", "blobs/sha256:aa", []string{"v1"}, "", "blobs/sha256:aa"},
		{"a version is named", "docker-published", "team/app", "v2", "manifests/sha256:aa", []string{"v1"}, "v2", "manifests/sha256:aa"},
		{"a mirror", "docker", "team/app", "", "manifests/sha256:aa", []string{"v1"}, "", "manifests/sha256:aa"},
		{"not an OCI package", "npm-published", "left-pad", "", "manifests/sha256:aa", []string{"v1"}, "", "manifests/sha256:aa"},
	} {
		deps := Deps{OCIHostedImages: &fakeHostedSource{tagsOf: tc.tags}}
		v, p := hostedOCIFile(ctx, deps, "t1", tc.ecosystem, tc.pkg, tc.version, tc.path)
		if v != tc.wantVersion || p != tc.wantPath {
			t.Errorf("%s: got (%q, %q), want (%q, %q)", tc.name, v, p, tc.wantVersion, tc.wantPath)
		}
	}
	if v, p := hostedOCIFile(ctx, Deps{}, "t1", "docker-published", "x", "", "manifests/sha256:aa"); v != "" || p != "manifests/sha256:aa" {
		t.Errorf("without a hosted source: got (%q, %q)", v, p)
	}
}
