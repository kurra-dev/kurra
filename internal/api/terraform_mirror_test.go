package api

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ProtonMail/go-crypto/openpgp"
	"github.com/ProtonMail/go-crypto/openpgp/armor"
	"github.com/ProtonMail/go-crypto/openpgp/packet"

	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/registries/hostlistener"
	"github.com/kurra-dev/kurra/internal/registry"
	tfregistry "github.com/kurra-dev/kurra/internal/registry/terraform"
	"github.com/kurra-dev/kurra/internal/storage/memstore"
	"github.com/kurra-dev/kurra/internal/storage/storagetest"
	"github.com/kurra-dev/kurra/internal/upstreamcred"
)

const tfMirrorBaseDomain = "registry.example.com"

// fakeTFUpstream is a Terraform registry with the provider acme/widget 1.0.0
// (linux_amd64), the module acme/vpc/aws 1.0.0 and the namespace other. Its
// registry API is on one host and the files it points at (provider zip,
// SHA256SUMS, signature, module archive) on another, as the HashiCorp registry
// and releases.hashicorp.com are. It tags what it serves with its name and
// records what each host saw.
type fakeTFUpstream struct {
	name     string
	api, cdn *httptest.Server
	signer   *openpgp.Entity
	pubKey   string

	// discovery overrides the discovery document; "-" answers 404.
	discovery string
	// moduleAnswer overrides the module download answer.
	moduleAnswer func(w http.ResponseWriter, r *http.Request)

	// apiHook and cdnHook run first on each request to that host and may
	// answer it (returning true) or change it.
	apiHook, cdnHook func(w http.ResponseWriter, r *http.Request) bool

	mu       sync.Mutex
	apiAuths []string
	cdnAuths []string
	apiHits  atomic.Int32
	cdnHits  atomic.Int32
	zipHits  atomic.Int32
}

func (u *fakeTFUpstream) setHooks(api, cdn func(w http.ResponseWriter, r *http.Request) bool) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if api != nil {
		u.apiHook = api
	}
	if cdn != nil {
		u.cdnHook = cdn
	}
}

func (u *fakeTFUpstream) hooks() (api, cdn func(w http.ResponseWriter, r *http.Request) bool) {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.apiHook, u.cdnHook
}

func tfZipBytes(upstream string) []byte { return []byte("zip-from-" + upstream) }

const tfZipFilename = "terraform-provider-widget_1.0.0_linux_amd64.zip"

func (u *fakeTFUpstream) sums() []byte {
	sum := sha256.Sum256(tfZipBytes(u.name))
	return []byte(hex.EncodeToString(sum[:]) + "  " + tfZipFilename + "\n")
}

func newFakeTFUpstream(t *testing.T, name string) *fakeTFUpstream {
	t.Helper()
	cfg := &packet.Config{RSABits: 1024}
	signer, err := openpgp.NewEntity("Signer "+name, "", name+"@example.com", cfg)
	if err != nil {
		t.Fatal(err)
	}
	var pub bytes.Buffer
	w, err := armor.Encode(&pub, openpgp.PublicKeyType, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := signer.Serialize(w); err != nil {
		t.Fatal(err)
	}
	_ = w.Close()
	u := &fakeTFUpstream{name: name, signer: signer, pubKey: pub.String()}

	var sig bytes.Buffer
	if err := openpgp.DetachSign(&sig, signer, bytes.NewReader(u.sums()), cfg); err != nil {
		t.Fatal(err)
	}

	record := func(auths *[]string, hits *atomic.Int32, r *http.Request) {
		hits.Add(1)
		u.mu.Lock()
		*auths = append(*auths, r.Header.Get("Authorization"))
		u.mu.Unlock()
	}
	u.cdn = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		record(&u.cdnAuths, &u.cdnHits, r)
		if _, hook := u.hooks(); hook != nil && hook(w, r) {
			return
		}
		switch r.URL.Path {
		case "/zip":
			u.zipHits.Add(1)
			_, _ = w.Write(tfZipBytes(name))
		case "/shasums":
			_, _ = w.Write(u.sums())
		case "/sig":
			_, _ = w.Write(sig.Bytes())
		case "/vpc.tar.gz":
			_, _ = w.Write([]byte("module-from-" + name))
		default:
			http.NotFound(w, r)
		}
	}))
	u.api = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		record(&u.apiAuths, &u.apiHits, r)
		if hook, _ := u.hooks(); hook != nil && hook(w, r) {
			return
		}
		switch r.URL.Path {
		case "/.well-known/terraform.json":
			switch u.discovery {
			case "-":
				http.NotFound(w, r)
			case "":
				_, _ = w.Write([]byte(`{"providers.v1":"/v1/providers/","modules.v1":"/v1/modules/"}`))
			default:
				_, _ = w.Write([]byte(u.discovery))
			}
		case "/v1/providers/acme/widget/versions", "/v1/providers/other/thing/versions":
			_, _ = w.Write([]byte(`{"versions":[{"version":"1.0.0","protocols":["5.0"],"from":"` + name + `"}]}`))
		case "/v1/providers/acme/widget/1.0.0/download/linux/amd64":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"protocols": []string{"5.0"}, "os": "linux", "arch": "amd64", "filename": tfZipFilename,
				"download_url": u.cdn.URL + "/zip", "shasums_url": u.cdn.URL + "/shasums", "shasums_signature_url": u.cdn.URL + "/sig",
				"shasum":       strings.Fields(string(u.sums()))[0],
				"signing_keys": map[string]any{"gpg_public_keys": []map[string]string{{"key_id": "k", "ascii_armor": u.pubKey}}},
			})
		case "/v1/modules/acme/vpc/aws/versions", "/v1/modules/other/mod/aws/versions":
			_, _ = w.Write([]byte(`{"modules":[{"versions":[{"version":"1.0.0"}],"from":"` + name + `"}]}`))
		case "/v1/modules/acme/vpc/aws/1.0.0/download":
			if u.moduleAnswer != nil {
				u.moduleAnswer(w, r)
				return
			}
			w.Header().Set("X-Terraform-Get", u.cdn.URL+"/vpc.tar.gz")
			w.WriteHeader(http.StatusNoContent)
		case "/files/vpc.tar.gz":
			_, _ = w.Write([]byte("module-from-" + name + "-same-origin"))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(u.api.Close)
	t.Cleanup(u.cdn.Close)
	return u
}

