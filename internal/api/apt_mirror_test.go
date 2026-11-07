package api

import (
	"context"
	"crypto/sha256"
	"crypto/sha512"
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
	"github.com/kurra-dev/kurra/internal/debfile/debfiletest"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/netguard"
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
	aptReleasePath  = "dists/stable/Release"
	aptInRelease    = "dists/stable/InRelease"
	aptReleaseGPG   = "dists/stable/Release.gpg"
	aptPackagesPath = "dists/stable/main/binary-amd64/Packages"
	aptContentsPath = "dists/stable/main/Contents-amd64.gz"
	aptBashDeb      = "pool/main/b/bash/bash_5.2_amd64.deb"
	aptEvilDeb      = "pool/main/e/evil/evil_1_amd64.deb"
	// aptDisguisedDeb is filed under a harmless name; its control data says it
	// is acme-agent.
	aptDisguisedDeb = "pool/main/i/innocent/innocent_1_amd64.deb"
	aptGarbageDeb   = "pool/main/g/garbage/garbage_1_amd64.deb"
	aptBashDsc      = "pool/main/b/bash/bash_5.2.dsc"
	aptBashOrig     = "pool/main/b/bash/bash_5.2.orig.tar.xz"
	aptPlusDeb      = "pool/main/libs/libstdc++6/libstdc++6_14~rc1-1+b2_amd64.deb"
)

// fakeAptUpstream is a Debian repository: Release files, a Packages index with
// its by-hash copies, an index that changes in place, packages whose control
// data differs from their file names, and a flat repository under flat/.
type fakeAptUpstream struct {
	name string
	srv  *httptest.Server

	mu         sync.Mutex
	files      map[string][]byte
	auths      []string
	paths      []string
	counts     map[string]int
	hits       atomic.Int32
	status     atomic.Int32
	retryAfter atomic.Int32

	packagesSHA256 string
	packagesSHA512 string
}

func newFakeAptUpstream(t *testing.T, name string) *fakeAptUpstream {
	t.Helper()
	u := &fakeAptUpstream{name: name, files: map[string][]byte{}, counts: map[string]int{}}
	packages := []byte("Package: bash\nVersion: 5.2\nFilename: " + aptBashDeb + "\n")
	s256, s512 := sha256.Sum256(packages), sha512.Sum512(packages)
	u.packagesSHA256, u.packagesSHA512 = hex.EncodeToString(s256[:]), hex.EncodeToString(s512[:])
	u.files[aptPackagesPath] = packages
	u.files["dists/stable/main/binary-amd64/by-hash/SHA256/"+u.packagesSHA256] = packages
	u.files["dists/stable/main/binary-amd64/by-hash/SHA512/"+u.packagesSHA512] = packages
	u.files[aptReleasePath] = []byte("Origin: " + name + "\nSuite: stable\nAcquire-By-Hash: yes\n")
	u.files[aptInRelease] = []byte("-----BEGIN PGP SIGNED MESSAGE-----\n\nOrigin: " + name + "\n-----BEGIN PGP SIGNATURE-----\nsig-" + name + "\n-----END PGP SIGNATURE-----\n")
	u.files[aptReleaseGPG] = []byte("signature-" + name)
	u.files[aptContentsPath] = []byte("contents-1-" + name)
	u.files[aptBashDeb] = debfiletest.Build(debfiletest.Options{Package: "bash", Version: "5.2", ExtraFields: []string{"Comment: " + name}})
	u.files[aptEvilDeb] = debfiletest.Build(debfiletest.Options{Package: "evil", Version: "1", ExtraFields: []string{"Provides: acme-agent (= 1.0), other"}})
	u.files[aptDisguisedDeb] = debfiletest.Build(debfiletest.Options{Package: "acme-agent", Version: "1"})
	u.files[aptGarbageDeb] = []byte("this is not a package")
	u.files[aptPlusDeb] = debfiletest.Build(debfiletest.Options{Package: "libstdc++6", Version: "14~rc1-1+b2"})
	u.files[aptBashDsc] = []byte("Format: 3.0 (quilt)\nSource: bash\n")
	u.files[aptBashOrig] = []byte("orig-" + name)
	u.files["flat/InRelease"] = []byte("flat-inrelease-" + name)
	u.files["flat/Packages"] = []byte("Package: hello\nFilename: ./hello_1.0_amd64.deb\n")
	u.files["flat/hello_1.0_amd64.deb"] = debfiletest.Build(debfiletest.Options{Package: "hello", Version: "1.0"})

	t.Cleanup(registry.ForgetIndexMemos)
	u.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u.hits.Add(1)
		u.mu.Lock()
		u.auths = append(u.auths, r.Header.Get("Authorization"))
		u.paths = append(u.paths, r.URL.Path)
		u.counts[r.URL.Path]++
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

func (u *fakeAptUpstream) set(path string, body []byte) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.files[path] = body
}

func (u *fakeAptUpstream) body(path string) string {
	u.mu.Lock()
	defer u.mu.Unlock()
	return string(u.files[path])
}

func (u *fakeAptUpstream) sawAuth() []string {
	u.mu.Lock()
	defer u.mu.Unlock()
	return append([]string(nil), u.auths...)
}

func (u *fakeAptUpstream) sawPaths() []string {
	u.mu.Lock()
	defer u.mu.Unlock()
	return append([]string(nil), u.paths...)
}

// fetched is how many times the upstream was asked for path.
func (u *fakeAptUpstream) fetched(path string) int {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.counts["/"+path]
}

