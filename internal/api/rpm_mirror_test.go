package api

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/ratelimit"
	"github.com/kurra-dev/kurra/internal/rbac/rbactest"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/storage/memstore"
	"github.com/kurra-dev/kurra/internal/storage/storagetest"
	"github.com/kurra-dev/kurra/internal/tenancy"
	"github.com/kurra-dev/kurra/internal/upstreamcred"
)

const (
	rpmBashPath    = "Packages/b/bash-5.2-1.x86_64.rpm"
	rpmEvilPath    = "Packages/e/evil-1-1.noarch.rpm"
	rpmRenamerPath = "Packages/r/renamer-1-1.noarch.rpm"
	// rpmDisguisedPath is named like a harmless package; the repository's
	// package listing says it is acme-agent.
	rpmDisguisedPath = "Packages/x/innocent-1-1.noarch.rpm"
	rpmSimplePath    = "repodata/other.xml.gz"
)

// rpmPrimaryXML lists five packages: bash, one that provides acme-agent, one
// that obsoletes acme-old, one whose own name is acme-agent under another
// file name, and one with an unremarkable name.
const rpmPrimaryXML = `<?xml version="1.0" encoding="UTF-8"?>
<metadata xmlns="http://linux.duke.edu/metadata/common" xmlns:rpm="http://linux.duke.edu/metadata/rpm" packages="4">
<package type="rpm"><name>bash</name><location href="` + rpmBashPath + `"/>
<format><rpm:provides><rpm:entry name="bash"/></rpm:provides></format></package>
<package type="rpm"><name>evil</name><location href="` + rpmEvilPath + `"/>
<format><rpm:provides><rpm:entry name="evil"/><rpm:entry name="acme-agent"/></rpm:provides></format></package>
<package type="rpm"><name>renamer</name><location href="` + rpmRenamerPath + `"/>
<format><rpm:obsoletes><rpm:entry name="acme-old"/></rpm:obsoletes></format></package>
<package type="rpm"><name>acme-agent</name><location href="` + rpmDisguisedPath + `"/>
<format></format></package>
</metadata>`

func gzipBytes(t *testing.T, s string) []byte {
	t.Helper()
	var buf bytes.Buffer
	w := gzip.NewWriter(&buf)
	_, _ = w.Write([]byte(s))
	_ = w.Close()
	return buf.Bytes()
}

// fakeRPMUpstream is a yum repository: repomd.xml naming a checksum-named
// primary file, a mutable other.xml.gz, and five packages whose bytes carry
// the upstream's name.
type fakeRPMUpstream struct {
	name string
	srv  *httptest.Server

	mu         sync.Mutex
	files      map[string][]byte
	auths      []string
	paths      []string
	hits       atomic.Int32
	status     atomic.Int32
	retryAfter atomic.Int32
	primary    string
}

func newFakeRPMUpstream(t *testing.T, name string) *fakeRPMUpstream {
	t.Helper()
	u := &fakeRPMUpstream{name: name, files: map[string][]byte{}}
	primary := gzipBytes(t, rpmPrimaryXML)
	sum := sha256.Sum256(primary)
	u.primary = "repodata/" + hex.EncodeToString(sum[:]) + "-primary.xml.gz"
	u.files[u.primary] = primary
	u.files["repodata/repomd.xml"] = []byte(`<?xml version="1.0"?><repomd xmlns="http://linux.duke.edu/metadata/repo"><revision>` + name + `</revision>` +
		`<data type="primary"><location href="` + u.primary + `"/></data></repomd>`)
	u.files["repodata/repomd.xml.asc"] = []byte("signature-" + name)
	u.files["repodata/repomd.xml.key"] = []byte("key-" + name)
	u.files[rpmSimplePath] = []byte("other-1-" + name)
	for _, p := range []string{rpmBashPath, rpmEvilPath, rpmRenamerPath, rpmDisguisedPath} {
		u.files[p] = []byte(name + ":" + p)
	}
	t.Cleanup(registry.ForgetIndexMemos)
	u.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u.hits.Add(1)
		u.mu.Lock()
		u.auths = append(u.auths, r.Header.Get("Authorization"))
		u.paths = append(u.paths, r.URL.Path)
		body, ok := u.files[strings.TrimPrefix(r.URL.Path, "/")]
		u.mu.Unlock()
		if s := int(u.status.Load()); s != 0 {
			if ra := u.retryAfter.Load(); ra != 0 {
				w.Header().Set("Retry-After", fmt.Sprint(ra))
			}
			w.WriteHeader(s)
			return
		}
		if !ok {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write(body)
	}))
	t.Cleanup(u.srv.Close)
	return u
}

// resetRPMDenyIndex forgets the denied-file sets, which are keyed by registry
// id and so would carry over between tests that reuse ids.
func resetRPMDenyIndex() {
	rpmDenyIndex.mu.Lock()
	defer rpmDenyIndex.mu.Unlock()
	rpmDenyIndex.entries = map[string]rpmDenyEntry{}
}

