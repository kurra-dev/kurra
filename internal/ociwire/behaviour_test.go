package ociwire_test

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/ociregistry"
	"github.com/kurra-dev/kurra/internal/ociwire"
	"github.com/kurra-dev/kurra/internal/storage"
	"github.com/kurra-dev/kurra/internal/storage/memstore"
)

// env is one running handler over a store pair. Requests carry
// "X-Registry: b" to address the second registry, which shares the metadata
// store and bucket with the first.
type env struct {
	t     *testing.T
	srv   *httptest.Server
	blobs *memstore.Store
	meta  ociregistry.MetaStore
	a, b  ociregistry.Scope
}

func newEnv(t *testing.T, meta ociregistry.MetaStore, a, b ociregistry.Scope) *env {
	t.Helper()
	blobs := memstore.New()
	e := newEnvOn(t, meta, a, b, blobs)
	e.blobs = blobs
	return e
}

// newEnvOn serves over any bucket; blobs is only set by newEnv.
func newEnvOn(t *testing.T, meta ociregistry.MetaStore, a, b ociregistry.Scope, bucket storage.Store) *env {
	t.Helper()
	engineFor := func(s ociregistry.Scope) *ociregistry.Engine {
		eng, err := ociregistry.New(ociregistry.Config{TenantID: s.TenantID, RegistryID: s.RegistryID, Meta: meta, Blobs: ociregistry.NewBlobStore(bucket)})
		if err != nil {
			t.Fatal(err)
		}
		return eng
	}
	ea, eb := engineFor(a), engineFor(b)
	h := ociwire.NewHandler(ociwire.Options{Engine: func(r *http.Request) (*ociregistry.Engine, error) {
		if r.Header.Get("X-Registry") == "b" {
			return eb, nil
		}
		return ea, nil
	}})
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return &env{t: t, srv: srv, meta: meta, a: a, b: b}
}

func sum(data []byte) string {
	h := sha256.Sum256(data)
	return "sha256:" + hex.EncodeToString(h[:])
}

type resp struct {
	*http.Response
	body []byte
}