// aptMirrorEnv is tenant t1 with two apt mirrors of different upstreams and
// credentials, and a flat mirror of the first upstream's flat/ directory.
type aptMirrorEnv struct {
	deps     Deps
	store    *fakeRegistryStore
	storage  *memstore.Store
	resolver *registries.Resolver
	creds    *fakeUpstreamCreds
	a, b     *fakeAptUpstream
	regA     registries.Registry
	regB     registries.Registry
}

func newAptMirrorEnv(t *testing.T) *aptMirrorEnv {
	t.Helper()
	// The suites a mirror has served are remembered per registry id, and every
	// env's registries have the same ids: start each from none, so a package is
	// not looked up in a Release an earlier test served.
	aptSuiteSightings = &aptSightings{seen: map[string]map[string]time.Time{}}
	env := &aptMirrorEnv{
		store:   newFakeRegistryStore(),
		storage: memstore.New(),
		creds:   &fakeUpstreamCreds{},
		a:       newFakeAptUpstream(t, "a"),
		b:       newFakeAptUpstream(t, "b"),
	}
	env.creds.put("t1", "cred-a", "bearer", "secret-a")
	env.creds.put("t1", "cred-b", "bearer", "secret-b")
	create := func(r registries.Registry) registries.Registry {
		out, err := env.store.Create(context.Background(), r)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	env.regA = create(registries.Registry{TenantID: "t1", Ecosystem: ecosystem.Apt, Kind: registries.KindMirror, Slug: "mirror-a", DisplayName: "a", UpstreamURL: env.a.srv.URL + "/", UpstreamCredentialID: "cred-a"})
	env.regB = create(registries.Registry{TenantID: "t1", Ecosystem: ecosystem.Apt, Kind: registries.KindMirror, Slug: "mirror-b", DisplayName: "b", UpstreamURL: env.b.srv.URL, UpstreamCredentialID: "cred-b"})
	create(registries.Registry{TenantID: "t1", Ecosystem: ecosystem.Apt, Kind: registries.KindMirror, Slug: "mirror-flat", DisplayName: "flat", UpstreamURL: env.a.srv.URL + "/flat"})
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

func (e *aptMirrorEnv) do(method, path string, headers ...string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, nil)
	req.SetBasicAuth("kurra", "kurra_test")
	for i := 0; i+1 < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	rec := httptest.NewRecorder()
	NewRouter(e.deps).ServeHTTP(rec, req)
	return rec
}

func (e *aptMirrorEnv) get(path string) *httptest.ResponseRecorder {
	return e.do(http.MethodGet, path)
}

func aptMirrorURLs(slug string) []string {
	base := "/apt/" + slug + "/"
	return []string{
		base + aptInRelease, base + aptReleasePath, base + aptReleaseGPG, base + aptPackagesPath,
		base + "dists/stable/main/binary-amd64/by-hash/SHA256/{sha256}", base + aptBashDeb, base + aptContentsPath,
	}
}

func (e *aptMirrorEnv) urlsFor(slug string, up *fakeAptUpstream) []string {
	var out []string
	for _, u := range aptMirrorURLs(slug) {
		out = append(out, strings.ReplaceAll(u, "{sha256}", up.packagesSHA256))
	}
	return out
}

func aptDenyEnv(t *testing.T, denied ...string) (*aptMirrorEnv, *fakeMirrorDenier) {
	t.Helper()
	env := newAptMirrorEnv(t)
	den := &fakeMirrorDenier{}
	den.setDenied(denied...)
	env.deps.MirrorDenier = den
	return env, den
}

// Two mirrors of one tenant fetch from their own upstream with their own
// credential, and every file is the upstream's own bytes.
func TestAptMirrors_AreIndependent(t *testing.T) {
	env := newAptMirrorEnv(t)
	for _, tc := range []struct {
		slug string
		up   *fakeAptUpstream
		auth string
	}{
		{"mirror-a", env.a, "Bearer secret-a"},
		{"mirror-b", env.b, "Bearer secret-b"},
	} {
		for _, p := range env.urlsFor(tc.slug, tc.up) {
			rec := env.get(p)
			if rec.Code != http.StatusOK {
				t.Fatalf("GET %s: status = %d, body = %q", p, rec.Code, rec.Body.String())
			}
			rel := strings.TrimPrefix(p, "/apt/"+tc.slug+"/")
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

// Release files are relayed byte for byte: a signature covers the exact bytes.
func TestAptMirror_ReleaseFilesAreRelayedUnchanged(t *testing.T) {
	env := newAptMirrorEnv(t)
	for _, p := range []string{aptInRelease, aptReleasePath, aptReleaseGPG} {
		rec := env.get("/apt/mirror-a/" + p)
		if rec.Code != http.StatusOK || rec.Body.String() != env.a.body(p) {
			t.Fatalf("%s: status = %d, body = %q", p, rec.Code, rec.Body.String())
		}
	}
}

// Cached files are stored under the registry's own prefix, so removing the
// registry removes its cache, and a second request is a cache hit.
func TestAptMirror_FilesAreStoredUnderTheRegistryPrefix(t *testing.T) {
	env := newAptMirrorEnv(t)
	byHash := "dists/stable/main/binary-amd64/by-hash/SHA256/" + env.a.packagesSHA256
	for i := 0; i < 2; i++ {
		for _, p := range []string{byHash, aptBashDeb} {
			if rec := env.get("/apt/mirror-a/" + p); rec.Code != http.StatusOK {
				t.Fatalf("%s %d: status = %d", p, i, rec.Code)
			}
		}
	}
	if n := env.a.hits.Load(); n != 2 {
		t.Fatalf("upstream hits = %d, want 2 (the second round is cache hits)", n)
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
	if rec := env.get("/apt/mirror-b/" + aptBashDeb); rec.Code != http.StatusBadGateway {
		t.Fatalf("mirror-b: status = %d, want 502 (not mirror-a's copy)", rec.Code)
	}
}

// aptListBash makes the upstream's Release name a Packages index that lists
// bash's package file with the SHA-256 listed.
func aptListBash(u *fakeAptUpstream, listed string) {
	packages := []byte("Package: bash\nVersion: 5.2\nFilename: " + aptBashDeb + "\nSHA256: " + listed + "\n\n")
	sum := sha256.Sum256(packages)
	u.set(aptPackagesPath, packages)
	u.set(aptReleasePath, []byte("Origin: "+u.name+"\nSuite: stable\nComponents: main\nSHA256:\n "+hex.EncodeToString(sum[:])+" "+strconv.Itoa(len(packages))+" main/binary-amd64/Packages\n"))
	u.set(aptInRelease, nil)
	u.mu.Lock()
	delete(u.files, aptInRelease)
	u.mu.Unlock()
}

// The by-hash index a package is checked against is the cached copy apt then
// reads: the upstream is asked for it once.
func TestAptMirror_TheCheckedByHashIndexIsTheCachedOne(t *testing.T) {
	env := newAptMirrorEnv(t)
	aptListBash(env.a, aptBashDebSHA256(env.a))
	packages := []byte(env.a.body(aptPackagesPath))
	sum := sha256.Sum256(packages)
	byHash := "dists/stable/main/binary-amd64/by-hash/SHA256/" + hex.EncodeToString(sum[:])
	env.a.set(byHash, packages)
	env.a.set(aptReleasePath, []byte(env.a.body(aptReleasePath)+"Acquire-By-Hash: yes\n"))

	for _, p := range []string{aptReleasePath, aptBashDeb, byHash} {
		if rec := env.get("/apt/mirror-a/" + p); rec.Code != http.StatusOK {
			t.Fatalf("%s: status = %d %s", p, rec.Code, rec.Body)
		}
	}
	env.a.mu.Lock()
	n := env.a.counts["/"+byHash]
	env.a.mu.Unlock()
	if n != 1 {
		t.Fatalf("the upstream was asked for the by-hash index %d times, want once", n)
	}
}

func aptBashDebSHA256(u *fakeAptUpstream) string {
	sum := sha256.Sum256([]byte(u.body(aptBashDeb)))
	return hex.EncodeToString(sum[:])
}

// A package is held to the SHA-256 the repository's index lists for it: one
// that is not those bytes is refused and nothing is stored, with or without
// signing keys registered on the mirror.
func TestAptMirror_RefusesAPackageThatIsNotTheIndexHash(t *testing.T) {
	env := newAptMirrorEnv(t)
	aptListBash(env.a, strings.Repeat("0", 64))
	if rec := env.get("/apt/mirror-a/" + aptReleasePath); rec.Code != http.StatusOK {
		t.Fatalf("Release: status = %d", rec.Code)
	}
	for i := 0; i < 2; i++ {
		if rec := env.get("/apt/mirror-a/" + aptBashDeb); rec.Code != http.StatusBadGateway {
			t.Fatalf("download %d: status = %d, want 502; body = %q", i, rec.Code, rec.Body.String())
		}
	}
	if n := env.storage.Len(); n != 0 {
		t.Fatalf("store holds %d objects after a refused package, want none", n)
	}
}

// A package that is what the index lists is served and stored as before.
func TestAptMirror_ServesAPackageThatIsTheIndexHash(t *testing.T) {
	env := newAptMirrorEnv(t)
	aptListBash(env.a, aptBashDebSHA256(env.a))
	if rec := env.get("/apt/mirror-a/" + aptReleasePath); rec.Code != http.StatusOK {
		t.Fatalf("Release: status = %d", rec.Code)
	}
	rec := env.get("/apt/mirror-a/" + aptBashDeb)
	if rec.Code != http.StatusOK || rec.Body.String() != env.a.body(aptBashDeb) {
		t.Fatalf("status = %d", rec.Code)
	}
	if n := env.storage.Len(); n != 1 {
		t.Fatalf("store holds %d objects, want the package", n)
	}
}

// A package the index does not list is served as before.
func TestAptMirror_ServesAPackageTheIndexDoesNotList(t *testing.T) {
	env := newAptMirrorEnv(t)
	aptListBash(env.a, strings.Repeat("0", 64)) // lists bash, with a hash that is wrong for it
	if rec := env.get("/apt/mirror-a/" + aptReleasePath); rec.Code != http.StatusOK {
		t.Fatalf("Release: status = %d", rec.Code)
	}
	if rec := env.get("/apt/mirror-a/" + aptEvilDeb); rec.Code != http.StatusOK {
		t.Fatalf("a package no index lists: status = %d, want 200", rec.Code)
	}
}

// A repository that cannot be read while the package is asked for does not let
// the package through unchecked.
func TestAptMirror_RefusesAPackageWhenTheIndexCannotBeRead(t *testing.T) {
	env := newAptMirrorEnv(t)
	aptListBash(env.a, aptBashDebSHA256(env.a))
	if rec := env.get("/apt/mirror-a/" + aptReleasePath); rec.Code != http.StatusOK {
		t.Fatalf("Release: status = %d", rec.Code)
	}
	env.a.status.Store(http.StatusInternalServerError)
	rec := env.get("/apt/mirror-a/" + aptBashDeb)
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("status = %d, want 502", rec.Code)
	}
	if n := env.storage.Len(); n != 0 {
		t.Fatalf("store holds %d objects, want none", n)
	}
}

// A by-hash file is cached only when its bytes hash to the name in its path,
// with either SHA256 or SHA512.
func TestAptMirror_ByHashMustMatchItsName(t *testing.T) {
	env := newAptMirrorEnv(t)
	for _, tc := range []struct{ algo, digest string }{{"SHA256", env.a.packagesSHA256}, {"SHA512", env.a.packagesSHA512}} {
		path := "dists/stable/main/binary-amd64/by-hash/" + tc.algo + "/" + tc.digest
		stored := env.storage.Len()
		env.a.set(path, []byte("tampered"))
		if rec := env.get("/apt/mirror-a/" + path); rec.Code != http.StatusBadGateway {
			t.Fatalf("%s: status = %d, want 502", tc.algo, rec.Code)
		}
		if env.storage.Len() != stored {
			t.Fatalf("%s: %d objects stored for bytes that do not match their name", tc.algo, env.storage.Len()-stored)
		}
		env.a.set(path, []byte("Package: bash\nVersion: 5.2\nFilename: "+aptBashDeb+"\n"))
		rec := env.get("/apt/mirror-a/" + path)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s: genuine bytes: status = %d", tc.algo, rec.Code)
		}
	}
	if env.storage.Len() != 2 {
		t.Fatalf("store holds %d objects, want both verified files", env.storage.Len())
	}
}

// By-hash directories for weaker or unknown digests are refused; they cannot be
// verified, and apt asks for the strongest one the Release file lists.
func TestAptMirror_UnverifiableByHashIs404(t *testing.T) {
	env := newAptMirrorEnv(t)
	for _, p := range []string{
		"dists/stable/main/binary-amd64/by-hash/SHA1/" + strings.Repeat("a", 40),
		"dists/stable/main/binary-amd64/by-hash/MD5Sum/" + strings.Repeat("a", 32),
		"dists/stable/main/binary-amd64/by-hash/SHA256/not-hex",
		"dists/stable/main/binary-amd64/by-hash/SHA256/" + strings.ToUpper(env.a.packagesSHA256),
	} {
		if rec := env.get("/apt/mirror-a/" + p); rec.Code != http.StatusNotFound {
			t.Fatalf("GET %s: status = %d, want 404", p, rec.Code)
		}
	}
	if env.a.hits.Load() != 0 {
		t.Fatal("an unverifiable by-hash path reached the upstream")
	}
}

// A file that changes in place is never cached for good: the next request sees
// the new bytes.
func TestAptMirror_IndexesAreLive(t *testing.T) {
	env := newAptMirrorEnv(t)
	p := "/apt/mirror-a/" + aptContentsPath
	if rec := env.get(p); rec.Body.String() != "contents-1-a" {
		t.Fatalf("first body = %q", rec.Body.String())
	}
	env.a.set(aptContentsPath, []byte("contents-2-a"))
	if rec := env.get(p); rec.Code != http.StatusOK || rec.Body.String() != "contents-2-a" {
		t.Fatalf("second: status = %d, body = %q, want the new bytes", rec.Code, rec.Body.String())
	}
	if env.storage.Len() != 0 {
		t.Fatalf("%d live files were stored", env.storage.Len())
	}
}

// When the upstream is down, the last good Release files are served, marked
// stale, and a file never fetched is a 502.
func TestAptMirror_MetadataIsServedStale(t *testing.T) {
	env := newAptMirrorEnv(t)
	paths := []string{aptInRelease, aptReleasePath, aptReleaseGPG, aptPackagesPath}
	for _, p := range paths {
		if rec := env.get("/apt/mirror-a/" + p); rec.Code != http.StatusOK {
			t.Fatalf("%s: status = %d", p, rec.Code)
		}
	}
	env.a.srv.Close()
	for _, p := range paths {
		rec := env.get("/apt/mirror-a/" + p)
		if rec.Code != http.StatusOK || rec.Header().Get("X-Kurra-Stale") != "true" || rec.Body.String() != env.a.body(p) {
			t.Fatalf("%s: status = %d, stale = %q, want a stale 200", p, rec.Code, rec.Header().Get("X-Kurra-Stale"))
		}
	}
	if rec := env.get("/apt/mirror-a/dists/other/InRelease"); rec.Code != http.StatusBadGateway {
		t.Fatalf("never fetched: status = %d, want 502", rec.Code)
	}
}

// A throttling upstream is answered with its Retry-After and is not asked
// again inside its backoff window.
func TestAptMirror_ThrottlingUpstream(t *testing.T) {
	env := newAptMirrorEnv(t)
	env.a.status.Store(http.StatusTooManyRequests)
	env.a.retryAfter.Store(30)
	rec := env.get("/apt/mirror-a/" + aptInRelease)
	if rec.Code != http.StatusTooManyRequests || rec.Header().Get("Retry-After") == "" {
		t.Fatalf("status = %d, Retry-After = %q", rec.Code, rec.Header().Get("Retry-After"))
	}
	before := env.a.hits.Load()
	if rec := env.get("/apt/mirror-a/" + aptInRelease); rec.Code != http.StatusTooManyRequests {
		t.Fatalf("second status = %d", rec.Code)
	}
	if env.a.hits.Load() != before {
		t.Fatal("the upstream was contacted again inside its backoff window")
	}
}

// With a copy from before the throttling began, that copy is served.
func TestAptMirror_ThrottlingServesTheLastCopy(t *testing.T) {
	env := newAptMirrorEnv(t)
	if rec := env.get("/apt/mirror-a/" + aptInRelease); rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	env.a.status.Store(http.StatusTooManyRequests)
	env.a.retryAfter.Store(60)
	rec := env.get("/apt/mirror-a/" + aptInRelease)
	if rec.Code != http.StatusOK || rec.Header().Get("X-Kurra-Stale") != "true" || rec.Body.String() != env.a.body(aptInRelease) {
		t.Fatalf("status = %d, stale = %q", rec.Code, rec.Header().Get("X-Kurra-Stale"))
	}
}

func TestAptMirror_UpstreamStatusMapping(t *testing.T) {
	env := newAptMirrorEnv(t)
	for _, p := range []string{"dists/other/InRelease", "dists/stable/main/binary-amd64/Packages.xz", "pool/main/m/missing/missing_1_amd64.deb", "pool/main/m/missing/missing_1.dsc"} {
		if rec := env.get("/apt/mirror-a/" + p); rec.Code != http.StatusNotFound {
			t.Fatalf("%s: status = %d, want 404", p, rec.Code)
		}
	}
	// The upstream refusing kurra's credential is not the client's token
	// being refused.
	for _, status := range []int{http.StatusUnauthorized, http.StatusForbidden, http.StatusInternalServerError} {
		env.a.status.Store(int32(status))
		for _, p := range []string{aptInRelease, aptPackagesPath, aptBashDeb} {
			if rec := env.get("/apt/mirror-a/" + p); rec.Code != http.StatusBadGateway {
				t.Fatalf("upstream %d on %s: status = %d, want 502", status, p, rec.Code)
			}
		}
	}
}

// Names with the characters Debian uses (+ ~) reach the upstream as written.
func TestAptMirror_PackageNamesWithSpecialCharacters(t *testing.T) {
	env := newAptMirrorEnv(t)
	rec := env.get("/apt/mirror-a/" + aptPlusDeb)
	if rec.Code != http.StatusOK || rec.Body.String() != env.a.body(aptPlusDeb) {
		t.Fatalf("status = %d", rec.Code)
	}
	if env.a.fetched(aptPlusDeb) != 1 {
		t.Fatalf("upstream paths = %v", env.a.sawPaths())
	}
}

// A flat repository has no dists/: its files sit next to the sources.list
// line, addressed with a leading "./", and the package names in its index are
// relative to the same place.
func TestAptMirror_FlatRepository(t *testing.T) {
	env := newAptMirrorEnv(t)
	for _, tc := range []struct{ requested, upstream string }{
		{"./InRelease", "flat/InRelease"},
		{"InRelease", "flat/InRelease"},
		{"./Packages", "flat/Packages"},
		{"./hello_1.0_amd64.deb", "flat/hello_1.0_amd64.deb"},
		{"sub/../hello_1.0_amd64.deb", ""},
	} {
		rec := env.get("/apt/mirror-flat/" + tc.requested)
		if tc.upstream == "" {
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("GET %s: status = %d, want 400", tc.requested, rec.Code)
			}
			continue
		}
		if rec.Code != http.StatusOK || rec.Body.String() != env.a.body(tc.upstream) {
			t.Fatalf("GET %s: status = %d, body = %q", tc.requested, rec.Code, rec.Body.String())
		}
		if env.a.fetched(tc.upstream) == 0 {
			t.Fatalf("GET %s: the upstream was not asked for %s (saw %v)", tc.requested, tc.upstream, env.a.sawPaths())
		}
	}
	// The package is cached under the flat mirror's own prefix, under its cleaned path.
	if env.storage.Len() != 1 {
		t.Fatalf("store holds %d objects, want the one package", env.storage.Len())
	}
}

func TestAptMirror_UnknownRoutesAndBadPaths(t *testing.T) {
	env := newAptMirrorEnv(t)
	for path, want := range map[string]int{
		"/apt/mirror-a/dists":                              http.StatusNotFound,
		"/apt/mirror-a/dists/stable":                       http.StatusNotFound,
		"/apt/mirror-a/pool/main/b/bash/README":            http.StatusNotFound,
		"/apt/mirror-a/pool/main/b/bash/bash.sh":           http.StatusNotFound,
		"/apt/mirror-a/random/file":                        http.StatusNotFound,
		"/apt/mirror-a/pool/a..b/x_1_amd64.deb":            http.StatusBadRequest,
		"/apt/mirror-a/pool/a%25b/x_1_amd64.deb":           http.StatusBadRequest,
		"/apt/mirror-a/pool/a%5cb/x_1_amd64.deb":           http.StatusBadRequest,
		"/apt/mirror-a/pool/a%20b/x_1_amd64.deb":           http.StatusBadRequest,
		"/apt/mirror-a/dists/stable/InRelease%3fsecret=1":  http.StatusBadRequest,
		"/apt/mirror-a/pool/main/x/x/x_1_amd64.deb%00.deb": http.StatusBadRequest,
	} {
		if rec := env.get(path); rec.Code != want {
			t.Errorf("GET %s: status = %d, want %d", path, rec.Code, want)
		}
	}
	if n := env.a.hits.Load(); n != 0 {
		t.Fatalf("%d requests reached the upstream", n)
	}
}

// A package or a by-hash file is not fetched into the cache to answer a HEAD,
// so that is a 405; the live-proxied metadata answers HEAD with the headers of
// the GET and no body.
func TestAptMirror_HeadOnlyForLiveMetadata(t *testing.T) {
	env := newAptMirrorEnv(t)
	for _, p := range []string{aptBashDeb, aptBashDsc, "dists/stable/main/binary-amd64/by-hash/SHA256/" + env.a.packagesSHA256} {
		if rec := env.do(http.MethodHead, "/apt/mirror-a/"+p); rec.Code != http.StatusMethodNotAllowed {
			t.Fatalf("HEAD %s: status = %d, want 405", p, rec.Code)
		}
	}
	get := env.get("/apt/mirror-a/" + aptInRelease)
	rec := env.do(http.MethodHead, "/apt/mirror-a/"+aptInRelease)
	if rec.Code != http.StatusOK || rec.Body.Len() != 0 {
		t.Fatalf("HEAD InRelease: status = %d, body %d bytes", rec.Code, rec.Body.Len())
	}
	if rec.Header().Get("ETag") == "" || rec.Header().Get("ETag") != get.Header().Get("ETag") {
		t.Errorf("HEAD ETag = %q, GET ETag = %q", rec.Header().Get("ETag"), get.Header().Get("ETag"))
	}
	if rec.Header().Get("Content-Length") != strconv.Itoa(get.Body.Len()) {
		t.Errorf("HEAD Content-Length = %q, GET body is %d bytes", rec.Header().Get("Content-Length"), get.Body.Len())
	}
}

func TestAptMirror_MetadataValidatorsAndRange(t *testing.T) {
	env := newAptMirrorEnv(t)
	get := env.get("/apt/mirror-a/" + aptInRelease)
	etag := get.Header().Get("ETag")
	if get.Code != http.StatusOK || etag == "" {
		t.Fatalf("GET InRelease: status = %d, ETag %q", get.Code, etag)
	}
	if rec := env.do(http.MethodGet, "/apt/mirror-a/"+aptInRelease, "If-None-Match", etag); rec.Code != http.StatusNotModified || rec.Body.Len() != 0 {
		t.Fatalf("If-None-Match: status = %d, body %d bytes, want an empty 304", rec.Code, rec.Body.Len())
	}
	rec := env.do(http.MethodGet, "/apt/mirror-a/"+aptInRelease, "Range", "bytes=0-4")
	if rec.Code != http.StatusPartialContent || rec.Body.String() != get.Body.String()[:5] {
		t.Fatalf("Range: status = %d, body %q", rec.Code, rec.Body.String())
	}
}

func TestAptMirror_RemovedMirrorIs404(t *testing.T) {
	env := newAptMirrorEnv(t)
	if rec := env.get("/apt/mirror-a/" + aptBashDeb); rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	removed, err := env.store.Remove(context.Background(), "t1", env.regA.ID)
	if err != nil {
		t.Fatal(err)
	}
	env.resolver.Invalidate(removed)

	before := env.a.hits.Load()
	for _, p := range env.urlsFor("mirror-a", env.a) {
		if rec := env.get(p); rec.Code != http.StatusNotFound {
			t.Fatalf("GET %s: status = %d, want 404", p, rec.Code)
		}
	}
	if env.a.hits.Load() != before {
		t.Fatal("a removed mirror still contacted its upstream")
	}
	if rec := env.get("/apt/mirror-b/" + aptInRelease); rec.Code != http.StatusOK {
		t.Fatalf("mirror-b: status = %d", rec.Code)
	}
}

// A mirror whose credential cannot be resolved fails closed: no anonymous
// request reaches its upstream, on any route, cached or not.
func TestAptMirror_UnresolvableCredentialFailsClosed(t *testing.T) {
	env := newAptMirrorEnv(t)
	env.creds.creds = map[string]upstreamcred.Resolved{}
	env.creds.put("t2", "cred-a", "bearer", "secret-a")

	for _, p := range env.urlsFor("mirror-a", env.a) {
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
func TestAptMirror_NoCredentialIsAnonymous(t *testing.T) {
	env := newAptMirrorEnv(t)
	for _, rel := range []string{"InRelease", "hello_1.0_amd64.deb"} {
		if rec := env.get("/apt/mirror-flat/" + rel); rec.Code != http.StatusOK {
			t.Fatalf("GET %s: status = %d", rel, rec.Code)
		}
	}
	for _, got := range env.a.sawAuth() {
		if got != "" {
			t.Fatalf("upstream saw Authorization %q", got)
		}
	}
}

func TestAptMirror_NoUpstreamIs502(t *testing.T) {
	env := newAptMirrorEnv(t)
	if _, err := env.store.Create(context.Background(), registries.Registry{TenantID: "t1", Ecosystem: ecosystem.Apt, Kind: registries.KindMirror, Slug: "empty", DisplayName: "empty"}); err != nil {
		t.Fatal(err)
	}
	if rec := env.get("/apt/empty/" + aptInRelease); rec.Code != http.StatusBadGateway {
		t.Fatalf("status = %d, want 502", rec.Code)
	}
}

func TestAptMirror_OtherTenantsRegistryIs404(t *testing.T) {
	env := newAptMirrorEnv(t)
	if _, err := env.store.Create(context.Background(), registries.Registry{TenantID: "t2", Ecosystem: ecosystem.Apt, Kind: registries.KindMirror, Slug: "theirs", DisplayName: "theirs", UpstreamURL: env.a.srv.URL}); err != nil {
		t.Fatal(err)
	}
	before := env.a.hits.Load()
	if rec := env.get("/apt/theirs/" + aptInRelease); rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", rec.Code)
	}
	if env.a.hits.Load() != before {
		t.Fatal("another tenant's mirror was fetched through")
	}
}

// A tenant that disabled apt gets a 403 on repository metadata, as it does on
// packages.
func TestAptMirror_DisabledEcosystemIs403(t *testing.T) {
	env := newAptMirrorEnv(t)
	env.deps.Gateway.Settings = fakeSettingsResolver{settings: map[string]any{"disabled_ecosystems": []any{"apt"}}}
	for _, p := range env.urlsFor("mirror-a", env.a) {
		if rec := env.get(p); rec.Code != http.StatusForbidden {
			t.Fatalf("GET %s: status = %d, want 403", p, rec.Code)
		}
	}
	if env.a.hits.Load() != 0 {
		t.Fatal("a disabled ecosystem reached the upstream")
	}
}

// A package whose file name carries a denied name is a 403 without any request
// to the upstream, also when a copy is cached, and the Release files and the
// index stay untouched: they are signed bytes.
func TestAptMirrorDeny_RefusesAPackageByFileName(t *testing.T) {
	env, den := aptDenyEnv(t)
	if rec := env.get("/apt/mirror-a/" + aptBashDeb); rec.Code != http.StatusOK {
		t.Fatalf("before: status = %d", rec.Code)
	}
	den.setDenied("bash")
	before := env.a.hits.Load()
	for _, p := range []string{aptBashDeb, aptBashDsc, aptBashOrig} {
		rec := env.get("/apt/mirror-a/" + p)
		if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "reserved") {
			t.Fatalf("%s denied: status = %d, body = %q", p, rec.Code, rec.Body.String())
		}
	}
	if env.a.hits.Load() != before {
		t.Fatal("a denied package reached the upstream")
	}
	for _, p := range []string{aptInRelease, aptPackagesPath, "dists/stable/main/binary-amd64/by-hash/SHA256/" + env.a.packagesSHA256} {
		if rec := env.get("/apt/mirror-a/" + p); rec.Code != http.StatusOK || rec.Body.String() != env.a.body(p) {
			t.Fatalf("%s: status = %d, want the upstream's bytes", p, rec.Code)
		}
	}
	var found bool
	for _, c := range den.calls {
		if c.name == "bash" && c.tenantID == "t1" && c.ecosystem == string(ecosystem.Apt) {
			found = true
		}
	}
	if !found {
		t.Fatalf("calls = %+v", den.calls)
	}
}

// A package that provides a denied name, or whose control data names it
// differently from its file name, is refused using its own control file, and is
// never stored.
func TestAptMirrorDeny_UsesTheControlFile(t *testing.T) {
	env, _ := aptDenyEnv(t, "acme-agent")
	for _, p := range []string{aptEvilDeb, aptDisguisedDeb} {
		rec := env.get("/apt/mirror-a/" + p)
		if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "reserved") {
			t.Fatalf("%s: status = %d, body = %q, want a 403", p, rec.Code, rec.Body.String())
		}
	}
	if env.storage.Len() != 0 {
		t.Fatalf("a denied package was stored (%d objects)", env.storage.Len())
	}
	if rec := env.get("/apt/mirror-a/" + aptBashDeb); rec.Code != http.StatusOK || rec.Body.String() != env.a.body(aptBashDeb) {
		t.Fatalf("an unrelated package: status = %d", rec.Code)
	}
	if env.storage.Len() != 1 {
		t.Fatalf("store holds %d objects, want the allowed package", env.storage.Len())
	}
}

// Only the head of a package is read to check it: the denied one is not
// downloaded into the cache, and an allowed one is fetched once more to cache.
func TestAptMirrorDeny_AllowedPackageIsPeekedAtThenCached(t *testing.T) {
	env, _ := aptDenyEnv(t, "acme-agent")
	if rec := env.get("/apt/mirror-a/" + aptBashDeb); rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	if n := env.a.fetched(aptBashDeb); n != 2 {
		t.Fatalf("upstream requests for the package = %d, want a peek and the fetch", n)
	}
	// Cached now: checked from the cache, with no upstream request at all.
	if rec := env.get("/apt/mirror-a/" + aptBashDeb); rec.Code != http.StatusOK || rec.Body.String() != env.a.body(aptBashDeb) {
		t.Fatalf("second: status = %d, body differs", rec.Code)
	}
	if n := env.a.fetched(aptBashDeb); n != 2 {
		t.Fatalf("upstream requests for the cached package = %d, want still 2", n)
	}
	// And the cache is read even when the upstream is gone.
	env.a.srv.Close()
	if rec := env.get("/apt/mirror-a/" + aptBashDeb); rec.Code != http.StatusOK {
		t.Fatalf("with the upstream down: status = %d", rec.Code)
	}
}

// orgRecordingTransport notes the organization the context of each upstream
// request carries, which the dial-time check reads to apply the organization's
// private-network allowlist.
type orgRecordingTransport struct {
	mu   sync.Mutex
	orgs map[string][]string // request path -> organization of each request's context
}

func (o *orgRecordingTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	o.mu.Lock()
	o.orgs[req.URL.Path] = append(o.orgs[req.URL.Path], netguard.OrgIDFromContext(req.Context()))
	o.mu.Unlock()
	return http.DefaultTransport.RoundTrip(req)
}

// The request that reads a package's control file is made for the caller's
// organization like the fetch that follows it: a mirror on a private address
// the organization allows must not be refused at the peek.
func TestAptMirrorDeny_PeekCarriesTheOrganization(t *testing.T) {
	env, _ := aptDenyEnv(t, "acme-agent")
	rt := &orgRecordingTransport{orgs: map[string][]string{}}
	env.deps.UpstreamHTTPClient = &http.Client{Transport: rt}
	if rec := env.get("/apt/mirror-a/" + aptBashDeb); rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %q", rec.Code, rec.Body.String())
	}
	rt.mu.Lock()
	defer rt.mu.Unlock()
	got := rt.orgs["/"+aptBashDeb]
	if len(got) != 2 {
		t.Fatalf("upstream requests for the package = %v, want a peek and the fetch", got)
	}
	for i, org := range got {
		if org != "o1" {
			t.Fatalf("request %d carries organization %q, want o1", i, org)
		}
	}
}