func (u *fakeRPMUpstream) set(path string, body []byte) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.files[path] = body
}

func (u *fakeRPMUpstream) sawAuth() []string {
	u.mu.Lock()
	defer u.mu.Unlock()
	return append([]string(nil), u.auths...)
}

func (u *fakeRPMUpstream) sawPaths() []string {
	u.mu.Lock()
	defer u.mu.Unlock()
	return append([]string(nil), u.paths...)
}

func (u *fakeRPMUpstream) body(path string) string {
	u.mu.Lock()
	defer u.mu.Unlock()
	return string(u.files[path])
}

// rpmMirrorEnv is tenant t1 with two RPM mirrors of different upstreams and
// credentials.
type rpmMirrorEnv struct {
	deps     Deps
	store    *fakeRegistryStore
	storage  *memstore.Store
	resolver *registries.Resolver
	creds    *fakeUpstreamCreds
	a, b     *fakeRPMUpstream
	regA     registries.Registry
	regB     registries.Registry
}

func newRPMMirrorEnv(t *testing.T) *rpmMirrorEnv {
	t.Helper()
	env := &rpmMirrorEnv{
		store:   newFakeRegistryStore(),
		storage: memstore.New(),
		creds:   &fakeUpstreamCreds{},
		a:       newFakeRPMUpstream(t, "a"),
		b:       newFakeRPMUpstream(t, "b"),
	}
	resetRPMDenyIndex()
	env.creds.put("t1", "cred-a", "bearer", "secret-a")
	env.creds.put("t1", "cred-b", "bearer", "secret-b")
	create := func(r registries.Registry) registries.Registry {
		out, err := env.store.Create(context.Background(), r)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	env.regA = create(registries.Registry{TenantID: "t1", Ecosystem: ecosystem.RPM, Kind: registries.KindMirror, Slug: "mirror-a", DisplayName: "a", UpstreamURL: env.a.srv.URL + "/", UpstreamCredentialID: "cred-a"})
	env.regB = create(registries.Registry{TenantID: "t1", Ecosystem: ecosystem.RPM, Kind: registries.KindMirror, Slug: "mirror-b", DisplayName: "b", UpstreamURL: env.b.srv.URL, UpstreamCredentialID: "cred-b"})
	env.resolver = registries.NewResolver(env.store, registries.WithResolverTTL(time.Hour))

	gw := cache.New(storagetest.Shared{Store: env.storage})
	gw.UpstreamCredentials = env.creds
	env.deps = Deps{
		Gateway: gw,
		Tokens: &fakeOCITokenStore{
			validToken: "kurra_test",
			principal:  auth.Principal{TenantID: "t1", OrganizationID: "o1", Role: tenancy.RolePublisher, RoleID: string(tenancy.RolePublisher)},
		},
		PermissionResolver:   NewPermissionResolver(rbactest.NewStore(), nil),
		Usage:                &fakeOCIUsageStore{},
		RateLimitTokens:      ratelimit.NewTokenBucket(),
		RateLimitConcurrency: ratelimit.NewConcurrencyLimiter(),
		RegistryResolver:     env.resolver,
	}
	return env
}

func (e *rpmMirrorEnv) do(method, path string, headers ...string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, nil)
	req.SetBasicAuth("kurra", "kurra_test")
	for i := 0; i+1 < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	rec := httptest.NewRecorder()
	NewRouter(e.deps).ServeHTTP(rec, req)
	return rec
}

func (e *rpmMirrorEnv) get(path string) *httptest.ResponseRecorder {
	return e.do(http.MethodGet, path)
}

func rpmMirrorURLs(slug string, up *fakeRPMUpstream) []string {
	base := "/rpm/" + slug + "/"
	return []string{
		base + "repodata/repomd.xml", base + "repodata/repomd.xml.asc", base + "repodata/repomd.xml.key",
		base + up.primary, base + rpmSimplePath, base + rpmBashPath,
	}
}

func rpmDenyEnv(t *testing.T, denied ...string) (*rpmMirrorEnv, *fakeMirrorDenier) {
	t.Helper()
	env := newRPMMirrorEnv(t)
	den := &fakeMirrorDenier{}
	den.setDenied(denied...)
	env.deps.MirrorDenier = den
	return env, den
}