func (e *env) do(method, path string, body io.Reader, hdr ...string) resp {
	e.t.Helper()
	req, err := http.NewRequest(method, e.srv.URL+path, body)
	if err != nil {
		e.t.Fatal(err)
	}
	for i := 0; i+1 < len(hdr); i += 2 {
		req.Header.Set(hdr[i], hdr[i+1])
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return resp{res, b}
}

func (r resp) code(t *testing.T, status int, errCode string) {
	t.Helper()
	if r.StatusCode != status {
		t.Fatalf("status %d, want %d: %s", r.StatusCode, status, r.body)
	}
	if errCode == "" {
		return
	}
	var eb struct {
		Errors []struct{ Code, Message string } `json:"errors"`
	}
	if err := json.Unmarshal(r.body, &eb); err != nil || len(eb.Errors) != 1 || eb.Errors[0].Code != errCode {
		t.Fatalf("error body %s, want code %s", r.body, errCode)
	}
}

func (e *env) pushBlob(repo string, data []byte) string {
	e.t.Helper()
	d := sum(data)
	e.do("POST", "/v2/"+repo+"/blobs/uploads/?digest="+d, bytes.NewReader(data)).code(e.t, 201, "")
	return d
}

func (e *env) putManifest(repo, ref, mediaType string, body []byte) resp {
	e.t.Helper()
	return e.do("PUT", "/v2/"+repo+"/manifests/"+ref, bytes.NewReader(body), "Content-Type", mediaType)
}

// image pushes a config and layers to repo and returns the manifest bytes.
func (e *env) image(repo string, layers ...[]byte) []byte {
	e.t.Helper()
	cfg := []byte(`{"os":"linux"}`)
	cd := e.pushBlob(repo, cfg)
	ls := ""
	for _, l := range layers {
		ls += fmt.Sprintf(`,{"mediaType":"application/vnd.oci.image.layer.v1.tar+gzip","digest":%q,"size":%d}`, e.pushBlob(repo, l), len(l))
	}
	return []byte(fmt.Sprintf(`{"schemaVersion":2,"mediaType":%q,"config":{"mediaType":"application/vnd.oci.image.config.v1+json","digest":%q,"size":%d},"layers":[%s]}`,
		ociregistry.MediaTypeOCIManifest, cd, len(cfg), strings.TrimPrefix(ls, ",")))
}

// runBehaviours is the Distribution Spec behaviour suite, run over each
// metadata store.
func runBehaviours(t *testing.T, mk func(t *testing.T) *env) {
	tests := map[string]func(t *testing.T, e *env){
		"base endpoint":                  baseEndpoint,
		"monolithic upload":              monolithicUpload,
		"chunked upload":                 chunkedUpload,
		"upload ordering and status":     uploadOrdering,
		"upload cancel":                  uploadCancel,
		"blob ranges":                    blobRanges,
		"blobs are shared in a registry": blobSharing,
		"mount":                          mountBlob,
		"manifest push and pull":         manifestRoundTrip,
		"manifest validation":            manifestValidation,
		"manifest referenced content":    manifestReferences,
		"index children":                 indexChildren,
		"tags list":                      tagsList,
		"referrers":                      referrersAPI,
		"names and references":           namesAndReferences,
		"delete content":                 deleteContent,
		"delete is per repository":       deleteIsPerRepository,
		"removal hides blobs":            removedManifestHidesItsBlobs,
		"removal and referrers":          removedManifestLeavesReferrers,
		"delete keeps indexes pullable":  deleteKeepsIndexConsistent,
		"concurrent chunk is refused":    concurrentChunk,
		"registries are isolated":        registryIsolation,
	}
	for name, fn := range tests {
		t.Run(name, func(t *testing.T) { fn(t, mk(t)) })
	}
}

func baseEndpoint(t *testing.T, e *env) {
	r := e.do("GET", "/v2/", nil)
	r.code(t, 200, "")
	if r.Header.Get("Docker-Distribution-API-Version") != "registry/2.0" {
		t.Fatalf("missing API version header: %v", r.Header)
	}
	e.do("GET", "/v3/", nil).code(t, 404, "UNSUPPORTED")
}

func monolithicUpload(t *testing.T, e *env) {
	data := []byte("hello layer")
	d := sum(data)
	r := e.do("POST", "/v2/app/blobs/uploads/?digest="+d, bytes.NewReader(data))
	r.code(t, 201, "")
	if r.Header.Get("Location") != "/v2/app/blobs/"+d || r.Header.Get("Docker-Content-Digest") != d {
		t.Fatalf("headers: %v", r.Header)
	}

	h := e.do("HEAD", "/v2/app/blobs/"+d, nil)
	h.code(t, 200, "")
	if h.Header.Get("Content-Length") != strconv.Itoa(len(data)) || h.Header.Get("Docker-Content-Digest") != d || len(h.body) != 0 {
		t.Fatalf("HEAD: %v body %q", h.Header, h.body)
	}
	g := e.do("GET", "/v2/app/blobs/"+d, nil)
	g.code(t, 200, "")
	if !bytes.Equal(g.body, data) || g.Header.Get("Accept-Ranges") != "bytes" {
		t.Fatalf("GET: %q %v", g.body, g.Header)
	}

	before := e.blobs.Len()
	e.do("POST", "/v2/app/blobs/uploads/?digest="+sum([]byte("other")), strings.NewReader("hello layer")).code(t, 400, "DIGEST_INVALID")
	if e.blobs.Len() != before {
		t.Fatalf("a digest mismatch left %d objects behind", e.blobs.Len()-before)
	}
	e.do("HEAD", "/v2/app/blobs/"+sum([]byte("other")), nil).code(t, 404, "")
	e.do("GET", "/v2/app/blobs/"+sum([]byte("other")), nil).code(t, 404, "BLOB_UNKNOWN")
	e.do("POST", "/v2/app/blobs/uploads/?digest=sha512:"+strings.Repeat("a", 128), strings.NewReader("x")).code(t, 400, "DIGEST_INVALID")
}

func start(t *testing.T, e *env, repo string) string {
	t.Helper()
	r := e.do("POST", "/v2/"+repo+"/blobs/uploads/", nil)
	r.code(t, 202, "")
	loc := r.Header.Get("Location")
	if !strings.HasPrefix(loc, "/v2/"+repo+"/blobs/uploads/") || r.Header.Get("Docker-Upload-UUID") == "" || r.Header.Get("Range") != "0-0" {
		t.Fatalf("session headers: %v", r.Header)
	}
	return loc
}

func chunkedUpload(t *testing.T, e *env) {
	// One PATCH without Content-Range, as classic docker and crane send.
	data := bytes.Repeat([]byte("0123456789"), 1000)
	loc := start(t, e, "app")
	r := e.do("PATCH", loc, bytes.NewReader(data), "Content-Type", "application/octet-stream")
	r.code(t, 202, "")
	if r.Header.Get("Range") != "0-9999" || r.Header.Get("Location") != loc {
		t.Fatalf("PATCH headers: %v", r.Header)
	}
	if e.blobs.Len() != 1 {
		t.Fatalf("one chunk should be one object, have %d", e.blobs.Len())
	}
	e.do("PUT", loc+"?digest="+sum(data), nil).code(t, 201, "")
	if e.blobs.Len() != 1 {
		t.Fatalf("a single-chunk upload should become its blob without a copy, have %d objects", e.blobs.Len())
	}
	if g := e.do("GET", "/v2/app/blobs/"+sum(data), nil); !bytes.Equal(g.body, data) {
		t.Fatal("blob content differs")
	}

	// Several chunks with Content-Range, and a final chunk on the PUT.
	parts := [][]byte{[]byte("alpha-"), []byte("beta-"), []byte("gamma-"), []byte("delta")}
	whole := bytes.Join(parts, nil)
	loc = start(t, e, "app")
	off := 0
	for _, p := range parts[:3] {
		r := e.do("PATCH", loc, bytes.NewReader(p), "Content-Range", fmt.Sprintf("%d-%d", off, off+len(p)-1))
		r.code(t, 202, "")
		off += len(p)
		if r.Header.Get("Range") != fmt.Sprintf("0-%d", off-1) {
			t.Fatalf("Range %q after %d bytes", r.Header.Get("Range"), off)
		}
	}
	e.do("PUT", loc+"?digest="+sum(whole), bytes.NewReader(parts[3])).code(t, 201, "")
	g := e.do("GET", "/v2/app/blobs/"+sum(whole), nil)
	g.code(t, 200, "")
	if !bytes.Equal(g.body, whole) {
		t.Fatalf("assembled blob %q, want %q", g.body, whole)
	}
	if e.blobs.Len() != 2 {
		t.Fatalf("chunk objects were not removed: %d objects, want 2 blobs", e.blobs.Len())
	}

	// "bytes " prefix on Content-Range is accepted too.
	loc = start(t, e, "app")
	e.do("PATCH", loc, strings.NewReader("ab"), "Content-Range", "bytes 0-1").code(t, 202, "")
	e.do("PUT", loc+"?digest="+sum([]byte("ab")), nil).code(t, 201, "")

	// An empty blob.
	loc = start(t, e, "app")
	e.do("PUT", loc+"?digest="+sum(nil), nil).code(t, 201, "")
	g = e.do("GET", "/v2/app/blobs/"+sum(nil), nil)
	g.code(t, 200, "")
	if len(g.body) != 0 || g.Header.Get("Content-Length") != "0" {
		t.Fatalf("empty blob: %q %v", g.body, g.Header)
	}
}

func uploadOrdering(t *testing.T, e *env) {
	loc := start(t, e, "app")
	e.do("PATCH", loc, strings.NewReader("abcde"), "Content-Range", "0-4").code(t, 202, "")

	r := e.do("PATCH", loc, strings.NewReader("zz"), "Content-Range", "9-10")
	r.code(t, 416, "RANGE_INVALID")
	if r.Header.Get("Range") != "0-4" {
		t.Fatalf("Range after an out-of-order chunk = %q, want 0-4", r.Header.Get("Range"))
	}
	e.do("PATCH", loc, strings.NewReader("zz"), "Content-Range", "garbage").code(t, 400, "BLOB_UPLOAD_INVALID")

	s := e.do("GET", loc, nil)
	s.code(t, 204, "")
	if s.Header.Get("Range") != "0-4" || s.Header.Get("Location") != loc {
		t.Fatalf("status headers: %v", s.Header)
	}
	e.do("PATCH", loc, strings.NewReader("fgh"), "Content-Range", "5-7").code(t, 202, "")

	// A wrong digest fails and takes the session with it.
	e.do("PUT", loc+"?digest="+sum([]byte("nope")), nil).code(t, 400, "DIGEST_INVALID")
	e.do("GET", loc, nil).code(t, 404, "BLOB_UPLOAD_UNKNOWN")
	if e.blobs.Len() != 0 {
		t.Fatalf("a failed upload left %d objects", e.blobs.Len())
	}

	loc = start(t, e, "app")
	e.do("PUT", loc, nil).code(t, 400, "DIGEST_INVALID")
	e.do("PATCH", "/v2/app/blobs/uploads/"+"11111111-1111-1111-1111-111111111111", strings.NewReader("x")).code(t, 404, "BLOB_UPLOAD_UNKNOWN")
	e.do("PATCH", "/v2/other/"+strings.TrimPrefix(loc, "/v2/app/"), strings.NewReader("x")).code(t, 404, "BLOB_UPLOAD_UNKNOWN")
}

func uploadCancel(t *testing.T, e *env) {
	loc := start(t, e, "app")
	e.do("PATCH", loc, strings.NewReader("abc")).code(t, 202, "")
	e.do("PATCH", loc, strings.NewReader("def")).code(t, 202, "")
	if e.blobs.Len() != 2 {
		t.Fatalf("have %d chunk objects", e.blobs.Len())
	}
	e.do("DELETE", loc, nil).code(t, 204, "")
	e.do("GET", loc, nil).code(t, 404, "BLOB_UPLOAD_UNKNOWN")
	e.do("DELETE", loc, nil).code(t, 404, "BLOB_UPLOAD_UNKNOWN")
	if e.blobs.Len() != 0 {
		t.Fatalf("cancel left %d objects", e.blobs.Len())
	}
}

func blobRanges(t *testing.T, e *env) {
	data := []byte("0123456789")
	d := e.pushBlob("app", data)
	path := "/v2/app/blobs/" + d
	for _, c := range []struct {
		header, want, contentRange string
	}{
		{"bytes=2-5", "2345", "bytes 2-5/10"},
		{"bytes=7-", "789", "bytes 7-9/10"},
		{"bytes=-3", "789", "bytes 7-9/10"},
		{"bytes=0-0", "0", "bytes 0-0/10"},
		{"bytes=4-100", "456789", "bytes 4-9/10"},
	} {
		r := e.do("GET", path, nil, "Range", c.header)
		r.code(t, 206, "")
		if string(r.body) != c.want || r.Header.Get("Content-Range") != c.contentRange || r.Header.Get("Content-Length") != strconv.Itoa(len(c.want)) {
			t.Fatalf("%s: got %q %v", c.header, r.body, r.Header)
		}
	}
	r := e.do("GET", path, nil, "Range", "bytes=10-")
	r.code(t, 416, "RANGE_INVALID")
	if r.Header.Get("Content-Range") != "bytes */10" {
		t.Fatalf("416 Content-Range = %q", r.Header.Get("Content-Range"))
	}
	// Ranges the registry does not honour fall back to the whole blob.
	for _, h := range []string{"bytes=0-1,4-5", "items=0-1", "bytes=x-y"} {
		r := e.do("GET", path, nil, "Range", h)
		r.code(t, 200, "")
		if !bytes.Equal(r.body, data) {
			t.Fatalf("%s: body %q", h, r.body)
		}
	}
	h := e.do("HEAD", path, nil, "Range", "bytes=2-5")
	h.code(t, 206, "")
	if h.Header.Get("Content-Length") != "4" || len(h.body) != 0 {
		t.Fatalf("HEAD range: %v", h.Header)
	}
}

func blobSharing(t *testing.T, e *env) {
	data := []byte("shared layer")
	d := e.pushBlob("one", data)
	e.do("HEAD", "/v2/two/blobs/"+d, nil).code(t, 404, "")
	e.pushBlob("two", data)
	if e.blobs.Len() != 1 {
		t.Fatalf("the same digest in two repos is %d objects, want 1", e.blobs.Len())
	}
	for _, repo := range []string{"one", "two"} {
		g := e.do("GET", "/v2/"+repo+"/blobs/"+d, nil)
		g.code(t, 200, "")
		if !bytes.Equal(g.body, data) {
			t.Fatalf("%s: %q", repo, g.body)
		}
	}
	refs, err := e.meta.BlobRefs(t.Context(), e.a, d)
	if err != nil || refs.Repos != 2 {
		t.Fatalf("BlobRefs = %+v, %v; want 2 repos", refs, err)
	}

	// Two clients uploading the same layer through sessions end up with one object.
	loc := start(t, e, "three")
	e.do("PATCH", loc, bytes.NewReader(data)).code(t, 202, "")
	e.do("PUT", loc+"?digest="+d, nil).code(t, 201, "")
	if e.blobs.Len() != 1 {
		t.Fatalf("a session upload of a known digest left %d objects, want 1", e.blobs.Len())
	}
	e.do("HEAD", "/v2/three/blobs/"+d, nil).code(t, 200, "")
}

func mountBlob(t *testing.T, e *env) {
	d := e.pushBlob("src", []byte("layer"))
	r := e.do("POST", "/v2/dst/blobs/uploads/?mount="+d+"&from=src", nil)
	r.code(t, 201, "")
	if r.Header.Get("Location") != "/v2/dst/blobs/"+d {
		t.Fatalf("mount Location %q", r.Header.Get("Location"))
	}
	e.do("HEAD", "/v2/dst/blobs/"+d, nil).code(t, 200, "")

	// Without from, any repo of the registry that has the blob will do.
	e.do("POST", "/v2/dst2/blobs/uploads/?mount="+d, nil).code(t, 201, "")

	// A blob the named repo does not link falls back to an upload session.
	r = e.do("POST", "/v2/dst3/blobs/uploads/?mount="+d+"&from=nowhere", nil)
	r.code(t, 202, "")
	if !strings.HasPrefix(r.Header.Get("Location"), "/v2/dst3/blobs/uploads/") {
		t.Fatalf("fallback Location %q", r.Header.Get("Location"))
	}
	e.do("HEAD", "/v2/dst3/blobs/"+d, nil).code(t, 404, "")
	e.do("POST", "/v2/dst4/blobs/uploads/?mount="+sum([]byte("unknown"))+"&from=src", nil).code(t, 202, "")
	e.do("POST", "/v2/dst5/blobs/uploads/?mount=bad&from=src", nil).code(t, 400, "DIGEST_INVALID")
}

func manifestRoundTrip(t *testing.T, e *env) {
	m := e.image("app", []byte("layer one"), []byte("layer two"))
	d := sum(m)
	r := e.putManifest("app", "v1", ociregistry.MediaTypeOCIManifest, m)
	r.code(t, 201, "")
	if r.Header.Get("Docker-Content-Digest") != d || r.Header.Get("Location") != "/v2/app/manifests/"+d {
		t.Fatalf("PUT headers: %v", r.Header)
	}

	for _, ref := range []string{"v1", d} {
		g := e.do("GET", "/v2/app/manifests/"+ref, nil)
		g.code(t, 200, "")
		if !bytes.Equal(g.body, m) || g.Header.Get("Content-Type") != ociregistry.MediaTypeOCIManifest ||
			g.Header.Get("Docker-Content-Digest") != d || g.Header.Get("Content-Length") != strconv.Itoa(len(m)) {
			t.Fatalf("GET %s: %v", ref, g.Header)
		}
		h := e.do("HEAD", "/v2/app/manifests/"+ref, nil)
		h.code(t, 200, "")
		if h.Header.Get("Content-Type") != ociregistry.MediaTypeOCIManifest || h.Header.Get("Docker-Content-Digest") != d ||
			h.Header.Get("Content-Length") != strconv.Itoa(len(m)) || len(h.body) != 0 {
			t.Fatalf("HEAD %s: %v", ref, h.Header)
		}
	}

	// Pushing the same manifest again, by digest or tag, is fine and keeps one object.
	n := e.blobs.Len()
	e.putManifest("app", d, ociregistry.MediaTypeOCIManifest, m).code(t, 201, "")
	e.putManifest("app", "v2", ociregistry.MediaTypeOCIManifest, m).code(t, 201, "")
	if e.blobs.Len() != n {
		t.Fatalf("re-pushing grew storage from %d to %d objects", n, e.blobs.Len())
	}
	e.do("GET", "/v2/app/manifests/v2", nil).code(t, 200, "")

	e.do("GET", "/v2/app/manifests/nope", nil).code(t, 404, "MANIFEST_UNKNOWN")
	e.do("HEAD", "/v2/app/manifests/"+sum([]byte("x")), nil).code(t, 404, "")
	e.do("GET", "/v2/ghost/manifests/v1", nil).code(t, 404, "NAME_UNKNOWN")

	// A Docker schema 2 manifest keeps its media type.
	dm := bytes.ReplaceAll(m, []byte(ociregistry.MediaTypeOCIManifest), []byte(ociregistry.MediaTypeDockerManifest))
	e.putManifest("app", "docker", ociregistry.MediaTypeDockerManifest, dm).code(t, 201, "")
	g := e.do("GET", "/v2/app/manifests/docker", nil)
	if g.Header.Get("Content-Type") != ociregistry.MediaTypeDockerManifest || !bytes.Equal(g.body, dm) {
		t.Fatalf("docker manifest: %v", g.Header)
	}
}

func manifestValidation(t *testing.T, e *env) {
	m := e.image("app", []byte("layer"))
	oci := ociregistry.MediaTypeOCIManifest

	e.putManifest("app", "v1", oci, []byte("not json")).code(t, 400, "MANIFEST_INVALID")
	e.putManifest("app", "v1", oci, append(append([]byte{}, m...), []byte(` {}`)...)).code(t, 400, "MANIFEST_INVALID")
	e.putManifest("app", "v1", "application/json", m).code(t, 400, "MANIFEST_INVALID")
	e.putManifest("app", "v1", ociregistry.MediaTypeDockerManifest, m).code(t, 400, "MANIFEST_INVALID") // body says OCI
	schema1 := `{"schemaVersion":1,"name":"app","tag":"v1","fsLayers":[],"history":[]}`
	e.putManifest("app", "v1", "application/vnd.docker.distribution.manifest.v1+prettyjws", []byte(schema1)).code(t, 400, "MANIFEST_INVALID")
	e.putManifest("app", "v1", oci, bytes.Replace(m, []byte(`"schemaVersion":2`), []byte(`"schemaVersion":1`), 1)).code(t, 400, "MANIFEST_INVALID")
	noConfig := []byte(fmt.Sprintf(`{"schemaVersion":2,"mediaType":%q,"layers":[]}`, oci))
	e.putManifest("app", "v1", oci, noConfig).code(t, 400, "MANIFEST_INVALID")
	badDigest := bytes.Replace(m, []byte(`"digest":"sha256:`), []byte(`"digest":"md5:`), 1)
	e.putManifest("app", "v1", oci, badDigest).code(t, 400, "MANIFEST_INVALID")

	e.putManifest("app", "has space", oci, m).code(t, 400, "TAG_INVALID")
	e.putManifest("app", "-leading", oci, m).code(t, 400, "TAG_INVALID")
	e.putManifest("app", strings.Repeat("a", 129), oci, m).code(t, 400, "TAG_INVALID")
	e.putManifest("app", sum([]byte("else")), oci, m).code(t, 400, "DIGEST_INVALID")
	e.putManifest("app", "sha512:"+strings.Repeat("a", 128), oci, m).code(t, 400, "DIGEST_INVALID")

	big := bytes.Repeat([]byte(" "), int(ociregistry.DefaultMaxManifestBytes)+1)
	e.putManifest("app", "v1", oci, big).code(t, 413, "SIZE_INVALID")

	// A manifest with no mediaType takes it from Content-Type.
	bare := bytes.Replace(m, []byte(`"mediaType":"`+oci+`",`), nil, 1)
	e.putManifest("app", "bare", oci, bare).code(t, 201, "")
	e.putManifest("app", "bare2", "", bare).code(t, 400, "MANIFEST_INVALID")
	if _, err := e.meta.FindTag(t.Context(), e.a, "app", "v1"); err == nil {
		t.Fatal("a refused manifest was tagged")
	}
}

func manifestReferences(t *testing.T, e *env) {
	oci := ociregistry.MediaTypeOCIManifest
	layer := []byte("layer")
	ld := sum(layer)
	cfg := []byte(`{"os":"linux"}`)
	cd := e.pushBlob("app", cfg)
	mk := func(layerDesc string) []byte {
		return []byte(fmt.Sprintf(`{"schemaVersion":2,"mediaType":%q,"config":{"mediaType":"application/vnd.oci.image.config.v1+json","digest":%q,"size":%d},"layers":[%s]}`,
			oci, cd, len(cfg), layerDesc))
	}
	plain := fmt.Sprintf(`{"mediaType":"application/vnd.oci.image.layer.v1.tar+gzip","digest":%q,"size":%d}`, ld, len(layer))

	// A layer that was never pushed is refused, naming the digest.
	r := e.putManifest("app", "v1", oci, mk(plain))
	r.code(t, 400, "MANIFEST_BLOB_UNKNOWN")
	if !strings.Contains(string(r.body), ld) {
		t.Fatalf("error does not name the missing blob: %s", r.body)
	}
	if e.do("GET", "/v2/app/manifests/v1", nil).StatusCode != 404 {
		t.Fatal("a refused push left a tag")
	}

	// The blob exists in another repo only: still refused.
	e.pushBlob("elsewhere", layer)
	e.putManifest("app", "v1", oci, mk(plain)).code(t, 400, "MANIFEST_BLOB_UNKNOWN")

	// Foreign layers are never fetched: a descriptor with urls is refused
	// unless the layer was pushed.
	foreign := fmt.Sprintf(`{"mediaType":"application/vnd.oci.image.layer.nondistributable.v1.tar+gzip","digest":%q,"size":%d,"urls":["https://example.invalid/layer"]}`, ld, len(layer))
	r = e.putManifest("app", "v1", oci, mk(foreign))
	r.code(t, 400, "MANIFEST_BLOB_UNKNOWN")
	if !strings.Contains(string(r.body), "foreign") {
		t.Fatalf("error does not explain foreign layers: %s", r.body)
	}
	e.pushBlob("app", layer)
	e.putManifest("app", "v1", oci, mk(foreign)).code(t, 201, "")

	// The declared size must match the stored blob.
	wrong := fmt.Sprintf(`{"mediaType":"application/vnd.oci.image.layer.v1.tar+gzip","digest":%q,"size":%d}`, ld, len(layer)+1)
	e.putManifest("app", "v2", oci, mk(wrong)).code(t, 400, "MANIFEST_INVALID")

	// The empty config of artifact manifests need not be pushed.
	empty := fmt.Sprintf(`{"schemaVersion":2,"mediaType":%q,"artifactType":"application/vnd.example","config":{"mediaType":"application/vnd.oci.empty.v1+json","digest":"sha256:44136fa355b3678a1146ad16f7e8649e94fb4fc21fe77e8310c060f61caaff8a","size":2},"layers":[{"mediaType":"application/vnd.oci.empty.v1+json","digest":"sha256:44136fa355b3678a1146ad16f7e8649e94fb4fc21fe77e8310c060f61caaff8a","size":2}]}`, oci)
	e.putManifest("app", "artifact", oci, []byte(empty)).code(t, 201, "")
	e.do("HEAD", "/v2/app/blobs/sha256:44136fa355b3678a1146ad16f7e8649e94fb4fc21fe77e8310c060f61caaff8a", nil).code(t, 200, "")
	// ... but only that exact blob.
	bogus := strings.ReplaceAll(empty, "44136fa355b3678a1146ad16f7e8649e94fb4fc21fe77e8310c060f61caaff8a", "44136fa355b3678a1146ad16f7e8649e94fb4fc21fe77e8310c060f61caaff8b")
	e.putManifest("app", "bogus", oci, []byte(bogus)).code(t, 400, "MANIFEST_BLOB_UNKNOWN")
}

func indexChildren(t *testing.T, e *env) {
	idx := func(children ...string) []byte {
		var ds []string
		for _, c := range children {
			ds = append(ds, fmt.Sprintf(`{"mediaType":%q,"digest":%q,"size":100,"platform":{"architecture":"amd64","os":"linux"}}`, ociregistry.MediaTypeOCIManifest, c))
		}
		return []byte(fmt.Sprintf(`{"schemaVersion":2,"mediaType":%q,"manifests":[%s]}`, ociregistry.MediaTypeOCIIndex, strings.Join(ds, ",")))
	}
	child := e.image("app", []byte("amd64 layer"))
	cd := sum(child)

	// The child is required to exist, even before it has been pushed.
	r := e.putManifest("app", "multi", ociregistry.MediaTypeOCIIndex, idx(cd))
	r.code(t, 400, "MANIFEST_BLOB_UNKNOWN")
	if !strings.Contains(string(r.body), cd) {
		t.Fatalf("error does not name the child: %s", r.body)
	}
	e.putManifest("app", cd, ociregistry.MediaTypeOCIManifest, child).code(t, 201, "")
	e.putManifest("app", "multi", ociregistry.MediaTypeOCIIndex, idx(cd)).code(t, 201, "")
	g := e.do("GET", "/v2/app/manifests/multi", nil)
	g.code(t, 200, "")
	if g.Header.Get("Content-Type") != ociregistry.MediaTypeOCIIndex {
		t.Fatalf("index Content-Type %q", g.Header.Get("Content-Type"))
	}
	// A child that is only in another repo does not count.
	e.putManifest("other", "multi", ociregistry.MediaTypeOCIIndex, idx(cd)).code(t, 400, "MANIFEST_BLOB_UNKNOWN")
	// Docker manifest lists follow the same rules.
	list := strings.ReplaceAll(string(idx(cd)), ociregistry.MediaTypeOCIIndex, ociregistry.MediaTypeDockerList)
	e.putManifest("app", "list", ociregistry.MediaTypeDockerList, []byte(list)).code(t, 201, "")
	// An index cannot carry a config.
	badLayers := fmt.Sprintf(`{"schemaVersion":2,"mediaType":%q,"manifests":[],"config":{"mediaType":"x","digest":%q,"size":2}}`, ociregistry.MediaTypeOCIIndex, sum([]byte("{}")))
	e.putManifest("app", "bad2", ociregistry.MediaTypeOCIIndex, []byte(badLayers)).code(t, 400, "MANIFEST_INVALID")
}

func tagsList(t *testing.T, e *env) {
	m := e.image("app", []byte("layer"))
	tags := []string{"v1", "v10", "v2", "v3", "latest"}
	for _, tag := range tags {
		e.putManifest("app", tag, ociregistry.MediaTypeOCIManifest, m).code(t, 201, "")
	}
	type list struct {
		Name string   `json:"name"`
		Tags []string `json:"tags"`
	}
	get := func(path string) (list, string) {
		t.Helper()
		r := e.do("GET", path, nil)
		r.code(t, 200, "")
		var l list
		if err := json.Unmarshal(r.body, &l); err != nil {
			t.Fatal(err)
		}
		return l, r.Header.Get("Link")
	}
	l, link := get("/v2/app/tags/list")
	if l.Name != "app" || strings.Join(l.Tags, ",") != "latest,v1,v10,v2,v3" || link != "" {
		t.Fatalf("full list: %+v link %q", l, link)
	}

	// Walk the pages by following Link.
	var seen []string
	path := "/v2/app/tags/list?n=2"
	for pages := 0; path != ""; pages++ {
		if pages > 5 {
			t.Fatal("pagination does not end")
		}
		l, link := get(path)
		if len(l.Tags) > 2 {
			t.Fatalf("page of %d tags for n=2", len(l.Tags))
		}
		seen = append(seen, l.Tags...)
		path = ""
		if link != "" {
			rest, ok := strings.CutPrefix(link, "<")
			target, _, found := strings.Cut(rest, ">")
			if !ok || !found || !strings.HasSuffix(link, `rel="next"`) {
				t.Fatalf("Link %q", link)
			}
			path = target
		}
	}
	if strings.Join(seen, ",") != "latest,v1,v10,v2,v3" {
		t.Fatalf("paged tags %v", seen)
	}
	l, link = get("/v2/app/tags/list?n=0")
	if len(l.Tags) != 0 || link != "" || l.Tags == nil {
		t.Fatalf("n=0: %+v link %q", l, link)
	}
	l, _ = get("/v2/app/tags/list?last=v10")
	if strings.Join(l.Tags, ",") != "v2,v3" {
		t.Fatalf("last=v10: %v", l.Tags)
	}
	l, link = get("/v2/app/tags/list?n=5")
	if len(l.Tags) != 5 || link != "" {
		t.Fatalf("n equal to the count: %+v link %q", l, link)
	}
	e.do("GET", "/v2/app/tags/list?n=-1", nil).code(t, 400, "PAGINATION_NUMBER_INVALID")
	e.do("GET", "/v2/app/tags/list?n=abc", nil).code(t, 400, "PAGINATION_NUMBER_INVALID")
	e.do("GET", "/v2/ghost/tags/list", nil).code(t, 404, "NAME_UNKNOWN")

	// A repository that only received blobs lists no tags.
	e.pushBlob("blobonly", []byte("x"))
	l, _ = get("/v2/blobonly/tags/list")
	if l.Tags == nil || len(l.Tags) != 0 {
		t.Fatalf("tags of a blob-only repo: %+v", l)
	}
}

func referrersAPI(t *testing.T, e *env) {
	subject := e.image("app", []byte("layer"))
	sd := sum(subject)
	e.putManifest("app", sd, ociregistry.MediaTypeOCIManifest, subject).code(t, 201, "")

	artifact := func(artifactType, subj string, annotations string) []byte {
		return []byte(fmt.Sprintf(`{"schemaVersion":2,"mediaType":%q,"artifactType":%q,"config":{"mediaType":"application/vnd.oci.empty.v1+json","digest":"sha256:44136fa355b3678a1146ad16f7e8649e94fb4fc21fe77e8310c060f61caaff8a","size":2},"layers":[{"mediaType":"application/vnd.oci.empty.v1+json","digest":"sha256:44136fa355b3678a1146ad16f7e8649e94fb4fc21fe77e8310c060f61caaff8a","size":2}],"subject":{"mediaType":%q,"digest":%q,"size":%d}%s}`,
			ociregistry.MediaTypeOCIManifest, artifactType, ociregistry.MediaTypeOCIManifest, subj, len(subject), annotations))
	}
	sig := artifact("application/vnd.example.sig", sd, `,"annotations":{"org.example.key":"v"}`)
	sbom := artifact("application/vnd.example.sbom", sd, "")
	r := e.putManifest("app", sum(sig), ociregistry.MediaTypeOCIManifest, sig)
	r.code(t, 201, "")
	if r.Header.Get("OCI-Subject") != sd {
		t.Fatalf("OCI-Subject = %q", r.Header.Get("OCI-Subject"))
	}
	e.putManifest("app", sum(sbom), ociregistry.MediaTypeOCIManifest, sbom).code(t, 201, "")

	type index struct {
		SchemaVersion int                      `json:"schemaVersion"`
		MediaType     string                   `json:"mediaType"`
		Manifests     []ociregistry.Descriptor `json:"manifests"`
	}
	get := func(repo, subj, query string) (index, resp) {
		t.Helper()
		r := e.do("GET", "/v2/"+repo+"/referrers/"+subj+query, nil)
		r.code(t, 200, "")
		if r.Header.Get("Content-Type") != ociregistry.MediaTypeOCIIndex {
			t.Fatalf("referrers Content-Type %q", r.Header.Get("Content-Type"))
		}
		var ix index
		if err := json.Unmarshal(r.body, &ix); err != nil {
			t.Fatal(err)
		}
		return ix, r
	}
	ix, r := get("app", sd, "")
	if ix.SchemaVersion != 2 || ix.MediaType != ociregistry.MediaTypeOCIIndex || len(ix.Manifests) != 2 {
		t.Fatalf("referrers: %s", r.body)
	}
	if ix.Manifests[0].Digest != sum(sig) || ix.Manifests[0].ArtifactType != "application/vnd.example.sig" ||
		ix.Manifests[0].Size != int64(len(sig)) || ix.Manifests[0].Annotations["org.example.key"] != "v" {
		t.Fatalf("referrer descriptor: %+v", ix.Manifests[0])
	}
	if r.Header.Get("OCI-Filters-Applied") != "" {
		t.Fatal("filter header without a filter")
	}
	ix, r = get("app", sd, "?artifactType=application/vnd.example.sbom")
	if len(ix.Manifests) != 1 || ix.Manifests[0].Digest != sum(sbom) || r.Header.Get("OCI-Filters-Applied") != "artifactType" {
		t.Fatalf("filtered referrers: %s %v", r.body, r.Header)
	}

	// Never a 404: unknown subjects and repositories give an empty index.
	for _, c := range [][2]string{{"app", sum([]byte("none"))}, {"ghost", sd}, {"other", sd}} {
		if ix, _ := get(c[0], c[1], ""); len(ix.Manifests) != 0 {
			t.Fatalf("%v: %+v", c, ix)
		}
	}
	e.do("GET", "/v2/app/referrers/not-a-digest", nil).code(t, 400, "DIGEST_INVALID")

	// A subject need not exist when its referrer is pushed.
	orphan := artifact("application/vnd.example.sig", sum([]byte("never pushed")), "")
	e.putManifest("app", sum(orphan), ociregistry.MediaTypeOCIManifest, orphan).code(t, 201, "")
	if ix, _ := get("app", sum([]byte("never pushed")), ""); len(ix.Manifests) != 1 {
		t.Fatalf("referrers of a missing subject: %+v", ix)
	}

	// The tag fallback schema is an ordinary tag.
	tag := "sha256-" + strings.TrimPrefix(sd, "sha256:")
	fallback := fmt.Sprintf(`{"schemaVersion":2,"mediaType":%q,"manifests":[]}`, ociregistry.MediaTypeOCIIndex)
	e.putManifest("app", tag, ociregistry.MediaTypeOCIIndex, []byte(fallback)).code(t, 201, "")
	e.do("GET", "/v2/app/manifests/"+tag, nil).code(t, 200, "")
}

func namesAndReferences(t *testing.T, e *env) {
	e.do("POST", "/v2/Upper/blobs/uploads/", nil).code(t, 400, "NAME_INVALID")
	e.do("POST", "/v2/a//b/blobs/uploads/", nil).code(t, 400, "NAME_INVALID")
	e.do("POST", "/v2/-a/blobs/uploads/", nil).code(t, 400, "NAME_INVALID")
	e.do("POST", "/v2/a..b/blobs/uploads/", nil).code(t, 400, "NAME_INVALID")
	e.do("GET", "/v2/"+strings.Repeat("a", 256)+"/tags/list", nil).code(t, 400, "NAME_INVALID")
	e.do("GET", "/v2/app/blobs/not-a-digest", nil).code(t, 400, "DIGEST_INVALID")
	e.do("GET", "/v2/app/manifests/-bad", nil).code(t, 404, "MANIFEST_UNKNOWN")
	e.do("HEAD", "/v2/app/manifests/sha256:short", nil).code(t, 404, "")

	for _, name := range []string{"a", "a/b/c", "my-org/my.app_x/sub", "a__b", "a---b", strings.Repeat("a", 255)} {
		e.do("POST", "/v2/"+name+"/blobs/uploads/", nil).code(t, 202, "")
	}
	// Repository names may themselves contain the endpoint keywords.
	d := e.pushBlob("team/blobs/manifests", []byte("x"))
	e.do("HEAD", "/v2/team/blobs/manifests/blobs/"+d, nil).code(t, 200, "")
	m := e.image("team/tags", []byte("y"))
	e.putManifest("team/tags", "v1", ociregistry.MediaTypeOCIManifest, m).code(t, 201, "")
	e.do("GET", "/v2/team/tags/tags/list", nil).code(t, 200, "")
}

func deleteContent(t *testing.T, e *env) {
	layer := []byte("layer")
	m := e.image("app", layer)
	md := sum(m)
	e.putManifest("app", "v1", ociregistry.MediaTypeOCIManifest, m).code(t, 201, "")
	e.putManifest("app", "stable", ociregistry.MediaTypeOCIManifest, m).code(t, 201, "")
	layerDigest, configDigest := sum(layer), sum([]byte(`{"os":"linux"}`))

	// A blob a manifest of the repository names cannot be deleted, and stays pullable.
	r := e.do("DELETE", "/v2/app/blobs/"+layerDigest, nil)
	r.code(t, 409, "DENIED")
	if !strings.Contains(string(r.body), md) {
		t.Fatalf("the refusal does not name the manifest: %s", r.body)
	}
	e.do("GET", "/v2/app/blobs/"+layerDigest, nil).code(t, 200, "")

	// Deleting a tag leaves the manifest and the other tags.
	e.do("DELETE", "/v2/app/manifests/v1", nil).code(t, 202, "")
	e.do("GET", "/v2/app/manifests/v1", nil).code(t, 404, "MANIFEST_UNKNOWN")
	e.do("GET", "/v2/app/manifests/stable", nil).code(t, 200, "")
	e.do("GET", "/v2/app/manifests/"+md, nil).code(t, 200, "")
	e.do("DELETE", "/v2/app/manifests/v1", nil).code(t, 404, "MANIFEST_UNKNOWN")

	// Deleting by digest removes the manifest and every tag that points at it.
	e.do("DELETE", "/v2/app/manifests/"+md, nil).code(t, 202, "")
	e.do("HEAD", "/v2/app/manifests/"+md, nil).code(t, 404, "")
	e.do("GET", "/v2/app/manifests/stable", nil).code(t, 404, "MANIFEST_UNKNOWN")
	e.do("DELETE", "/v2/app/manifests/"+md, nil).code(t, 404, "MANIFEST_UNKNOWN")
	tags := e.do("GET", "/v2/app/tags/list", nil)
	tags.code(t, 200, "")
	if strings.Contains(string(tags.body), "stable") {
		t.Fatalf("a deleted tag is still listed: %s", tags.body)
	}
	e.do("DELETE", "/v2/ghost/manifests/v1", nil).code(t, 404, "NAME_UNKNOWN")
	e.do("DELETE", "/v2/app/manifests/-bad", nil).code(t, 404, "MANIFEST_UNKNOWN")

	// With the manifest gone the blobs can go, once each.
	e.do("DELETE", "/v2/app/blobs/"+layerDigest, nil).code(t, 202, "")
	e.do("GET", "/v2/app/blobs/"+layerDigest, nil).code(t, 404, "BLOB_UNKNOWN")
	e.do("DELETE", "/v2/app/blobs/"+layerDigest, nil).code(t, 404, "BLOB_UNKNOWN")
	e.do("DELETE", "/v2/app/blobs/"+configDigest, nil).code(t, 202, "")
	e.do("DELETE", "/v2/app/blobs/not-a-digest", nil).code(t, 400, "DIGEST_INVALID")

	// A manifest removed by digest is refused for good (until restored): the
	// same bytes would sit behind pins that were told they are gone.
	m = e.image("app", layer)
	e.putManifest("app", "v1", ociregistry.MediaTypeOCIManifest, m).code(t, 409, "DENIED")
	e.putManifest("app", md, ociregistry.MediaTypeOCIManifest, m).code(t, 409, "DENIED")
	e.do("GET", "/v2/app/manifests/v1", nil).code(t, 404, "MANIFEST_UNKNOWN")

	// A different image can take the tag.
	other := e.image("app", []byte("another layer"))
	e.putManifest("app", "v1", ociregistry.MediaTypeOCIManifest, other).code(t, 201, "")
	e.do("GET", "/v2/app/manifests/v1", nil).code(t, 200, "")
}

// removedManifestHidesItsBlobs checks a manifest removed by digest leaves no
// way to read its layers through the repository, while another manifest that
// names the same layer keeps it readable.
func removedManifestHidesItsBlobs(t *testing.T, e *env) {
	shared, own := []byte("shared layer"), []byte("own layer")
	first := e.image("app", shared, own)
	second := e.image("app", shared)
	e.putManifest("app", "one", ociregistry.MediaTypeOCIManifest, first).code(t, 201, "")
	e.putManifest("app", "two", ociregistry.MediaTypeOCIManifest, second).code(t, 201, "")

	e.do("DELETE", "/v2/app/manifests/"+sum(first), nil).code(t, 202, "")
	e.do("HEAD", "/v2/app/blobs/"+sum(own), nil).code(t, 404, "")
	e.do("GET", "/v2/app/blobs/"+sum(own), nil).code(t, 404, "BLOB_UNKNOWN")
	e.do("HEAD", "/v2/app/blobs/"+sum(shared), nil).code(t, 200, "")
	e.do("GET", "/v2/app/manifests/two", nil).code(t, 200, "")
	// A hidden blob cannot be mounted into another repository.
	e.do("POST", "/v2/elsewhere/blobs/uploads/?mount="+sum(own)+"&from=app", nil).code(t, 202, "")
	e.do("HEAD", "/v2/elsewhere/blobs/"+sum(own), nil).code(t, 404, "")
}

// removedManifestLeavesReferrers checks a removed referrer drops out of the
// referrers list and a removed subject has none.
func removedManifestLeavesReferrers(t *testing.T, e *env) {
	subject := e.image("app", []byte("subject layer"))
	sd := sum(subject)
	e.putManifest("app", "v1", ociregistry.MediaTypeOCIManifest, subject).code(t, 201, "")
	sig := []byte(fmt.Sprintf(`{"schemaVersion":2,"mediaType":%q,"artifactType":"application/vnd.example.sig","config":{"mediaType":"application/vnd.oci.empty.v1+json","digest":"sha256:44136fa355b3678a1146ad16f7e8649e94fb4fc21fe77e8310c060f61caaff8a","size":2},"layers":[{"mediaType":"application/vnd.oci.empty.v1+json","digest":"sha256:44136fa355b3678a1146ad16f7e8649e94fb4fc21fe77e8310c060f61caaff8a","size":2}],"subject":{"mediaType":%q,"digest":%q,"size":%d}}`,
		ociregistry.MediaTypeOCIManifest, ociregistry.MediaTypeOCIManifest, sd, len(subject)))
	e.putManifest("app", sum(sig), ociregistry.MediaTypeOCIManifest, sig).code(t, 201, "")
	listed := e.do("GET", "/v2/app/referrers/"+sd, nil)
	listed.code(t, 200, "")
	if !strings.Contains(string(listed.body), sum(sig)) {
		t.Fatalf("referrers before removal: %s", listed.body)
	}

	e.do("DELETE", "/v2/app/manifests/"+sd, nil).code(t, 202, "")
	listed = e.do("GET", "/v2/app/referrers/"+sd, nil)
	listed.code(t, 200, "")
	if strings.Contains(string(listed.body), sum(sig)) {
		t.Fatalf("a removed subject still lists referrers: %s", listed.body)
	}
}

// deleteIsPerRepository checks removal in one repository leaves the others'
// links to the same content alone.
func deleteIsPerRepository(t *testing.T, e *env) {
	layer := []byte("shared layer")
	for _, repo := range []string{"one", "two"} {
		m := e.image(repo, layer)
		e.putManifest(repo, "v1", ociregistry.MediaTypeOCIManifest, m).code(t, 201, "")
	}
	m := e.image("one", layer)
	e.do("DELETE", "/v2/one/manifests/"+sum(m), nil).code(t, 202, "")
	e.do("DELETE", "/v2/one/blobs/"+sum(layer), nil).code(t, 202, "")
	e.do("GET", "/v2/two/manifests/v1", nil).code(t, 200, "")
	g := e.do("GET", "/v2/two/blobs/"+sum(layer), nil)
	g.code(t, 200, "")
	if !bytes.Equal(g.body, layer) {
		t.Fatalf("blob of the other repository: %q", g.body)
	}
	// The other registry never held the content.
	e.do("DELETE", "/v2/two/manifests/v1", nil, "X-Registry", "b").code(t, 404, "NAME_UNKNOWN")
}

// deleteKeepsIndexConsistent checks a blob named only by a child manifest of
// an index is still protected while the child is linked.
func deleteKeepsIndexConsistent(t *testing.T, e *env) {
	child := e.image("app", []byte("child layer"))
	cd := sum(child)
	e.putManifest("app", cd, ociregistry.MediaTypeOCIManifest, child).code(t, 201, "")
	index := fmt.Sprintf(`{"schemaVersion":2,"mediaType":%q,"manifests":[{"mediaType":%q,"digest":%q,"size":%d}]}`,
		ociregistry.MediaTypeOCIIndex, ociregistry.MediaTypeOCIManifest, cd, len(child))
	e.putManifest("app", "multi", ociregistry.MediaTypeOCIIndex, []byte(index)).code(t, 201, "")
	e.do("DELETE", "/v2/app/blobs/"+sum([]byte("child layer")), nil).code(t, 409, "DENIED")
	e.do("DELETE", "/v2/app/manifests/multi", nil).code(t, 202, "")
	e.do("DELETE", "/v2/app/blobs/"+sum([]byte("child layer")), nil).code(t, 409, "DENIED")
	e.do("DELETE", "/v2/app/manifests/"+cd, nil).code(t, 202, "")
	e.do("DELETE", "/v2/app/blobs/"+sum([]byte("child layer")), nil).code(t, 202, "")
}

// concurrentChunk holds one PATCH open mid-body and checks a second PATCH is
// refused with the committed offset rather than interleaved.
func concurrentChunk(t *testing.T, e *env) {
	loc := start(t, e, "app")
	pr, pw := io.Pipe()
	done := make(chan resp, 1)
	go func() { done <- e.do("PATCH", loc, pr) }()
	if _, err := pw.Write([]byte("first")); err != nil {
		t.Fatal(err)
	}
	defer pw.Close() // never leave the first request hanging if the test fails
	// Give the first request time to reach the server and take the lease; a
	// second PATCH is then refused.
	time.Sleep(500 * time.Millisecond)
	second := e.do("PATCH", loc, strings.NewReader("second"))
	second.code(t, 416, "RANGE_INVALID")
	if second.Header.Get("Range") != "0-0" {
		t.Fatalf("Range during a held lease = %q, want the committed offset", second.Header.Get("Range"))
	}
	pw.Close()
	first := <-done
	first.code(t, 202, "")
	if first.Header.Get("Range") != "0-4" {
		t.Fatalf("first chunk Range %q", first.Header.Get("Range"))
	}
	e.do("PUT", loc+"?digest="+sum([]byte("first")), nil).code(t, 201, "")
}

func registryIsolation(t *testing.T, e *env) {
	data := []byte("tenant data")
	d := e.pushBlob("app", data)
	m := e.image("app", []byte("layer"))
	e.putManifest("app", "v1", ociregistry.MediaTypeOCIManifest, m).code(t, 201, "")

	e.do("HEAD", "/v2/app/blobs/"+d, nil, "X-Registry", "b").code(t, 404, "")
	e.do("GET", "/v2/app/manifests/v1", nil, "X-Registry", "b").code(t, 404, "NAME_UNKNOWN")
	e.do("GET", "/v2/app/tags/list", nil, "X-Registry", "b").code(t, 404, "NAME_UNKNOWN")
	e.do("POST", "/v2/app/blobs/uploads/?mount="+d, nil, "X-Registry", "b").code(t, 202, "")
	if r := e.do("PUT", "/v2/app/manifests/v1", bytes.NewReader(m), "X-Registry", "b", "Content-Type", ociregistry.MediaTypeOCIManifest); r.StatusCode != 400 {
		t.Fatalf("manifest push into another registry referencing foreign blobs = %d, want 400", r.StatusCode)
	}
	before := e.blobs.Len()
	e.do("POST", "/v2/app/blobs/uploads/?digest="+d, bytes.NewReader(data), "X-Registry", "b").code(t, 201, "")
	if e.blobs.Len() != before+1 {
		t.Fatalf("the same bytes in another registry must be stored separately: %d -> %d objects", before, e.blobs.Len())
	}
}