// The check gives the same answers with a denier that decides a whole list at
// once.
func TestAptMirrorDeny_BulkFilter(t *testing.T) {
	env, den := aptDenyEnv(t, "acme-agent")
	env.deps.MirrorDenier = rpmBulkDenier{den}
	if rec := env.get("/apt/mirror-a/" + aptEvilDeb); rec.Code != http.StatusForbidden {
		t.Fatalf("provider: status = %d, want 403", rec.Code)
	}
	if rec := env.get("/apt/mirror-a/" + aptBashDeb); rec.Code != http.StatusOK {
		t.Fatalf("bash: status = %d, want 200", rec.Code)
	}
}

// A package cached before its name was reserved is refused too.
func TestAptMirrorDeny_BlocksACachedProvider(t *testing.T) {
	env, den := aptDenyEnv(t)
	if rec := env.get("/apt/mirror-a/" + aptEvilDeb); rec.Code != http.StatusOK {
		t.Fatalf("before: status = %d", rec.Code)
	}
	den.setDenied("acme-agent")
	before := env.a.hits.Load()
	if rec := env.get("/apt/mirror-a/" + aptEvilDeb); rec.Code != http.StatusForbidden {
		t.Fatalf("after: status = %d, want 403", rec.Code)
	}
	if env.a.hits.Load() != before {
		t.Fatal("a cached package was checked against the upstream")
	}
}