// Two mirrors of one tenant fetch from their own upstream with their own
// credential, and every file is the upstream's own bytes.
func TestRPMMirrors_AreIndependent(t *testing.T) {
	env := newRPMMirrorEnv(t)
	for _, tc := range []struct {
		slug string
		up   *fakeRPMUpstream
		auth string
	}{
		{"mirror-a", env.a, "Bearer secret-a"},
		{"mirror-b", env.b, "Bearer secret-b"},
	} {
		for _, p := range rpmMirrorURLs(tc.slug, tc.up) {
			rec := env.get(p)
			if rec.Code != http.StatusOK {
				t.Fatalf("GET %s: status = %d, body = %q", p, rec.Code, rec.Body.String())
			}
			rel := strings.TrimPrefix(p, "/rpm/"+tc.slug+"/")
			if rec.Body.String() != tc.up.body(rel) {
				t.Fatalf("GET %s: body differs from the upstream's bytes", p)
			}
		}
		for _, got := range tc.up.sawAuth() {
			if got != tc.auth {
				t.Fatalf("%s upstream saw Authorization %q, want %q", tc.slug, got, tc.auth)
			}
		}
	}
}

// Repository metadata is relayed byte for byte, including the signature a
// client verifies.
func TestRPMMirror_RepomdIsRelayedUnchanged(t *testing.T) {
	env := newRPMMirrorEnv(t)
	for _, p := range []string{"repodata/repomd.xml", "repodata/repomd.xml.asc", "repodata/repomd.xml.key"} {
		rec := env.get("/rpm/mirror-a/" + p)
		if rec.Code != http.StatusOK || rec.Body.String() != env.a.body(p) {
			t.Fatalf("%s: status = %d, body = %q", p, rec.Code, rec.Body.String())
		}
	}
}

// Cached files are stored under the registry's own prefix, so removing the
// registry removes its cache, and a second request is a cache hit.
// rpmListBash makes the upstream's primary metadata list bash's package file
// with the SHA-256 listed, and its repomd.xml list the checksum of that
// primary file as stored.
func rpmListBash(t *testing.T, u *fakeRPMUpstream, listed string) {
	t.Helper()
	xml := strings.Replace(rpmPrimaryXML, "<name>bash</name>", `<name>bash</name><checksum type="sha256" pkgid="YES">`+listed+`</checksum>`, 1)
	primary := gzipBytes(t, xml)
	sum := sha256.Sum256(primary)
	name := "repodata/" + hex.EncodeToString(sum[:]) + "-primary.xml.gz"
	u.mu.Lock()
	delete(u.files, u.primary)
	u.primary = name
	u.files[name] = primary
	u.files["repodata/repomd.xml"] = []byte(`<?xml version="1.0"?><repomd xmlns="http://linux.duke.edu/metadata/repo"><revision>` + u.name + `</revision>` +
		`<data type="primary"><checksum type="sha256">` + hex.EncodeToString(sum[:]) + `</checksum><location href="` + name + `"/></data></repomd>`)
	u.mu.Unlock()
}

func rpmBashSHA256(u *fakeRPMUpstream) string {
	sum := sha256.Sum256([]byte(u.body(rpmBashPath)))
	return hex.EncodeToString(sum[:])
}

// A package is held to the checksum the repository's primary metadata lists
// for it: one that is not those bytes is refused and nothing is stored, with or
// without signing keys registered on the mirror.
func TestRPMMirror_RefusesAPackageThatIsNotTheListedChecksum(t *testing.T) {
	env := newRPMMirrorEnv(t)
	rpmListBash(t, env.a, strings.Repeat("0", 64))
	for i := 0; i < 2; i++ {
		if rec := env.get("/rpm/mirror-a/" + rpmBashPath); rec.Code != http.StatusBadGateway {
			t.Fatalf("download %d: status = %d, want 502; body = %q", i, rec.Code, rec.Body.String())
		}
	}
	if n := env.storage.Len(); n != 0 {
		t.Fatalf("store holds %d objects after a refused package, want none", n)
	}
}

// A package that is what the repository lists is served and stored as before,
// and one the repository lists no checksum for is served too.
func TestRPMMirror_ServesAPackageThatIsTheListedChecksum(t *testing.T) {
	env := newRPMMirrorEnv(t)
	rpmListBash(t, env.a, rpmBashSHA256(env.a))
	rec := env.get("/rpm/mirror-a/" + rpmBashPath)
	if rec.Code != http.StatusOK || rec.Body.String() != env.a.body(rpmBashPath) {
		t.Fatalf("status = %d", rec.Code)
	}
	if rec := env.get("/rpm/mirror-a/" + rpmEvilPath); rec.Code != http.StatusOK {
		t.Fatalf("a package listed with no checksum: status = %d, want 200", rec.Code)
	}
	if n := env.storage.Len(); n != 2 {
		t.Fatalf("store holds %d objects, want the two packages", n)
	}
}

// A repository whose primary metadata cannot be read while the package is asked
// for does not let the package through unchecked.
func TestRPMMirror_RefusesAPackageWhenThePrimaryMetadataCannotBeRead(t *testing.T) {
	env := newRPMMirrorEnv(t)
	rpmListBash(t, env.a, rpmBashSHA256(env.a))
	env.a.mu.Lock()
	delete(env.a.files, env.a.primary)
	env.a.mu.Unlock()
	if rec := env.get("/rpm/mirror-a/" + rpmBashPath); rec.Code != http.StatusBadGateway {
		t.Fatalf("status = %d, want 502", rec.Code)
	}
	if n := env.storage.Len(); n != 0 {
		t.Fatalf("store holds %d objects, want none", n)
	}
}

