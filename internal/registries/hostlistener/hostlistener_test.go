package hostlistener

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/registries"
)

const base = registries.BaseDomain("registry.example.com")

func TestParseHost(t *testing.T) {
	cases := []struct {
		host, slug string
		ok         bool
	}{
		{"images.registry.example.com", "images", true},
		{"Images.Registry.Example.COM", "images", true},
		{"images.registry.example.com:8443", "images", true},
		{"images.registry.example.com.", "images", true},
		{"images.registry.example.com.:443", "images", true},
		{"a-1.registry.example.com", "a-1", true},

		{"", "", false},
		{"registry.example.com", "", false},
		{".registry.example.com", "", false},
		{"a.b.registry.example.com", "", false},
		{"images.registry.example.com.evil.test", "", false},
		{"evilregistry.example.com", "", false},
		{"images.example.com", "", false},
		{"images.registry.example.com:", "", false},
		{"images.registry.example.com:80a", "", false},
		{"images.registry.example.com:123456", "", false},
		{"images.registry.example.com..", "", false},
		{"-bad.registry.example.com", "", false},
		{"under_score.registry.example.com", "", false},
		{"127.0.0.1", "", false},
		{"127.0.0.1:8080", "", false},
		{"[::1]", "", false},
		{"[::1]:8080", "", false},
		{"::1", "", false},
		{"localhost", "", false},
	}
	for _, tc := range cases {
		slug, ok := ParseHost(tc.host, base)
		if slug != tc.slug || ok != tc.ok {
			t.Errorf("ParseHost(%q) = %q, %v; want %q, %v", tc.host, slug, ok, tc.slug, tc.ok)
		}
	}
	if _, ok := ParseHost("images.registry.example.com", ""); ok {
		t.Error("an unconfigured base domain must match nothing")
	}
}

// fakeStore serves a fixed set of hostname-addressed rows.
type fakeStore struct {
	registries.Store
	rows []registries.Registry
	err  error
}

func (f *fakeStore) FindByHostname(_ context.Context, hostname string) (registries.Registry, error) {
	if f.err != nil {
		return registries.Registry{}, f.err
	}
	for _, r := range f.rows {
		if r.Hostname == hostname {
			return r, nil
		}
	}
	return registries.Registry{}, registries.ErrNotFound
}

func hostReg(id string, ecosystem ecosystem.Ecosystem, slug string, state registries.State) registries.Registry {
	return registries.Registry{
		ID: id, TenantID: "tenant-" + id, Ecosystem: ecosystem, Slug: slug, Addressing: registries.AddressingHostname,
		Hostname: slug + "." + string(base), State: state,
	}
}

func newTestHandler(store registries.Store, factories map[ecosystem.Ecosystem]HandlerFactory) http.Handler {
	return NewHandler(Config{
		Addr: ":0", BaseDomain: base, Resolver: registries.NewResolver(store), Factories: factories,
	})
}

func get(h http.Handler, host, path string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, path, nil)
	req.Host = host
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestHandler_DispatchesByEcosystem(t *testing.T) {
	store := &fakeStore{rows: []registries.Registry{
		hostReg("d1", registries.Docker, "images", registries.StateActive),
		hostReg("t1", registries.Terraform, "modules", registries.StateActive),
	}}
	var envSeen Env
	h := newTestHandler(store, map[ecosystem.Ecosystem]HandlerFactory{
		registries.Docker: func(env Env) http.Handler {
			envSeen = env
			return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				reg, ok := registries.FromContext(r.Context())
				if !ok {
					http.Error(w, "no registry", http.StatusInternalServerError)
					return
				}
				_, _ = io.WriteString(w, "docker:"+reg.ID+":"+reg.TenantID+":"+r.URL.Path)
			})
		},
	})
	if envSeen.BaseDomain != base {
		t.Errorf("factory got base domain %q", envSeen.BaseDomain)
	}

	rec := get(h, "IMAGES.registry.example.com:8443", "/v2/")
	if rec.Code != http.StatusOK || rec.Body.String() != "docker:d1:tenant-d1:/v2/" {
		t.Fatalf("docker: %d %q", rec.Code, rec.Body.String())
	}

	// No handler registered for terraform: a clear 501, not a 404.
	rec = get(h, "modules.registry.example.com", "/.well-known/terraform.json")
	if rec.Code != http.StatusNotImplemented || !strings.Contains(rec.Body.String(), "not_implemented") {
		t.Fatalf("terraform without handler: %d %q", rec.Code, rec.Body.String())
	}
}