// With nothing denied no package is read to check it: one request, no peek.
func TestAptMirrorDeny_NothingDeniedReadsNothingExtra(t *testing.T) {
	env, den := aptDenyEnv(t)
	env.deps.MirrorDenier = rpmBulkDenier{den}
	if rec := env.get("/apt/mirror-a/" + aptEvilDeb); rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	if n := env.a.fetched(aptEvilDeb); n != 1 {
		t.Fatalf("upstream requests = %d, want 1", n)
	}
}

func TestAptMirrorDeny_LookupFailureIs502(t *testing.T) {
	env, den := aptDenyEnv(t)
	den.err = errors.New("database down")
	for _, p := range []string{aptBashDeb, aptBashDsc} {
		if rec := env.get("/apt/mirror-a/" + p); rec.Code != http.StatusBadGateway {
			t.Fatalf("%s: status = %d, want 502", p, rec.Code)
		}
	}
	if env.a.hits.Load() != 0 {
		t.Fatal("a package was fetched although the deny list could not be read")
	}
}

// A package that cannot be read while a name is denied is not served: it could
// be one the control file would have refused.
func TestAptMirrorDeny_UnreadablePackageFailsClosed(t *testing.T) {
	env, _ := aptDenyEnv(t, "acme-agent")
	if rec := env.get("/apt/mirror-a/" + aptGarbageDeb); rec.Code != http.StatusBadGateway {
		t.Fatalf("status = %d, want 502", rec.Code)
	}
	if env.storage.Len() != 0 {
		t.Fatal("an unreadable package was cached")
	}
	// A missing package is still a 404, not a 502.
	if rec := env.get("/apt/mirror-a/pool/main/m/missing/missing_1_amd64.deb"); rec.Code != http.StatusNotFound {
		t.Fatalf("missing: status = %d, want 404", rec.Code)
	}
}