func TestRPMMirror_FilesAreStoredUnderTheRegistryPrefix(t *testing.T) {
	env := newRPMMirrorEnv(t)
	for i := 0; i < 2; i++ {
		for _, p := range []string{env.a.primary, rpmBashPath} {
			if rec := env.get("/rpm/mirror-a/" + p); rec.Code != http.StatusOK {
				t.Fatalf("%s %d: status = %d", p, i, rec.Code)
			}
		}
	}
	// The two files, and repomd.xml and the primary file read for the package's
	// checksum; the second round is cache hits.
	if n := env.a.hits.Load(); n != 4 {
		t.Fatalf("upstream hits = %d, want 4", n)
	}
	page, err := env.storage.ListPrefix(context.Background(), registries.StoragePrefix(env.regA.ID), "", 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Objects) != 2 || env.storage.Len() != 2 {
		t.Fatalf("objects under the registry prefix = %v, store holds %d, want the two files", page.Objects, env.storage.Len())
	}
	// A different mirror of the same tenant does not share the copy.
	env.b.srv.Close()
	if rec := env.get("/rpm/mirror-b/" + rpmBashPath); rec.Code != http.StatusBadGateway {
		t.Fatalf("mirror-b: status = %d, want 502 (not mirror-a's copy)", rec.Code)
	}
}

// A checksum-named file is cached only when its bytes hash to its name.
func TestRPMMirror_ChecksumNamedFileMustMatchItsName(t *testing.T) {
	env := newRPMMirrorEnv(t)
	env.a.set(env.a.primary, []byte("tampered"))
	if rec := env.get("/rpm/mirror-a/" + env.a.primary); rec.Code != http.StatusBadGateway {
		t.Fatalf("status = %d, want 502", rec.Code)
	}
	if env.storage.Len() != 0 {
		t.Fatalf("%d objects stored for bytes that do not match their name", env.storage.Len())
	}
}

// A repodata file with no checksum in its name changes in place, so it is
// never cached for good: the next request sees the new bytes.
func TestRPMMirror_UnnamedByChecksumIsLive(t *testing.T) {
	env := newRPMMirrorEnv(t)
	p := "/rpm/mirror-a/" + rpmSimplePath
	if rec := env.get(p); rec.Body.String() != "other-1-a" {
		t.Fatalf("first body = %q", rec.Body.String())
	}
	env.a.set(rpmSimplePath, []byte("other-2-a"))
	if rec := env.get(p); rec.Code != http.StatusOK || rec.Body.String() != "other-2-a" {
		t.Fatalf("second: status = %d, body = %q, want the new bytes", rec.Code, rec.Body.String())
	}
	if env.storage.Len() != 0 {
		t.Fatalf("%d objects stored for a mutable file", env.storage.Len())
	}
}

// When the upstream is down, the last good repomd.xml and its signature are
// served, marked stale, and a file never fetched is a 502.
func TestRPMMirror_RepodataIsServedStale(t *testing.T) {
	env := newRPMMirrorEnv(t)
	paths := []string{"repodata/repomd.xml", "repodata/repomd.xml.asc", rpmSimplePath}
	for _, p := range paths {
		if rec := env.get("/rpm/mirror-a/" + p); rec.Code != http.StatusOK {
			t.Fatalf("%s: status = %d", p, rec.Code)
		}
	}
	env.a.srv.Close()
	for _, p := range paths {
		rec := env.get("/rpm/mirror-a/" + p)
		if rec.Code != http.StatusOK || rec.Header().Get("X-Kurra-Stale") != "true" || rec.Body.String() != env.a.body(p) {
			t.Fatalf("%s: status = %d, stale = %q, want a stale 200", p, rec.Code, rec.Header().Get("X-Kurra-Stale"))
		}
	}
	if rec := env.get("/rpm/mirror-a/repodata/other-never.xml.gz"); rec.Code != http.StatusBadGateway {
		t.Fatalf("never fetched: status = %d, want 502", rec.Code)
	}
}

// A throttling upstream is answered with its Retry-After, and a stale copy
// is preferred when there is one.
func TestRPMMirror_ThrottlingUpstream(t *testing.T) {
	env := newRPMMirrorEnv(t)
	env.a.status.Store(http.StatusTooManyRequests)
	env.a.retryAfter.Store(30)
	rec := env.get("/rpm/mirror-a/repodata/repomd.xml")
	if rec.Code != http.StatusTooManyRequests || rec.Header().Get("Retry-After") == "" {
		t.Fatalf("status = %d, Retry-After = %q", rec.Code, rec.Header().Get("Retry-After"))
	}
	before := env.a.hits.Load()
	if rec := env.get("/rpm/mirror-a/repodata/repomd.xml"); rec.Code != http.StatusTooManyRequests {
		t.Fatalf("second status = %d", rec.Code)
	}
	if env.a.hits.Load() != before {
		t.Fatal("the upstream was contacted again inside its backoff window")
	}
}