func (u *fakeTFUpstream) seen(auths *[]string) []string {
	u.mu.Lock()
	defer u.mu.Unlock()
	return append([]string(nil), *auths...)
}

func (u *fakeTFUpstream) apiAuth() []string { return u.seen(&u.apiAuths) }
func (u *fakeTFUpstream) cdnAuth() []string { return u.seen(&u.cdnAuths) }
func (u *fakeTFUpstream) totalHits() int32  { return u.apiHits.Load() + u.cdnHits.Load() }

// tfMirrorEnv is tenant t1 with two Terraform mirrors of different upstreams
// and credentials, served through the real hostname listener.
type tfMirrorEnv struct {
	deps     Deps
	store    *fakeRegistryStore
	storage  *memstore.Store
	resolver *registries.Resolver
	creds    *fakeUpstreamCreds
	denier   *fakeMirrorDenier
	handler  http.Handler
	a, b     *fakeTFUpstream
	regA     registries.Registry
	regB     registries.Registry
}

const (
	tfHostA = "mirror-a." + tfMirrorBaseDomain
	tfHostB = "mirror-b." + tfMirrorBaseDomain
)

func newTFMirrorEnv(t *testing.T) *tfMirrorEnv {
	t.Helper()
	env := &tfMirrorEnv{
		store:   newFakeRegistryStore(),
		storage: memstore.New(),
		creds:   &fakeUpstreamCreds{},
		denier:  &fakeMirrorDenier{},
		a:       newFakeTFUpstream(t, "a"),
		b:       newFakeTFUpstream(t, "b"),
	}
	env.creds.put(tfHostTenant, "cred-a", "bearer", "secret-a")
	env.creds.put(tfHostTenant, "cred-b", "bearer", "secret-b")
	env.regA = env.addMirror(t, "mirror-a", env.a.api.URL, "cred-a", nil)
	env.regB = env.addMirror(t, "mirror-b", env.b.api.URL, "cred-b", nil)
	env.resolver = registries.NewResolver(env.store, registries.WithResolverTTL(time.Hour))

	manager := registry.NewManager()
	gw := cache.New(manager, storagetest.Shared{Store: env.storage})
	gw.UpstreamCredentials = env.creds
	env.deps = tfHostDeps(nil)
	env.deps.Registry = manager
	env.deps.Gateway = gw
	env.deps.Usage = &fakeOCIUsageStore{}
	env.deps.MirrorDenier = env.denier
	env.rebuild()
	return env
}

// rebuild makes the handler from the current deps: the listener builds its
// handlers once, so a change to deps needs it.
func (e *tfMirrorEnv) rebuild() {
	e.handler = hostlistener.NewHandler(hostlistener.Config{
		BaseDomain: tfMirrorBaseDomain,
		Resolver:   e.resolver,
		Factories: map[string]hostlistener.HandlerFactory{
			registries.Terraform: func(hostlistener.Env) http.Handler { return NewTerraformHostHandler(e.deps) },
		},
	})
}

func (e *tfMirrorEnv) addMirror(t *testing.T, slug, upstreamURL, credentialID string, settings map[string]any) registries.Registry {
	t.Helper()
	r, err := e.store.Create(context.Background(), registries.Registry{
		TenantID: tfHostTenant, Ecosystem: registries.Terraform, Kind: registries.KindMirror, Slug: slug, DisplayName: slug,
		UpstreamURL: upstreamURL, UpstreamCredentialID: credentialID, Settings: settings,
	})
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// request sends a request to host as the listener would receive it. token ""
// sends no Authorization header.
func (e *tfMirrorEnv) request(method, host, path, token string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, "https://"+host+path, nil)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	e.handler.ServeHTTP(rec, req)
	return rec
}