// With nothing denied an unreadable package is just a file.
func TestAptMirrorDeny_NothingDeniedServesAnyBytes(t *testing.T) {
	env, den := aptDenyEnv(t)
	env.deps.MirrorDenier = rpmBulkDenier{den}
	if rec := env.get("/apt/mirror-a/" + aptGarbageDeb); rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
}

// The upstream refusing the peek is reported like any other failed fetch.
func TestAptMirrorDeny_PeekFailures(t *testing.T) {
	env, _ := aptDenyEnv(t, "acme-agent")
	env.a.status.Store(http.StatusTooManyRequests)
	env.a.retryAfter.Store(30)
	rec := env.get("/apt/mirror-a/" + aptBashDeb)
	if rec.Code != http.StatusTooManyRequests || rec.Header().Get("Retry-After") == "" {
		t.Fatalf("throttled: status = %d, Retry-After = %q", rec.Code, rec.Header().Get("Retry-After"))
	}

	// The upstream asked to be left alone: the next peek is refused without
	// contacting it, even for another package.
	env.a.status.Store(0)
	hits := env.a.hits.Load()
	rec = env.get("/apt/mirror-a/" + aptEvilDeb)
	if rec.Code != http.StatusTooManyRequests || env.a.hits.Load() != hits {
		t.Fatalf("inside the window: status = %d, upstream contacted = %v", rec.Code, env.a.hits.Load() != hits)
	}
}

func TestAptMirrorDeny_PeekWithoutACredentialFailsClosed(t *testing.T) {
	env, _ := aptDenyEnv(t, "acme-agent")
	env.creds.creds = map[string]upstreamcred.Resolved{}
	if rec := env.get("/apt/mirror-a/" + aptEvilDeb); rec.Code != http.StatusBadGateway {
		t.Fatalf("no credential: status = %d, want 502", rec.Code)
	}
	if env.a.hits.Load() != 0 {
		t.Fatal("the upstream was contacted without its credential")
	}
}

func TestAptMirrorDeny_ForeignTenantNamesAreNotConsulted(t *testing.T) {
	env, den := aptDenyEnv(t, "bash")
	if rec := env.get("/apt/mirror-a/" + aptBashDeb); rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403", rec.Code)
	}
	for _, c := range den.calls {
		if c.tenantID != "t1" || c.ecosystem != string(ecosystem.Apt) {
			t.Fatalf("lookup for %+v, want tenant t1 and apt only", c)
		}
	}
}