func TestRPMMirror_UpstreamStatusMapping(t *testing.T) {
	env := newRPMMirrorEnv(t)
	for _, p := range []string{"repodata/missing-primary.xml.gz", "repodata/repomd.xml.asc.missing", "Packages/m/missing-1-1.noarch.rpm"} {
		if rec := env.get("/rpm/mirror-a/" + p); rec.Code != http.StatusNotFound {
			t.Fatalf("%s: status = %d, want 404", p, rec.Code)
		}
	}
	env.a.mu.Lock()
	delete(env.a.files, "repodata/repomd.xml.key")
	env.a.mu.Unlock()
	if rec := env.get("/rpm/mirror-a/repodata/repomd.xml.key"); rec.Code != http.StatusNotFound {
		t.Fatalf("missing key: status = %d, want 404", rec.Code)
	}
	// The upstream refusing kurra's credential is not the client's token
	// being refused.
	for _, status := range []int{http.StatusUnauthorized, http.StatusForbidden} {
		env.a.status.Store(int32(status))
		for _, p := range []string{"repodata/repomd.xml", "repodata/repomd.xml.asc", rpmBashPath} {
			if rec := env.get("/rpm/mirror-a/" + p); rec.Code != http.StatusBadGateway {
				t.Fatalf("upstream %d on %s: status = %d, want 502", status, p, rec.Code)
			}
		}
	}
}

func TestRPMMirror_UnknownRoutesAndBadPaths(t *testing.T) {
	env := newRPMMirrorEnv(t)
	for path, want := range map[string]int{
		"/rpm/mirror-a/media.1/media":                   http.StatusNotFound,
		"/rpm/mirror-a/repodata":                        http.StatusNotFound,
		"/rpm/mirror-a/repodata/sub/file.xml":           http.StatusNotFound,
		"/rpm/mirror-a/Packages/readme.txt":             http.StatusNotFound,
		"/rpm/mirror-a/Packages/a..b/x.rpm":             http.StatusBadRequest,
		"/rpm/mirror-a/Packages/a%25b/x.rpm":            http.StatusBadRequest,
		"/rpm/mirror-a/Packages/a%5cb/x.rpm":            http.StatusBadRequest,
		"/rpm/mirror-a/Packages/a%20b/x-1-1.noarch.rpm": http.StatusBadRequest,
	} {
		if rec := env.get(path); rec.Code != want {
			t.Errorf("GET %s: status = %d, want %d", path, rec.Code, want)
		}
	}
	if n := env.a.hits.Load(); n != 0 {
		t.Fatalf("%d requests reached the upstream", n)
	}
}

// A package or a checksum-named file is not fetched into the cache to answer a
// HEAD, so that is a 405; the live-proxied metadata answers HEAD with the
// headers of the GET and no body.
func TestRPMMirror_HeadOnlyForLiveMetadata(t *testing.T) {
	env := newRPMMirrorEnv(t)
	if rec := env.do(http.MethodHead, "/rpm/mirror-a/"+rpmBashPath); rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("HEAD package: status = %d, want 405", rec.Code)
	}
	get := env.get("/rpm/mirror-a/repodata/repomd.xml")
	rec := env.do(http.MethodHead, "/rpm/mirror-a/repodata/repomd.xml")
	if rec.Code != http.StatusOK || rec.Body.Len() != 0 {
		t.Fatalf("HEAD repomd.xml: status = %d, body %d bytes", rec.Code, rec.Body.Len())
	}
	if rec.Header().Get("ETag") == "" || rec.Header().Get("ETag") != get.Header().Get("ETag") {
		t.Errorf("HEAD ETag = %q, GET ETag = %q", rec.Header().Get("ETag"), get.Header().Get("ETag"))
	}
	if rec.Header().Get("Content-Length") != strconv.Itoa(get.Body.Len()) {
		t.Errorf("HEAD Content-Length = %q, GET body is %d bytes", rec.Header().Get("Content-Length"), get.Body.Len())
	}
}

