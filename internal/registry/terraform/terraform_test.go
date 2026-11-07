package terraform

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/kurra-dev/kurra/internal/registry"
)

func zipTarget() MirrorTarget {
	return MirrorTarget{Kind: MirrorProviderZip, RegistryID: "r1", Namespace: "acme", Name: "widget", Version: "1.0.0", OS: "linux", Arch: "amd64"}
}

func TestMirrorToken_RoundTrip(t *testing.T) {
	for _, u := range []string{
		"https://releases.hashicorp.com/terraform-provider-random/3.7.2/terraform-provider-random_3.7.2_linux_amd64.zip",
		"https://github.com/terraform-aws-modules/terraform-aws-vpc/archive/refs/tags/v5.19.0.zip",
		"https://example.com/path?with=query&and=params|pipes",
	} {
		enc := EncodeMirrorURL(zipTarget(), u, "tenant1", "org1")
		gotURL, gotTenant, gotOrg, err := DecodeMirrorURL(zipTarget(), enc)
		if err != nil {
			t.Fatalf("DecodeMirrorURL(%q): %v", enc, err)
		}
		if gotURL != u || gotTenant != "tenant1" || gotOrg != "org1" {
			t.Errorf("round trip = %q, %q, %q; want %q, tenant1, org1", gotURL, gotTenant, gotOrg, u)
		}
	}
}

// A token opens only the route it was signed for: another registry, kind of
// file, address, version or platform is refused.
func TestMirrorToken_BoundToItsTarget(t *testing.T) {
	enc := EncodeMirrorURL(zipTarget(), "https://example.com/a.zip", "t1", "o1")
	for name, mutate := range map[string]func(*MirrorTarget){
		"registry": func(m *MirrorTarget) { m.RegistryID = "r2" },
		"kind":     func(m *MirrorTarget) { m.Kind = MirrorProviderShasums },
		"address":  func(m *MirrorTarget) { m.Namespace = "other" },
		"type":     func(m *MirrorTarget) { m.Name = "gadget" },
		"version":  func(m *MirrorTarget) { m.Version = "1.0.1" },
		"os":       func(m *MirrorTarget) { m.OS = "darwin" },
		"arch":     func(m *MirrorTarget) { m.Arch = "arm64" },
	} {
		target := zipTarget()
		mutate(&target)
		if _, _, _, err := DecodeMirrorURL(target, enc); err == nil {
			t.Errorf("a token signed for another %s was accepted", name)
		}
	}
}

func TestMirrorToken_RejectsClientCraftedURL(t *testing.T) {
	crafted := base64.RawURLEncoding.EncodeToString([]byte("u=http://169.254.169.254/latest/meta-data/"))
	if _, _, _, err := DecodeMirrorURL(zipTarget(), crafted); err == nil {
		t.Fatal("an unsigned, client-crafted value was accepted")
	}
	if _, _, _, err := DecodeMirrorURL(zipTarget(), crafted+".AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"); err == nil {
		t.Fatal("a bogus signature was accepted")
	}
	real := EncodeMirrorURL(zipTarget(), "https://releases.hashicorp.com/real.zip", "t1", "o1")
	_, realSig, _ := strings.Cut(real, ".")
	if _, _, _, err := DecodeMirrorURL(zipTarget(), crafted+"."+realSig); err == nil {
		t.Fatal("a signature of a different payload was accepted")
	}
}

func TestMirrorToken_HostedTokenIsNotAMirrorToken(t *testing.T) {
	hosted := EncodeHostedToken(HostedToken{Kind: HostedProviderZip, RegistryID: "r1"}, "t1", "o1")
	if _, _, _, err := DecodeMirrorURL(zipTarget(), hosted); err == nil {
		t.Fatal("a hosted registry's token was accepted as a mirror's")
	}
}

func TestAdapterFetch_FetchesPlainPath(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/module.tar.gz" {
			t.Errorf("unexpected upstream path: %s", r.URL.Path)
		}
		_, _ = w.Write([]byte("archive-bytes"))
	}))
	defer upstream.Close()

	a := NewForUpstream(upstream.URL, upstream.Client())
	rc, err := a.Fetch(context.Background(), registry.Artifact{Ecosystem: "terraform", Name: "modules/a/b/c", Path: upstream.URL + "/module.tar.gz"})
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	defer func() { _ = rc.Close() }()
	if body, _ := io.ReadAll(rc); string(body) != "archive-bytes" {
		t.Fatalf("body = %q", body)
	}
}

func TestAdapterFetch_UpstreamError(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusNotFound) }))
	defer upstream.Close()

	_, err := NewForUpstream(upstream.URL, upstream.Client()).Fetch(context.Background(), registry.Artifact{Ecosystem: "terraform", Path: upstream.URL + "/missing.zip"})
	var st *registry.ErrUpstreamStatus
	if err == nil || !asStatus(err, &st) || st.StatusCode != http.StatusNotFound {
		t.Fatalf("err = %v, want an upstream 404", err)
	}
}