func TestHandler_NotFound(t *testing.T) {
	store := &fakeStore{rows: []registries.Registry{
		hostReg("d1", registries.Docker, "images", registries.StateActive),
		hostReg("d2", registries.Docker, "gone", registries.StateRemoved),
		hostReg("d3", registries.Docker, "purged", registries.StatePurged),
	}}
	called := false
	h := newTestHandler(store, map[ecosystem.Ecosystem]HandlerFactory{
		registries.Docker: func(Env) http.Handler {
			return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { called = true })
		},
	})
	for _, host := range []string{
		"unknown.registry.example.com", "gone.registry.example.com", "purged.registry.example.com",
		"", "registry.example.com", "a.images.registry.example.com", "images.other.test", "127.0.0.1:8080", "[::1]:443",
	} {
		rec := get(h, host, "/v2/")
		if rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), `"not_found"`) {
			t.Errorf("host %q: %d %q, want 404 error envelope", host, rec.Code, rec.Body.String())
		}
	}
	if called {
		t.Error("a handler ran for a host that must not resolve")
	}
}

func TestHandler_StoreFailureIs500(t *testing.T) {
	h := newTestHandler(&fakeStore{err: errors.New("db down")}, map[ecosystem.Ecosystem]HandlerFactory{})
	rec := get(h, "images.registry.example.com", "/v2/")
	if rec.Code != http.StatusInternalServerError || strings.Contains(rec.Body.String(), "db down") {
		t.Fatalf("%d %q, want a generic 500", rec.Code, rec.Body.String())
	}
}

func TestRegisterHostnameHandler(t *testing.T) {
	handlersMu.Lock()
	saved := handlers
	handlers = map[ecosystem.Ecosystem]HandlerFactory{}
	handlersMu.Unlock()
	t.Cleanup(func() {
		handlersMu.Lock()
		handlers = saved
		handlersMu.Unlock()
	})

	factory := func(Env) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = io.WriteString(w, "registered") })
	}
	RegisterHostnameHandler(registries.Docker, factory)

	mustPanic := func(name string, f func()) {
		t.Helper()
		defer func() {
			if recover() == nil {
				t.Errorf("%s did not panic", name)
			}
		}()
		f()
	}
	mustPanic("duplicate", func() { RegisterHostnameHandler(registries.Docker, factory) })
	mustPanic("nil factory", func() { RegisterHostnameHandler(registries.Terraform, nil) })
	mustPanic("path-addressed ecosystem", func() { RegisterHostnameHandler(registries.NPM, factory) })

	store := &fakeStore{rows: []registries.Registry{hostReg("d1", registries.Docker, "images", registries.StateActive)}}
	h := NewHandler(Config{Addr: ":0", BaseDomain: base, Resolver: registries.NewResolver(store)})
	if rec := get(h, "images.registry.example.com", "/v2/"); rec.Body.String() != "registered" {
		t.Errorf("registered handler not used: %d %q", rec.Code, rec.Body.String())
	}
}

func TestRegisterHostnameHandlerAcceptsOnlyHostnameEcosystems(t *testing.T) {
	handlersMu.Lock()
	saved := handlers
	handlersMu.Unlock()
	t.Cleanup(func() {
		handlersMu.Lock()
		handlers = saved
		handlersMu.Unlock()
	})

	factory := func(Env) http.Handler { return http.NotFoundHandler() }
	hostnameAddressed := []ecosystem.Ecosystem{registries.Docker, registries.Helm, registries.Terraform}
	for _, eco := range append(ecosystem.Names(), "", "oci") {
		handlersMu.Lock()
		handlers = map[ecosystem.Ecosystem]HandlerFactory{}
		handlersMu.Unlock()

		panicked := func() (p bool) {
			defer func() { p = recover() != nil }()
			RegisterHostnameHandler(ecosystem.Ecosystem(eco), factory)
			return false
		}()
		if want := !slices.Contains(hostnameAddressed, ecosystem.Ecosystem(eco)); panicked != want {
			t.Errorf("RegisterHostnameHandler(%q) panicked = %v, want %v", eco, panicked, want)
		}
	}
}