// repomd.xml revalidates with its ETag (a 304 without a body) and answers a
// Range with the slice; metalink and mirrorlist are not served.
func TestRPMMirror_MetadataValidatorsAndRange(t *testing.T) {
	env := newRPMMirrorEnv(t)
	get := env.get("/rpm/mirror-a/repodata/repomd.xml")
	etag := get.Header().Get("ETag")
	if get.Code != http.StatusOK || etag == "" {
		t.Fatalf("GET repomd.xml: status = %d, ETag %q", get.Code, etag)
	}

	if rec := env.do(http.MethodGet, "/rpm/mirror-a/repodata/repomd.xml", "If-None-Match", etag); rec.Code != http.StatusNotModified || rec.Body.Len() != 0 {
		t.Fatalf("If-None-Match: status = %d, body %d bytes, want an empty 304", rec.Code, rec.Body.Len())
	}

	rec := env.do(http.MethodGet, "/rpm/mirror-a/repodata/repomd.xml", "Range", "bytes=0-4")
	if rec.Code != http.StatusPartialContent || rec.Body.String() != get.Body.String()[:5] {
		t.Fatalf("Range: status = %d, body %q", rec.Code, rec.Body.String())
	}

	for _, path := range []string{"/rpm/mirror-a/metalink", "/rpm/mirror-a/mirrorlist", "/rpm/mirror-a/repodata/repomd.xml.metalink"} {
		if rec := env.get(path); rec.Code != http.StatusNotFound {
			t.Errorf("GET %s: status = %d, want 404", path, rec.Code)
		}
	}
}

func TestRPMMirror_RemovedMirrorIs404(t *testing.T) {
	env := newRPMMirrorEnv(t)
	if rec := env.get("/rpm/mirror-a/" + rpmBashPath); rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	removed, err := env.store.Remove(context.Background(), "t1", env.regA.ID)
	if err != nil {
		t.Fatal(err)
	}
	env.resolver.Invalidate(removed)

	before := env.a.hits.Load()
	for _, p := range rpmMirrorURLs("mirror-a", env.a) {
		if rec := env.get(p); rec.Code != http.StatusNotFound {
			t.Fatalf("GET %s: status = %d, want 404", p, rec.Code)
		}
	}
	if env.a.hits.Load() != before {
		t.Fatal("a removed mirror still contacted its upstream")
	}
	if rec := env.get("/rpm/mirror-b/repodata/repomd.xml"); rec.Code != http.StatusOK {
		t.Fatalf("mirror-b: status = %d", rec.Code)
	}
}

// A mirror whose credential cannot be resolved fails closed: no anonymous
// request reaches its upstream, on any route, cached or not.
func TestRPMMirror_UnresolvableCredentialFailsClosed(t *testing.T) {
	env := newRPMMirrorEnv(t)
	env.creds.creds = map[string]upstreamcred.Resolved{}
	env.creds.put("t2", "cred-a", "bearer", "secret-a")

	for _, p := range rpmMirrorURLs("mirror-a", env.a) {
		if rec := env.get(p); rec.Code != http.StatusBadGateway {
			t.Fatalf("GET %s: status = %d, want 502", p, rec.Code)
		}
	}
	if env.a.hits.Load() != 0 {
		t.Fatalf("%d requests reached the upstream without its credential", env.a.hits.Load())
	}
}

// A mirror with no credential fetches anonymously: no Authorization header
// reaches the upstream, not even the client's own token.
func TestRPMMirror_NoCredentialIsAnonymous(t *testing.T) {
	env := newRPMMirrorEnv(t)
	anon, err := env.store.Create(context.Background(), registries.Registry{TenantID: "t1", Ecosystem: ecosystem.RPM, Kind: registries.KindMirror, Slug: "anon", DisplayName: "anon", UpstreamURL: env.a.srv.URL})
	if err != nil {
		t.Fatal(err)
	}
	_ = anon
	for _, p := range rpmMirrorURLs("anon", env.a) {
		if rec := env.get(p); rec.Code != http.StatusOK {
			t.Fatalf("GET %s: status = %d", p, rec.Code)
		}
	}
	for _, got := range env.a.sawAuth() {
		if got != "" {
			t.Fatalf("upstream saw Authorization %q", got)
		}
	}
}

func TestRPMMirror_NoUpstreamIs502(t *testing.T) {
	env := newRPMMirrorEnv(t)
	if _, err := env.store.Create(context.Background(), registries.Registry{TenantID: "t1", Ecosystem: ecosystem.RPM, Kind: registries.KindMirror, Slug: "empty", DisplayName: "empty"}); err != nil {
		t.Fatal(err)
	}
	if rec := env.get("/rpm/empty/repodata/repomd.xml"); rec.Code != http.StatusBadGateway {
		t.Fatalf("status = %d, want 502", rec.Code)
	}
}

func TestRPMMirror_OtherTenantsRegistryIs404(t *testing.T) {
	env := newRPMMirrorEnv(t)
	if _, err := env.store.Create(context.Background(), registries.Registry{TenantID: "t2", Ecosystem: ecosystem.RPM, Kind: registries.KindMirror, Slug: "theirs", DisplayName: "theirs", UpstreamURL: env.a.srv.URL}); err != nil {
		t.Fatal(err)
	}
	before := env.a.hits.Load()
	if rec := env.get("/rpm/theirs/repodata/repomd.xml"); rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", rec.Code)
	}
	if env.a.hits.Load() != before {
		t.Fatal("another tenant's mirror was fetched through")
	}
}