func (e *tfMirrorEnv) get(host, path string) *httptest.ResponseRecorder {
	return e.request(http.MethodGet, host, path, "kurra_t1")
}

// archive requests a download URL a kurra answer handed out: no credentials,
// as Terraform sends none.
func (e *tfMirrorEnv) archive(host, path string) *httptest.ResponseRecorder {
	return e.request(http.MethodGet, host, path, "")
}

// providerLocations fetches the download metadata of acme/widget from host and
// returns the three kurra download URLs in it.
func (e *tfMirrorEnv) providerLocations(t *testing.T, host string) (zip, shasums, sig string) {
	t.Helper()
	rec := e.get(host, "/terraform/providers/v1/acme/widget/1.0.0/download/linux/amd64")
	if rec.Code != http.StatusOK {
		t.Fatalf("download metadata: status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var doc map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &doc); err != nil {
		t.Fatal(err)
	}
	str := func(k string) string { s, _ := doc[k].(string); return s }
	return str("download_url"), str("shasums_url"), str("shasums_signature_url")
}

// moduleLocation fetches the download answer of acme/vpc/aws from host.
func (e *tfMirrorEnv) moduleLocation(t *testing.T, host string) string {
	t.Helper()
	rec := e.get(host, "/terraform/modules/v1/acme/vpc/aws/1.0.0/download")
	if rec.Code != http.StatusNoContent {
		t.Fatalf("module download: status = %d, body = %s", rec.Code, rec.Body.String())
	}
	return rec.Header().Get("X-Terraform-Get")
}

// Two mirrors of one tenant, with different upstreams and credentials, each
// serve their own registry's answers and files and send their own credential to
// their registry's host only, never to the host the files are fetched from.
func TestTerraformMirrors_AreIndependent(t *testing.T) {
	env := newTFMirrorEnv(t)

	for _, tc := range []struct {
		host string
		up   *fakeTFUpstream
		auth string
	}{
		{tfHostA, env.a, "Bearer secret-a"},
		{tfHostB, env.b, "Bearer secret-b"},
	} {
		rec := env.get(tc.host, "/terraform/providers/v1/acme/widget/versions")
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"from":"`+tc.up.name+`"`) {
			t.Fatalf("%s provider versions: status = %d, body = %s", tc.host, rec.Code, rec.Body.String())
		}
		rec = env.get(tc.host, "/terraform/modules/v1/acme/vpc/aws/versions")
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"from":"`+tc.up.name+`"`) {
			t.Fatalf("%s module versions: status = %d, body = %s", tc.host, rec.Code, rec.Body.String())
		}

		zip, shasums, sig := env.providerLocations(t, tc.host)
		for _, u := range []string{zip, shasums, sig} {
			if !strings.HasPrefix(u, "/terraform/providers/v1/archive/acme/widget/1.0.0/") || strings.Contains(u, tc.up.cdn.URL) {
				t.Fatalf("%s: location %q is not a root-relative kurra URL", tc.host, u)
			}
		}
		if rec := env.archive(tc.host, zip); rec.Code != http.StatusOK || rec.Body.String() != string(tfZipBytes(tc.up.name)) {
			t.Fatalf("%s zip: status = %d, body = %q", tc.host, rec.Code, rec.Body.String())
		}
		if rec := env.archive(tc.host, shasums); rec.Code != http.StatusOK || rec.Body.String() != string(tc.up.sums()) {
			t.Fatalf("%s shasums: status = %d, body = %q", tc.host, rec.Code, rec.Body.String())
		}
		if rec := env.archive(tc.host, sig); rec.Code != http.StatusOK || rec.Body.Len() == 0 {
			t.Fatalf("%s signature: status = %d", tc.host, rec.Code)
		}

		loc := env.moduleLocation(t, tc.host)
		if !strings.HasPrefix(loc, "/terraform/modules/v1/archive/acme/vpc/aws/1.0.0/") || !strings.HasSuffix(loc, "?archive=tar.gz") {
			t.Fatalf("%s: X-Terraform-Get = %q", tc.host, loc)
		}
		if rec := env.archive(tc.host, loc); rec.Code != http.StatusOK || rec.Body.String() != "module-from-"+tc.up.name {
			t.Fatalf("%s module archive: status = %d, body = %q", tc.host, rec.Code, rec.Body.String())
		}

		if len(tc.up.apiAuth()) == 0 {
			t.Fatalf("%s: the registry was not contacted", tc.host)
		}
		for _, got := range tc.up.apiAuth() {
			if got != tc.auth {
				t.Fatalf("%s: registry host saw Authorization %q, want %q", tc.host, got, tc.auth)
			}
		}
		if tc.up.cdnHits.Load() == 0 {
			t.Fatalf("%s: nothing was fetched from the download host", tc.host)
		}
		for _, got := range tc.up.cdnAuth() {
			if got != "" {
				t.Fatalf("%s: download host saw Authorization %q: the credential must stay on the registry host", tc.host, got)
			}
		}
	}
}