func asStatus(err error, target **registry.ErrUpstreamStatus) bool {
	st, ok := err.(*registry.ErrUpstreamStatus)
	if ok {
		*target = st
	}
	return ok
}

func TestAdapterFetch_BadPath(t *testing.T) {
	a := NewForUpstream("https://registry.example.com", nil)
	if _, err := a.Fetch(context.Background(), registry.Artifact{Ecosystem: "terraform", Path: "://not-a-valid-url"}); err == nil {
		t.Fatal("expected an error for an unparseable Path")
	}
}

func TestAdapterName(t *testing.T) {
	if (&Adapter{}).Name() != "terraform" {
		t.Fatal("expected Name() to return \"terraform\"")
	}
}

// recordedAuth is a server that records the Authorization header of every
// request it sees.
func recordedAuth(t *testing.T, body string) (*httptest.Server, func() []string) {
	t.Helper()
	var seen atomic.Pointer[[]string]
	seen.Store(&[]string{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		for {
			old := seen.Load()
			next := append(append([]string(nil), *old...), r.Header.Get("Authorization"))
			if seen.CompareAndSwap(old, &next) {
				break
			}
		}
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	return srv, func() []string { return *seen.Load() }
}

// The registry's credential goes to the registry's own origin and to no other
// host, including a download location the registry named.
func TestAdapterFetchWithCredential_OnlyToTheRegistryOrigin(t *testing.T) {
	registrySrv, registryAuth := recordedAuth(t, "from-registry")
	cdn, cdnAuth := recordedAuth(t, "from-cdn")
	a := NewForUpstream(registrySrv.URL, http.DefaultClient)
	cred := registry.Credential{Scheme: "bearer", Token: "s3cret"}

	for _, u := range []string{registrySrv.URL + "/m.tgz", cdn.URL + "/m.tgz"} {
		rc, err := a.FetchWithCredential(context.Background(), registry.Artifact{Ecosystem: "terraform", Name: "modules/a/b/c", Path: u}, cred)
		if err != nil {
			t.Fatal(err)
		}
		_ = rc.Close()
	}
	if got := registryAuth(); len(got) != 1 || got[0] != "Bearer s3cret" {
		t.Errorf("registry origin saw %q, want the credential once", got)
	}
	if got := cdnAuth(); len(got) != 1 || got[0] != "" {
		t.Errorf("another host saw %q, want no Authorization", got)
	}
}

func moduleDownloadAdapter(t *testing.T, handler http.HandlerFunc) *Adapter {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	return NewForUpstream(srv.URL, srv.Client()).WithServices(srv.URL+"/v1/providers/", srv.URL+"/v1/modules/")
}

func fetchModuleDownload(t *testing.T, a *Adapter) registry.MetadataResult {
	t.Helper()
	res, err := a.FetchMetadata(context.Background(), registry.Artifact{Ecosystem: "terraform", Name: ModuleName("acme", "vpc", "aws"), Version: "1.2.0", Path: ModuleDownloadPath}, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func locationOf(t *testing.T, res registry.MetadataResult) string {
	t.Helper()
	var doc map[string]string
	if err := json.Unmarshal(res.Body, &doc); err != nil {
		t.Fatalf("body %q: %v", res.Body, err)
	}
	if len(doc) != 1 {
		t.Fatalf("body %q has more than a location", res.Body)
	}
	return doc["location"]
}

func TestFetchMetadata_ModuleDownloadNormalisation(t *testing.T) {
	t.Run("header on a 204", func(t *testing.T) {
		a := moduleDownloadAdapter(t, func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/v1/modules/acme/vpc/aws/1.2.0/download" {
				t.Errorf("path = %s", r.URL.Path)
			}
			w.Header().Set("X-Terraform-Get", "https://cdn.example.com/vpc.tar.gz?archive=tgz")
			w.WriteHeader(http.StatusNoContent)
		})
		res := fetchModuleDownload(t, a)
		if res.StatusCode != http.StatusOK || locationOf(t, res) != "https://cdn.example.com/vpc.tar.gz?archive=tgz" {
			t.Fatalf("result = %d %s", res.StatusCode, res.Body)
		}
	})
	t.Run("a 200 with a location never relays its other fields", func(t *testing.T) {
		a := moduleDownloadAdapter(t, func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(`{"location":"https://cdn.example.com/vpc.zip","use_registry_credentials":true}`))
		})
		res := fetchModuleDownload(t, a)
		if strings.Contains(string(res.Body), "use_registry_credentials") || locationOf(t, res) != "https://cdn.example.com/vpc.zip" {
			t.Fatalf("body = %s", res.Body)
		}
	})
	t.Run("a relative location is resolved against the request", func(t *testing.T) {
		a := moduleDownloadAdapter(t, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("X-Terraform-Get", "/files/vpc.tar.gz")
			w.WriteHeader(http.StatusNoContent)
		})
		res := fetchModuleDownload(t, a)
		if got := locationOf(t, res); !strings.HasPrefix(got, "http://127.0.0.1:") || !strings.HasSuffix(got, "/files/vpc.tar.gz") {
			t.Fatalf("location = %q", got)
		}
	})
	t.Run("a forced getter is left alone", func(t *testing.T) {
		a := moduleDownloadAdapter(t, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("X-Terraform-Get", "git::https://github.com/acme/vpc.git?ref=v1.2.0")
			w.WriteHeader(http.StatusNoContent)
		})
		if got := locationOf(t, fetchModuleDownload(t, a)); got != "git::https://github.com/acme/vpc.git?ref=v1.2.0" {
			t.Fatalf("location = %q", got)
		}
	})
	t.Run("an answer with no location is an error", func(t *testing.T) {
		a := moduleDownloadAdapter(t, func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusNoContent) })
		if _, err := a.FetchMetadata(context.Background(), registry.Artifact{Name: ModuleName("acme", "vpc", "aws"), Version: "1.2.0", Path: ModuleDownloadPath}, nil, ""); err == nil {
			t.Fatal("want an error")
		}
	})
	t.Run("other statuses are reported without a body", func(t *testing.T) {
		a := moduleDownloadAdapter(t, func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"errors":["upstream internals"]}`))
		})
		if res := fetchModuleDownload(t, a); res.StatusCode != http.StatusNotFound || len(res.Body) != 0 {
			t.Fatalf("result = %d %s", res.StatusCode, res.Body)
		}
	})
}

func TestMetadataURL(t *testing.T) {
	a := NewForUpstream("https://registry.example.com/", nil).WithServices("https://registry.example.com/v1/providers/", "https://registry.example.com/v1/modules")
	for _, tc := range []struct {
		art  registry.Artifact
		want string
	}{
		{registry.Artifact{Path: DiscoveryPath}, "https://registry.example.com/.well-known/terraform.json"},
		{registry.Artifact{Name: ProviderName("hashicorp", "random"), Path: VersionsPath}, "https://registry.example.com/v1/providers/hashicorp/random/versions"},
		{registry.Artifact{Name: ProviderName("hashicorp", "random"), Version: "3.7.2", Path: "download/linux/amd64"}, "https://registry.example.com/v1/providers/hashicorp/random/3.7.2/download/linux/amd64"},
		{registry.Artifact{Name: ModuleName("acme", "vpc", "aws"), Path: VersionsPath}, "https://registry.example.com/v1/modules/acme/vpc/aws/versions"},
		{registry.Artifact{Name: ModuleName("acme", "vpc", "aws"), Version: "1.0.0+b", Path: ModuleDownloadPath}, "https://registry.example.com/v1/modules/acme/vpc/aws/1.0.0+b/download"},
	} {
		got, err := a.MetadataURL(tc.art)
		if err != nil || got != tc.want {
			t.Errorf("MetadataURL(%+v) = %q, %v; want %q", tc.art, got, err, tc.want)
		}
	}
	for _, art := range []registry.Artifact{
		{Name: ProviderName("..", "random"), Path: VersionsPath},
		{Name: ProviderName("a", "b/c"), Path: VersionsPath},
		{Name: ProviderName("a", "b"), Version: "../x", Path: "download/linux/amd64"},
		{Name: ProviderName("a", "b"), Version: "1.0.0", Path: "download/linux/amd64/extra"},
		{Name: ModuleName("a", "b", "c?x"), Path: VersionsPath},
		{Name: ModuleName("a", "b", "c"), Version: "1.0.0/..", Path: ModuleDownloadPath},
		{Name: "npm/left-pad", Path: VersionsPath},
	} {
		if got, err := a.MetadataURL(art); err == nil {
			t.Errorf("MetadataURL(%+v) = %q, want an error", art, got)
		}
	}
	if _, err := NewForUpstream("https://registry.example.com", nil).MetadataURL(registry.Artifact{Name: ProviderName("a", "b"), Path: VersionsPath}); err != ErrNoService {
		t.Errorf("without a providers service, err = %v, want ErrNoService", err)
	}
}

func TestParseDiscovery(t *testing.T) {
	got, err := ParseDiscovery([]byte(`{"providers.v1":"/v1/providers/","modules.v1":"https://modules.example.com/v1/modules/","login.v1":{"client":"x"}}`), "https://registry.example.com/.well-known/terraform.json")
	if err != nil || got.Providers != "https://registry.example.com/v1/providers" || got.Modules != "https://modules.example.com/v1/modules" {
		t.Fatalf("got %+v, %v", got, err)
	}
	got, err = ParseDiscovery([]byte(`{"providers.v1":"./providers/"}`), "https://registry.example.com/api/.well-known/terraform.json")
	if err != nil || got.Providers != "https://registry.example.com/api/.well-known/providers" || got.Modules != "" {
		t.Fatalf("relative: got %+v, %v", got, err)
	}
	for _, bad := range []string{`not json`, `{"providers.v1":"file:///etc/passwd"}`, `{"modules.v1":"gopher://x/"}`} {
		if _, err := ParseDiscovery([]byte(bad), "https://registry.example.com/.well-known/terraform.json"); err == nil {
			t.Errorf("ParseDiscovery(%s) succeeded", bad)
		}
	}
}

// Two registries serving one address keep separate verified SHA256SUMS:
// registries that rebuild a provider have different sums for it.
func TestVerifyProviderArchive_VerificationIsPerRegistry(t *testing.T) {
	signer := newTestEntity(t)
	pubKey := armoredPublicKey(t, signer)
	zip := []byte("fake provider zip contents")
	filename := "terraform-provider-widget_6.0.0-perreg_linux_amd64.zip"

	var sums bytes.Buffer
	fmt.Fprintf(&sums, "%s  %s\n", sha256Hex(zip), filename)
	sig := detachSign(t, signer, sums.Bytes())
	srv := newTFTestServer(t, "acme", "widget", "6.0.0-perreg", pubKey, zip, sums.Bytes(), sig)
	defer srv.Close()

	base := &Adapter{Client: http.DefaultClient, ProvidersURL: srv.URL + "/v1/providers"}
	art := registry.Artifact{Ecosystem: "terraform", Name: ProviderName("acme", "widget"), Version: "6.0.0-perreg", Platform: "linux_amd64", Path: srv.URL + "/zip"}
	for _, id := range []string{"reg-a", "reg-a", "reg-b"} {
		rc, err := base.WithRegistryID(id).Fetch(context.Background(), art)
		if err != nil {
			t.Fatal(err)
		}
		_ = rc.Close()
	}
	if got := atomic.LoadInt64(srv.hits["shasums"]); got != 2 {
		t.Fatalf("shasums fetched %d times, want 2 (once per registry)", got)
	}
}

// The registry's credential reaches its provider service when verification
// re-fetches the download metadata, and no other host.
func TestFetchVerifiedProviderArchive_CredentialOnlyToRegistryOrigin(t *testing.T) {
	signer := newTestEntity(t)
	zip := []byte("zip")
	filename := "terraform-provider-widget_7.0.0-cred_linux_amd64.zip"
	var sums bytes.Buffer
	fmt.Fprintf(&sums, "%s  %s\n", sha256Hex(zip), filename)
	sig := detachSign(t, signer, sums.Bytes())

	var cdnAuth, registryAuth atomic.Value
	cdn := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cdnAuth.Store(r.Header.Get("Authorization"))
		switch r.URL.Path {
		case "/zip":
			_, _ = w.Write(zip)
		case "/shasums":
			_, _ = w.Write(sums.Bytes())
		case "/sig":
			_, _ = w.Write(sig)
		}
	}))
	defer cdn.Close()
	reg := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		registryAuth.Store(r.Header.Get("Authorization"))
		_ = json.NewEncoder(w).Encode(map[string]any{
			"filename": filename, "download_url": cdn.URL + "/zip",
			"shasums_url": cdn.URL + "/shasums", "shasums_signature_url": cdn.URL + "/sig",
			"signing_keys": map[string]any{"gpg_public_keys": []map[string]string{{"key_id": "k", "ascii_armor": armoredPublicKey(t, signer)}}},
		})
	}))
	defer reg.Close()

	a := NewForUpstream(reg.URL, http.DefaultClient).WithServices(reg.URL+"/v1/providers", "")
	art := registry.Artifact{Ecosystem: "terraform", Name: ProviderName("acme", "widget"), Version: "7.0.0-cred", Platform: "linux_amd64", Path: cdn.URL + "/zip"}
	rc, err := a.FetchWithCredential(context.Background(), art, registry.Credential{Scheme: "bearer", Token: "s3cret"})
	if err != nil {
		t.Fatal(err)
	}
	_ = rc.Close()
	if registryAuth.Load() != "Bearer s3cret" {
		t.Errorf("registry saw Authorization %q", registryAuth.Load())
	}
	if cdnAuth.Load() != "" {
		t.Errorf("the download host saw Authorization %q", cdnAuth.Load())
	}
}