// A tenant that disabled RPM gets a 403 on repository metadata, as it does on
// packages.
func TestRPMMirror_DisabledEcosystemIs403OnMetadata(t *testing.T) {
	env := newRPMMirrorEnv(t)
	env.deps.Gateway.Settings = fakeSettingsResolver{settings: map[string]any{"disabled_ecosystems": []any{"rpm"}}}
	for _, p := range rpmMirrorURLs("mirror-a", env.a) {
		if rec := env.get(p); rec.Code != http.StatusForbidden {
			t.Fatalf("GET %s: status = %d, want 403", p, rec.Code)
		}
	}
	if env.a.hits.Load() != 0 {
		t.Fatal("a disabled ecosystem reached the upstream")
	}
}

// A package whose file name carries a denied name is a 403 without any
// request to the upstream, also when a copy is cached, and the repository
// metadata stays untouched.
func TestRPMMirrorDeny_RefusesAPackageByFileName(t *testing.T) {
	env, den := rpmDenyEnv(t)
	if rec := env.get("/rpm/mirror-a/" + rpmBashPath); rec.Code != http.StatusOK {
		t.Fatalf("before: status = %d", rec.Code)
	}
	den.setDenied("bash")
	before := env.a.hits.Load()
	rec := env.get("/rpm/mirror-a/" + rpmBashPath)
	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "reserved") {
		t.Fatalf("denied: status = %d, body = %q", rec.Code, rec.Body.String())
	}
	if env.a.hits.Load() != before {
		t.Fatal("a denied package reached the upstream")
	}
	// Repository metadata is not filtered.
	for _, p := range []string{"repodata/repomd.xml", env.a.primary} {
		if rec := env.get("/rpm/mirror-a/" + p); rec.Code != http.StatusOK || rec.Body.String() != env.a.body(p) {
			t.Fatalf("%s: status = %d, want the upstream's bytes", p, rec.Code)
		}
	}
	// The lookup is for the package name of the file, for this tenant.
	var found bool
	for _, c := range den.calls {
		if c.name == "bash" && c.tenantID == "t1" && c.ecosystem == string(ecosystem.RPM) {
			found = true
		}
	}
	if !found {
		t.Fatalf("calls = %+v", den.calls)
	}
}

// A package that provides or obsoletes a denied name, or whose header name
// differs from its file name, is refused using the repository's own package
// listing.
func TestRPMMirrorDeny_UsesTheRepositoryListing(t *testing.T) {
	env, _ := rpmDenyEnv(t, "acme-agent", "acme-old")
	for _, p := range []string{rpmEvilPath, rpmRenamerPath, rpmDisguisedPath} {
		rec := env.get("/rpm/mirror-a/" + p)
		if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "reserved") {
			t.Fatalf("%s: status = %d, body = %q, want a 403", p, rec.Code, rec.Body.String())
		}
	}
	if rec := env.get("/rpm/mirror-a/" + rpmBashPath); rec.Code != http.StatusOK {
		t.Fatalf("an unrelated package: status = %d", rec.Code)
	}
	for _, p := range env.a.sawPaths() {
		if strings.HasSuffix(p, ".rpm") && p != "/"+rpmBashPath {
			t.Fatalf("denied package %s reached the upstream", p)
		}
	}
	if env.storage.Len() != 2 { // the primary file and bash
		t.Fatalf("store holds %d objects, want the primary file and bash", env.storage.Len())
	}
}

// The listing check gives the same answers with a denier that decides a whole
// list at once.
func TestRPMMirrorDeny_BulkFilter(t *testing.T) {
	env, den := rpmDenyEnv(t, "acme-agent")
	env.deps.MirrorDenier = rpmBulkDenier{den}
	if rec := env.get("/rpm/mirror-a/" + rpmEvilPath); rec.Code != http.StatusForbidden {
		t.Fatalf("provider: status = %d, want 403", rec.Code)
	}
	if rec := env.get("/rpm/mirror-a/" + rpmBashPath); rec.Code != http.StatusOK {
		t.Fatalf("bash: status = %d, want 200", rec.Code)
	}
}

// A package cached before its name was reserved is refused too.
func TestRPMMirrorDeny_BlocksACachedProvider(t *testing.T) {
	env, den := rpmDenyEnv(t)
	if rec := env.get("/rpm/mirror-a/" + rpmEvilPath); rec.Code != http.StatusOK {
		t.Fatalf("before: status = %d", rec.Code)
	}
	den.setDenied("acme-agent")
	resetRPMDenyIndex() // let the reservation show now instead of after its TTL
	if rec := env.get("/rpm/mirror-a/" + rpmEvilPath); rec.Code != http.StatusForbidden {
		t.Fatalf("after: status = %d, want 403", rec.Code)
	}
}