// Metadata is cached per registry: with the first mirror's upstream gone, the
// second mirror still answers from its own upstream, and a document served
// stale is the registry's own.
func TestTerraformMirrors_MetadataCacheIsPerRegistry(t *testing.T) {
	env := newTFMirrorEnv(t)
	env.get(tfHostA, "/terraform/providers/v1/acme/widget/versions")
	env.a.api.Close()

	rec := env.get(tfHostB, "/terraform/providers/v1/acme/widget/versions")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"from":"b"`) {
		t.Fatalf("mirror-b: status = %d, body = %s", rec.Code, rec.Body.String())
	}
	rec = env.get(tfHostA, "/terraform/providers/v1/acme/widget/versions")
	if rec.Code != http.StatusOK || rec.Header().Get("X-Kurra-Stale") != "true" || !strings.Contains(rec.Body.String(), `"from":"a"`) {
		t.Fatalf("mirror-a: status = %d, stale = %q, body = %s; want its own stale copy", rec.Code, rec.Header().Get("X-Kurra-Stale"), rec.Body.String())
	}
}

// Files are stored under the registry's own prefix, so removing the registry
// removes its cache, and a second request is a cache hit.
func TestTerraformMirror_FilesAreStoredUnderTheRegistryPrefix(t *testing.T) {
	env := newTFMirrorEnv(t)
	zip, _, _ := env.providerLocations(t, tfHostA)
	for i := 0; i < 2; i++ {
		if rec := env.archive(tfHostA, zip); rec.Code != http.StatusOK {
			t.Fatalf("zip %d: status = %d, body = %s", i, rec.Code, rec.Body.String())
		}
	}
	// A second download metadata answer carries a new token for the same file.
	zip2, _, _ := env.providerLocations(t, tfHostA)
	if rec := env.archive(tfHostA, zip2); rec.Code != http.StatusOK {
		t.Fatalf("zip with a new token: status = %d", rec.Code)
	}
	if n := env.a.zipHits.Load(); n != 1 {
		t.Fatalf("the zip was fetched %d times, want 1 (later requests are cache hits, whichever token they carry)", n)
	}
	page, err := env.storage.ListPrefix(context.Background(), registries.StoragePrefix(env.regA.ID), "", 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Objects) != 1 || env.storage.Len() != 1 {
		t.Fatalf("objects under the registry prefix = %v, store holds %d, want exactly the one zip", page.Objects, env.storage.Len())
	}
}

// A provider archive is held to the SHA-256 the signed SHA256SUMS lists for
// it: bytes that are not those are refused and nothing is stored.
func TestTerraformMirror_RefusesAProviderArchiveThatIsNotTheSignedChecksum(t *testing.T) {
	env := newTFMirrorEnv(t)
	env.a.setHooks(nil, func(w http.ResponseWriter, r *http.Request) bool {
		if r.URL.Path != "/zip" {
			return false
		}
		_, _ = w.Write([]byte("an archive that is not the one that was signed"))
		return true
	})
	zip, _, _ := env.providerLocations(t, tfHostA)
	for i := 0; i < 2; i++ {
		if rec := env.archive(tfHostA, zip); rec.Code != http.StatusBadGateway {
			t.Fatalf("download %d: status = %d, want 502; body = %q", i, rec.Code, rec.Body.String())
		}
	}
	if n := env.storage.Len(); n != 0 {
		t.Fatalf("store holds %d objects after a refused archive, want none", n)
	}
}

func TestTerraformMirror_RemovedMirrorIs404(t *testing.T) {
	env := newTFMirrorEnv(t)
	zip, _, _ := env.providerLocations(t, tfHostA)
	removed, err := env.store.Remove(context.Background(), tfHostTenant, env.regA.ID)
	if err != nil {
		t.Fatal(err)
	}
	env.resolver.Invalidate(removed)

	before := env.a.totalHits()
	for _, path := range []string{
		"/terraform/providers/v1/acme/widget/versions",
		"/terraform/modules/v1/acme/vpc/aws/versions",
		"/terraform/providers/v1/acme/widget/1.0.0/download/linux/amd64",
		zip,
		"/.well-known/terraform.json",
	} {
		if rec := env.get(tfHostA, path); rec.Code != http.StatusNotFound {
			t.Fatalf("GET %s: status = %d, want 404", path, rec.Code)
		}
	}
	if env.a.totalHits() != before {
		t.Fatal("a removed mirror still contacted its upstream")
	}
	if rec := env.get(tfHostB, "/terraform/providers/v1/acme/widget/versions"); rec.Code != http.StatusOK {
		t.Fatalf("mirror-b: status = %d", rec.Code)
	}
}

// A mirror whose credential cannot be resolved fails closed: no anonymous
// request reaches its upstream, on any route, including a download whose URL
// was issued while the credential still resolved.
func TestTerraformMirror_UnresolvableCredentialFailsClosed(t *testing.T) {
	env := newTFMirrorEnv(t)
	zip, _, _ := env.providerLocations(t, tfHostA)
	module := env.moduleLocation(t, tfHostA)
	before := env.a.totalHits()

	// The credential now belongs to another tenant, as if the row pointed at it.
	env.creds.creds = map[string]upstreamcred.Resolved{}
	env.creds.put(tfOtherTenant, "cred-a", "bearer", "secret-a")

	for _, path := range []string{
		"/terraform/providers/v1/acme/widget/versions",
		"/terraform/providers/v1/acme/widget/1.0.0/download/linux/amd64",
		"/terraform/modules/v1/acme/vpc/aws/versions",
		"/terraform/modules/v1/acme/vpc/aws/1.0.0/download",
	} {
		rec := env.get(tfHostA, path)
		if rec.Code != http.StatusBadGateway || !strings.Contains(rec.Body.String(), `"errors"`) {
			t.Fatalf("GET %s: status = %d, body = %s, want a 502 in the registry error shape", path, rec.Code, rec.Body.String())
		}
	}
	for _, path := range []string{zip, module} {
		if rec := env.archive(tfHostA, path); rec.Code != http.StatusBadGateway {
			t.Fatalf("GET %s: status = %d, want 502", path, rec.Code)
		}
	}
	if env.a.totalHits() != before {
		t.Fatalf("%d requests reached the upstream without its credential", env.a.totalHits()-before)
	}
}

// A mirror with no credential fetches anonymously: no Authorization header
// reaches the upstream, not even the client's own token.
func TestTerraformMirror_NoCredentialIsAnonymous(t *testing.T) {
	env := newTFMirrorEnv(t)
	anon := newFakeTFUpstream(t, "anon")
	env.addMirror(t, "anon", anon.api.URL, "", nil)
	host := "anon." + tfMirrorBaseDomain

	env.get(host, "/terraform/providers/v1/acme/widget/versions")
	env.get(host, "/terraform/modules/v1/acme/vpc/aws/versions")
	zip, _, _ := env.providerLocations(t, host)
	if rec := env.archive(host, zip); rec.Code != http.StatusOK {
		t.Fatalf("zip: status = %d", rec.Code)
	}
	if rec := env.archive(host, env.moduleLocation(t, host)); rec.Code != http.StatusOK {
		t.Fatalf("module archive: status = %d", rec.Code)
	}
	if len(anon.apiAuth()) == 0 {
		t.Fatal("the registry was not contacted")
	}
	for _, got := range append(anon.apiAuth(), anon.cdnAuth()...) {
		if got != "" {
			t.Fatalf("anonymous mirror sent Authorization %q", got)
		}
	}
}

// A file the registry serves from its own origin (a private registry hosting
// its archives itself) is fetched with the registry's credential.
func TestTerraformMirror_CredentialGoesToTheRegistryOwnOrigin(t *testing.T) {
	env := newTFMirrorEnv(t)
	env.a.moduleAnswer = func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Terraform-Get", "/files/vpc.tar.gz")
		w.WriteHeader(http.StatusNoContent)
	}
	loc := env.moduleLocation(t, tfHostA)
	if !strings.HasPrefix(loc, "/terraform/modules/v1/archive/acme/vpc/aws/1.0.0/") {
		t.Fatalf("X-Terraform-Get = %q: a relative archive on the registry should be cached", loc)
	}
	if rec := env.archive(tfHostA, loc); rec.Code != http.StatusOK || rec.Body.String() != "module-from-a-same-origin" {
		t.Fatalf("status = %d, body = %q", rec.Code, rec.Body.String())
	}
	for _, got := range env.a.apiAuth() {
		if got != "Bearer secret-a" {
			t.Fatalf("registry origin saw Authorization %q", got)
		}
	}
}

// A download URL opens exactly what it was issued for. An edited address or
// version, another kind of file, another registry's host, another tenant's
// token and a garbled token are all refused, and nothing is fetched.
func TestTerraformMirror_DownloadTokensAreBound(t *testing.T) {
	env := newTFMirrorEnv(t)
	zip, shasums, _ := env.providerLocations(t, tfHostA)
	module := env.moduleLocation(t, tfHostA)
	before := env.a.totalHits() + env.b.totalHits()

	tokenOf := func(u string) string {
		u = strings.SplitN(u, "?", 2)[0]
		return u[strings.LastIndex(u, "/")+1:]
	}
	zipTok, shaTok, modTok := tokenOf(zip), tokenOf(shasums), tokenOf(module)
	for name, tc := range map[string]struct{ host, path string }{
		"another namespace":       {tfHostA, "/terraform/providers/v1/archive/other/widget/1.0.0/linux/amd64/" + zipTok},
		"another type":            {tfHostA, "/terraform/providers/v1/archive/acme/gadget/1.0.0/linux/amd64/" + zipTok},
		"another version":         {tfHostA, "/terraform/providers/v1/archive/acme/widget/1.0.1/linux/amd64/" + zipTok},
		"another platform":        {tfHostA, "/terraform/providers/v1/archive/acme/widget/1.0.0/darwin/arm64/" + zipTok},
		"another registry":        {tfHostB, "/terraform/providers/v1/archive/acme/widget/1.0.0/linux/amd64/" + zipTok},
		"a zip token as shasums":  {tfHostA, "/terraform/providers/v1/archive/acme/widget/1.0.0/shasums/" + zipTok},
		"a shasums token as sig":  {tfHostA, "/terraform/providers/v1/archive/acme/widget/1.0.0/signature/" + shaTok},
		"a module token as a zip": {tfHostA, "/terraform/providers/v1/archive/acme/widget/1.0.0/linux/amd64/" + modTok},
		"a zip token as a module": {tfHostA, "/terraform/modules/v1/archive/acme/vpc/aws/1.0.0/" + zipTok},
		"another module":          {tfHostA, "/terraform/modules/v1/archive/acme/other/aws/1.0.0/" + modTok},
		"another module system":   {tfHostA, "/terraform/modules/v1/archive/acme/vpc/azurerm/1.0.0/" + modTok},
		"a garbled token":         {tfHostA, "/terraform/providers/v1/archive/acme/widget/1.0.0/linux/amd64/" + zipTok + "x"},
		"no token":                {tfHostA, "/terraform/providers/v1/archive/acme/widget/1.0.0/linux/amd64/x"},
	} {
		if rec := env.archive(tc.host, tc.path); rec.Code != http.StatusUnauthorized {
			t.Errorf("%s: status = %d, want 401", name, rec.Code)
		}
	}

	// A token of another tenant is refused on this tenant's registry.
	foreign := tfregistry.EncodeMirrorURL(tfregistry.MirrorTarget{
		Kind: tfregistry.MirrorModule, RegistryID: env.regA.ID, Namespace: "acme", Name: "vpc", System: "aws", Version: "1.0.0",
	}, env.a.cdn.URL+"/vpc.tar.gz", tfOtherTenant, "org2")
	if rec := env.archive(tfHostA, "/terraform/modules/v1/archive/acme/vpc/aws/1.0.0/"+foreign); rec.Code != http.StatusUnauthorized {
		t.Errorf("another tenant's token: status = %d, want 401", rec.Code)
	}
	// A token a client crafted itself is not signed by kurra.
	if rec := env.archive(tfHostA, "/terraform/modules/v1/archive/acme/vpc/aws/1.0.0/aHR0cDovLzEyNy4wLjAuMS8.AAAA"); rec.Code != http.StatusUnauthorized {
		t.Errorf("crafted token: status = %d, want 401", rec.Code)
	}
	if got := env.a.totalHits() + env.b.totalHits(); got != before {
		t.Fatalf("%d upstream requests were made for refused downloads", got-before)
	}
}

// A request path that is not a plain address, version or platform is refused
// before anything is fetched.
func TestTerraformMirror_RefusesMalformedSegments(t *testing.T) {
	env := newTFMirrorEnv(t)
	for _, path := range []string{
		"/terraform/providers/v1/ac%3Fme/widget/versions",
		"/terraform/providers/v1/acme/wid%23get/versions",
		"/terraform/providers/v1/acme/widget/1.0.0%2F..%2Fx/download/linux/amd64",
		"/terraform/providers/v1/acme/widget/1.0.0/download/li%3Fnux/amd64",
		"/terraform/modules/v1/acme/vpc/a%2Fws/versions",
		"/terraform/modules/v1/acme/vpc/aws/..%2Fx/download",
	} {
		if rec := env.get(tfHostA, path); rec.Code != http.StatusNotFound {
			t.Errorf("GET %s: status = %d, want 404", path, rec.Code)
		}
	}
	if env.a.totalHits() != 0 {
		t.Fatalf("%d requests reached the upstream", env.a.totalHits())
	}
}

// What the upstream answers is turned into what a Terraform client can act on:
// a missing document is a 404, a refused credential is a 502 (it would read as
// a bad kurra token), and an unavailable upstream with nothing cached is a 502.
func TestTerraformMirror_UpstreamStatuses(t *testing.T) {
	for _, tc := range []struct {
		upstream, want int
	}{
		{http.StatusNotFound, http.StatusNotFound},
		{http.StatusGone, http.StatusNotFound},
		{http.StatusUnauthorized, http.StatusBadGateway},
		{http.StatusForbidden, http.StatusBadGateway},
		{http.StatusInternalServerError, http.StatusBadGateway},
		{http.StatusTooManyRequests, http.StatusBadGateway},
	} {
		env := newTFMirrorEnv(t)
		// Discovery succeeds, then the document itself answers tc.upstream.
		env.a.setHooks(func(w http.ResponseWriter, r *http.Request) bool {
			if r.URL.Path == "/.well-known/terraform.json" {
				return false
			}
			w.WriteHeader(tc.upstream)
			return true
		}, nil)
		rec := env.get(tfHostA, "/terraform/providers/v1/acme/widget/versions")
		if rec.Code != tc.want || !strings.Contains(rec.Body.String(), `"errors"`) {
			t.Errorf("upstream %d: status = %d, body = %s, want %d in the registry error shape", tc.upstream, rec.Code, rec.Body.String(), tc.want)
		}
	}
}

// The registry's discovery document decides where the services are, relative or
// absolute; a registry with none uses /v1/providers and /v1/modules, which is
// what the seeded mirror of the public registry relies on.
func TestTerraformMirror_ServicesFromDiscovery(t *testing.T) {
	for name, discovery := range map[string]string{
		"conventional paths without a discovery document": "-",
		"the document's own paths":                        `{"providers.v1":"/api/p/","modules.v1":"/api/m/"}`,
		"a relative service location":                     `{"providers.v1":"../v1/providers/","modules.v1":"../v1/modules/"}`,
	} {
		t.Run(name, func(t *testing.T) {
			env := newTFMirrorEnv(t)
			env.a.discovery = discovery
			if strings.Contains(discovery, "/api/") {
				// Serve the services where the document says.
				env.a.setHooks(func(w http.ResponseWriter, r *http.Request) bool {
					r.URL.Path = strings.NewReplacer("/api/p/", "/v1/providers/", "/api/m/", "/v1/modules/").Replace(r.URL.Path)
					return false
				}, nil)
			}
			for _, path := range []string{"/terraform/providers/v1/acme/widget/versions", "/terraform/modules/v1/acme/vpc/aws/versions"} {
				if rec := env.get(tfHostA, path); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"from":"a"`) {
					t.Fatalf("GET %s: status = %d, body = %s", path, rec.Code, rec.Body.String())
				}
			}
		})
	}
}