func TestConfigValidate(t *testing.T) {
	resolver := registries.NewResolver(&fakeStore{})
	ok := Config{Addr: ":8443", BaseDomain: base, Resolver: resolver}

	cases := []struct {
		name    string
		mutate  func(*Config)
		wantErr string
	}{
		{"plain http", func(*Config) {}, ""},
		{"cert and key", func(c *Config) { c.TLSCertFile, c.TLSKeyFile = "c.pem", "k.pem" }, ""},
		{"cert only", func(c *Config) { c.TLSCertFile = "c.pem" }, "set together"},
		{"key only", func(c *Config) { c.TLSKeyFile = "k.pem" }, "set together"},
		{"no address", func(c *Config) { c.Addr = "" }, "address"},
		{"no base domain", func(c *Config) { c.BaseDomain = "" }, "base domain"},
		{"no resolver", func(c *Config) { c.Resolver = nil }, "resolver"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := ok
			tc.mutate(&cfg)
			err := cfg.Validate()
			if tc.wantErr == "" && err != nil || tc.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tc.wantErr)) {
				t.Fatalf("Validate() = %v, want error containing %q", err, tc.wantErr)
			}
			if _, newErr := New(cfg); (newErr == nil) != (err == nil) {
				t.Errorf("New() error = %v, Validate() error = %v", newErr, err)
			}
		})
	}
	if (Config{}).TLS() || (Config{TLSCertFile: "c"}).TLS() || !(Config{TLSCertFile: "c", TLSKeyFile: "k"}).TLS() {
		t.Error("TLS() must need both files")
	}
}

func testServer(t *testing.T, factories map[ecosystem.Ecosystem]HandlerFactory, rows ...registries.Registry) *http.Server {
	t.Helper()
	srv, err := New(Config{
		Addr: "127.0.0.1:0", BaseDomain: base, Resolver: registries.NewResolver(&fakeStore{rows: rows}), Factories: factories,
	})
	if err != nil {
		t.Fatal(err)
	}
	return srv
}

func TestServer_GracefulShutdown(t *testing.T) {
	started, release := make(chan struct{}), make(chan struct{})
	srv := testServer(t, map[ecosystem.Ecosystem]HandlerFactory{
		registries.Docker: func(Env) http.Handler {
			return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				close(started)
				<-release
				_, _ = io.WriteString(w, "done")
			})
		},
	}, hostReg("d1", registries.Docker, "images", registries.StateActive))

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	serveErr := make(chan error, 1)
	go func() { serveErr <- srv.Serve(ln) }()

	req, _ := http.NewRequest(http.MethodGet, "http://"+ln.Addr().String()+"/v2/", nil)
	req.Host = "images.registry.example.com"
	type result struct {
		body string
		err  error
	}
	resCh := make(chan result, 1)
	go func() {
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			resCh <- result{err: err}
			return
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		resCh <- result{body: string(b)}
	}()
	<-started

	shutdownDone := make(chan error, 1)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		shutdownDone <- srv.Shutdown(ctx)
	}()
	select {
	case err := <-shutdownDone:
		t.Fatalf("Shutdown returned %v while a request was in flight", err)
	case <-time.After(100 * time.Millisecond):
	}
	close(release)

	if err := <-shutdownDone; err != nil {
		t.Fatalf("Shutdown: %v", err)
	}
	if res := <-resCh; res.err != nil || res.body != "done" {
		t.Fatalf("in-flight request: %+v", res)
	}
	if err := <-serveErr; !errors.Is(err, http.ErrServerClosed) {
		t.Fatalf("Serve returned %v, want ErrServerClosed", err)
	}
}

func TestServer_ServesTLS(t *testing.T) {
	certFile, keyFile := writeSelfSignedCert(t)
	srv := testServer(t, map[ecosystem.Ecosystem]HandlerFactory{
		registries.Docker: func(Env) http.Handler {
			return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = io.WriteString(w, "tls ok") })
		},
	}, hostReg("d1", registries.Docker, "images", registries.StateActive))

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = srv.ServeTLS(ln, certFile, keyFile) }()
	t.Cleanup(func() { _ = srv.Close() })

	client := &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}}}
	req, _ := http.NewRequest(http.MethodGet, "https://"+ln.Addr().String()+"/v2/", nil)
	req.Host = "images.registry.example.com"
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if b, _ := io.ReadAll(resp.Body); string(b) != "tls ok" {
		t.Fatalf("body = %q", b)
	}
}

func writeSelfSignedCert(t *testing.T) (certFile, keyFile string) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "registry.example.com"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		DNSNames: []string{"*.registry.example.com"}, IPAddresses: []net.IP{net.ParseIP("127.0.0.1")},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	keyDER, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	certFile, keyFile = filepath.Join(dir, "cert.pem"), filepath.Join(dir, "key.pem")
	if err := os.WriteFile(certFile, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(keyFile, pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER}), 0o600); err != nil {
		t.Fatal(err)
	}
	return certFile, keyFile
}