// rpmBulkDenier is a fakeMirrorDenier that also decides a whole list of names
// at once, as reservations.Denier does; no denied name means a nil predicate.
type rpmBulkDenier struct{ *fakeMirrorDenier }

func (b rpmBulkDenier) MirrorDenyFilter(_ context.Context, _ string, _ ecosystem.Ecosystem, _ registries.Addressing) (func(string) bool, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(b.denied) == 0 {
		return nil, nil
	}
	denied := b.denied
	return func(name string) bool { return denied[name] }, nil
}

// With nothing denied the repository's listing is not read for the denial: the
// only reads of it are the one the package's checksum comes from, repomd.xml
// and the primary metadata once each.
func TestRPMMirrorDeny_NothingDeniedReadsNoListing(t *testing.T) {
	env, den := rpmDenyEnv(t)
	env.deps.MirrorDenier = rpmBulkDenier{den}
	if rec := env.get("/rpm/mirror-a/" + rpmEvilPath); rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	reads := map[string]int{}
	for _, p := range env.a.sawPaths() {
		if strings.HasPrefix(p, "/repodata/") {
			reads[p]++
		}
	}
	if len(reads) != 2 || reads["/repodata/repomd.xml"] != 1 || reads["/"+env.a.primary] != 1 {
		t.Fatalf("reads of the repository's listing = %v, want repomd.xml and the primary file once each", reads)
	}
}

func TestRPMMirrorDeny_LookupFailureIs502(t *testing.T) {
	env, den := rpmDenyEnv(t)
	den.err = errors.New("database down")
	if rec := env.get("/rpm/mirror-a/" + rpmBashPath); rec.Code != http.StatusBadGateway {
		t.Fatalf("status = %d, want 502", rec.Code)
	}
	if env.a.hits.Load() != 0 {
		t.Fatal("a package was fetched although the deny list could not be read")
	}
}

// When the listing cannot be read while a name is denied, the package is not
// served: it could be one the listing would have refused.
func TestRPMMirrorDeny_UnreadableListingFailsClosed(t *testing.T) {
	env, _ := rpmDenyEnv(t, "acme-agent")
	env.a.set("repodata/repomd.xml", []byte(`<repomd></repomd>`))
	if rec := env.get("/rpm/mirror-a/" + rpmBashPath); rec.Code != http.StatusBadGateway {
		t.Fatalf("status = %d, want 502", rec.Code)
	}
	for _, p := range env.a.sawPaths() {
		if strings.HasSuffix(p, ".rpm") {
			t.Fatalf("package %s fetched without a readable listing", p)
		}
	}
}

// A delta rpm is checked under every name its file name could carry.
func TestRPMMirrorDeny_DeltaRPMNames(t *testing.T) {
	env, _ := rpmDenyEnv(t, "acme-agent")
	env.a.set("drpms/acme-agent-1.0-1_1.1-1.x86_64.drpm", []byte("delta"))
	if rec := env.get("/rpm/mirror-a/drpms/acme-agent-1.0-1_1.1-1.x86_64.drpm"); rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403", rec.Code)
	}
}

func TestRPMFilenameNames(t *testing.T) {
	for path, want := range map[string]string{
		"Packages/b/bash-5.2-1.fc38.x86_64.rpm":       "bash",
		"Packages/g/gcc-c++-13.2.1-1.fc38.x86_64.rpm": "gcc-c++",
		"drpms/foo-bar-1.0-1_1.1-1.x86_64.drpm":       "foo,foo-bar,foo-bar-1.0,foo-bar-1.0-1_1.1",
		"Packages/w/weird.rpm":                        "",
		"Packages/w/odd-name.rpm":                     "odd",
	} {
		if got := strings.Join(rpmFilenameNames(path), ","); got != want {
			t.Errorf("rpmFilenameNames(%q) = %q, want %q", path, got, want)
		}
	}
}

func TestRPMIsRepodataAndPackage(t *testing.T) {
	for path, want := range map[string]bool{
		"repodata/a.xml.gz": true, "repodata/": false, "repodata": false, "repodata/a/b": false, "other/a": false,
	} {
		if got := rpmIsRepodataFile(path); got != want {
			t.Errorf("rpmIsRepodataFile(%q) = %v", path, got)
		}
	}
	for path, want := range map[string]bool{"a.rpm": true, "a.drpm": true, "a.rpm.asc": false, "a.txt": false} {
		if got := rpmIsPackageFile(path); got != want {
			t.Errorf("rpmIsPackageFile(%q) = %v", path, got)
		}
	}
	if !rpmIsRepomd("repodata/repomd.xml.key") {
		t.Error("repomd.xml.key is a metadata file")
	}
}