func TestTerraformMirror_UnusableDiscoveryIs502(t *testing.T) {
	for name, discovery := range map[string]string{
		"not json":          `<html>`,
		"a non-http scheme": `{"providers.v1":"file:///etc/","modules.v1":"/v1/modules/"}`,
	} {
		env := newTFMirrorEnv(t)
		env.a.discovery = discovery
		if rec := env.get(tfHostA, "/terraform/providers/v1/acme/widget/versions"); rec.Code != http.StatusBadGateway {
			t.Errorf("%s: status = %d, want 502", name, rec.Code)
		}
	}
}

// A registry whose discovery names no module service has no modules.
func TestTerraformMirror_MissingServiceIs502(t *testing.T) {
	env := newTFMirrorEnv(t)
	env.a.discovery = `{"providers.v1":"/v1/providers/"}`
	if rec := env.get(tfHostA, "/terraform/modules/v1/acme/vpc/aws/versions"); rec.Code != http.StatusBadGateway {
		t.Fatalf("status = %d, want 502", rec.Code)
	}
	if rec := env.get(tfHostA, "/terraform/providers/v1/acme/widget/versions"); rec.Code != http.StatusOK {
		t.Fatalf("provider versions: status = %d", rec.Code)
	}
}

// Whatever the upstream's module download answer carries, the client gets a
// 204 and a location: a 200 body, and use_registry_credentials in it, are never
// relayed.
func TestTerraformMirror_ModuleDownloadIsNormalised(t *testing.T) {
	env := newTFMirrorEnv(t)
	env.a.moduleAnswer = func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"location":"` + env.a.cdn.URL + `/vpc.tar.gz","use_registry_credentials":true}`))
	}
	rec := env.get(tfHostA, "/terraform/modules/v1/acme/vpc/aws/1.0.0/download")
	if rec.Code != http.StatusNoContent || rec.Body.Len() != 0 || strings.Contains(rec.Header().Get("X-Terraform-Get"), "use_registry_credentials") {
		t.Fatalf("status = %d, body = %q, headers = %v", rec.Code, rec.Body.String(), rec.Header())
	}
	if !strings.HasPrefix(rec.Header().Get("X-Terraform-Get"), "/terraform/modules/v1/archive/") {
		t.Fatalf("X-Terraform-Get = %q", rec.Header().Get("X-Terraform-Get"))
	}
}

// The go-getter directives of the upstream's location are for the client: the
// archive type is kept as a hint and the checksum is passed on, and neither is
// part of the URL kurra fetches.
func TestTerraformMirror_ModuleDownloadKeepsArchiveHintAndChecksum(t *testing.T) {
	env := newTFMirrorEnv(t)
	var fetched atomic.Value
	env.a.setHooks(nil, func(w http.ResponseWriter, r *http.Request) bool {
		fetched.Store(r.URL.RequestURI())
		_, _ = w.Write([]byte("module-bytes"))
		return true
	})
	env.a.moduleAnswer = func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Terraform-Get", env.a.cdn.URL+"/api/file?token=abc&archive=tgz&checksum=sha256:0123")
		w.WriteHeader(http.StatusNoContent)
	}
	loc := env.moduleLocation(t, tfHostA)
	if !strings.HasSuffix(loc, "?archive=tgz&checksum=sha256%3A0123") {
		t.Fatalf("X-Terraform-Get = %q, want the hint and the checksum", loc)
	}
	if rec := env.archive(tfHostA, loc); rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	if got, _ := fetched.Load().(string); got != "/api/file?token=abc" {
		t.Fatalf("kurra fetched %q, want the upstream's own URL without go-getter directives", got)
	}
}

// A source kurra cannot cache is the client's to fetch from its own host,
// unless the registry blocks that.
func TestTerraformMirror_ModulePassthrough(t *testing.T) {
	const git = "git::https://github.com/acme/vpc.git?ref=v1.0.0"
	env := newTFMirrorEnv(t)
	env.a.moduleAnswer = func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Terraform-Get", git)
		w.WriteHeader(http.StatusNoContent)
	}
	if got := env.moduleLocation(t, tfHostA); got != git {
		t.Fatalf("X-Terraform-Get = %q, want the source unchanged", got)
	}

	blocked := newFakeTFUpstream(t, "blocked")
	blocked.moduleAnswer = env.a.moduleAnswer
	env.addMirror(t, "blocked", blocked.api.URL, "", map[string]any{"module_passthrough": "block"})
	rec := env.get("blocked."+tfMirrorBaseDomain, "/terraform/modules/v1/acme/vpc/aws/1.0.0/download")
	if rec.Code != http.StatusBadGateway || !strings.Contains(rec.Body.String(), registries.SettingModulePassthrough) {
		t.Fatalf("blocked: status = %d, body = %s, want a 502 naming the setting", rec.Code, rec.Body.String())
	}
	if rec.Header().Get("X-Terraform-Get") != "" {
		t.Fatal("a blocked source was still handed to the client")
	}
}

// An upstream whose archive cannot be told from its URL is passed through
// rather than guessed at.
func TestTerraformMirror_ModuleWithoutArchiveTypeIsPassedThrough(t *testing.T) {
	env := newTFMirrorEnv(t)
	env.a.moduleAnswer = func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Terraform-Get", "https://api.example.com/tarball/v1")
		w.WriteHeader(http.StatusNoContent)
	}
	if got := env.moduleLocation(t, tfHostA); got != "https://api.example.com/tarball/v1" {
		t.Fatalf("X-Terraform-Get = %q", got)
	}
}

// HEAD of a download answers with the exact length and fills the cache; a
// bad token is still a 401.
func TestTerraformMirror_HeadOfADownload(t *testing.T) {
	env := newTFMirrorEnv(t)
	loc := env.moduleLocation(t, tfHostA)
	rec := env.request(http.MethodHead, tfHostA, loc, "")
	if rec.Code != http.StatusOK || rec.Body.Len() != 0 || rec.Header().Get("Content-Length") != fmt.Sprint(len("module-from-a")) {
		t.Fatalf("status = %d, body = %q, Content-Length = %q", rec.Code, rec.Body.String(), rec.Header().Get("Content-Length"))
	}
	if rec := env.request(http.MethodHead, tfHostA, strings.Replace(loc, "?", "x?", 1), ""); rec.Code != http.StatusUnauthorized {
		t.Fatalf("tampered token: status = %d, want 401", rec.Code)
	}
}

// A provider zip that does not match its signed SHA256SUMS is never served.
func TestTerraformMirror_TamperedProviderIsRefused(t *testing.T) {
	env := newTFMirrorEnv(t)
	zip, _, _ := env.providerLocations(t, tfHostA)
	env.a.setHooks(nil, func(w http.ResponseWriter, r *http.Request) bool {
		if r.URL.Path != "/zip" {
			return false
		}
		_, _ = w.Write([]byte("tampered"))
		return true
	})
	if rec := env.archive(tfHostA, zip); rec.Code == http.StatusOK {
		t.Fatalf("status = %d, body = %q: a zip that does not match its SHA256SUMS was served", rec.Code, rec.Body.String())
	}
	if env.storage.Len() != 0 {
		t.Fatal("a tampered zip was cached")
	}
}

// The mirror takes no writes.
func TestTerraformMirror_WritesAreRefused(t *testing.T) {
	env := newTFMirrorEnv(t)
	for _, method := range []string{http.MethodPost, http.MethodPut, http.MethodDelete} {
		rec := env.request(method, tfHostA, "/terraform/modules/v1/acme/vpc/aws/versions", "kurra_t1")
		if rec.Code != http.StatusMethodNotAllowed && rec.Code != http.StatusNotFound {
			t.Errorf("%s: status = %d, want 405 or 404", method, rec.Code)
		}
	}
	if env.a.totalHits() != 0 {
		t.Fatalf("%d requests reached the upstream", env.a.totalHits())
	}
}
