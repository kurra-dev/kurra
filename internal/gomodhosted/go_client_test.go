package gomodhosted_test

import (
	"bytes"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// tlsServer serves h over TLS, because go sends credentials only to https
// proxies. It returns the base URL, the host:port as netrc names it and a PEM
// file that trusts the server's certificate.
func tlsServer(t *testing.T, h http.Handler) (baseURL, host, certFile string) {
	t.Helper()
	srv := httptest.NewTLSServer(h)
	t.Cleanup(srv.Close)
	certFile = filepath.Join(t.TempDir(), "server.pem")
	block := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw})
	if err := os.WriteFile(certFile, block, 0o600); err != nil {
		t.Fatal(err)
	}
	return srv.URL, strings.TrimPrefix(srv.URL, "https://"), certFile
}

// goRun runs the real go command in dir against the Go registry at proxyURL
// with an isolated home, module cache and environment, so the invoking user's
// own configuration and credentials are never read or written. The token goes
// in a netrc file, the way go sends Basic credentials.
type goRun struct {
	t        *testing.T
	home     string
	proxyURL string
	certFile string
}

func newGoRun(t *testing.T, proxyURL, host, certFile, token string) *goRun {
	t.Helper()
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go is not installed")
	}
	// Not t.TempDir: go keeps background files (telemetry) open in its home
	// for a moment after it exits, which fails a strict cleanup.
	home, err := os.MkdirTemp("", "kurra-go-client-*")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(home) })
	g := &goRun{t: t, home: home, proxyURL: proxyURL, certFile: certFile}
	netrc := "machine " + host + " login any-user password " + token + "\n"
	if err := os.WriteFile(filepath.Join(g.home, ".netrc"), []byte(netrc), 0o600); err != nil {
		t.Fatal(err)
	}
	return g
}

func (g *goRun) cmd(dir string, args ...string) (string, error) {
	g.t.Helper()
	cmd := exec.Command("go", args...)
	cmd.Dir = dir
	cmd.Env = []string{
		"PATH=" + os.Getenv("PATH"),
		"HOME=" + g.home,
		"GOENV=off",
		"GOPATH=" + filepath.Join(g.home, "gopath"),
		"GOCACHE=" + filepath.Join(g.home, "cache"),
		"GOTOOLCHAIN=local",
		"GOFLAGS=-mod=mod -modcacherw",
		"GOPROXY=" + g.proxyURL,
		"SSL_CERT_FILE=" + g.certFile,
		// The public checksum database knows nothing about these modules.
		"GONOSUMDB=example.com",
		"GOVCS=*:off",
	}
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	done := make(chan error, 1)
	if err := cmd.Start(); err != nil {
		return "", err
	}
	go func() { done <- cmd.Wait() }()
	select {
	case err := <-done:
		return out.String(), err
	case <-time.After(2 * time.Minute):
		_ = cmd.Process.Kill()
		return out.String(), os.ErrDeadlineExceeded
	}
}

func (g *goRun) must(dir string, args ...string) string {
	g.t.Helper()
	out, err := g.cmd(dir, args...)
	if err != nil {
		g.t.Fatalf("go %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return out
}

// newConsumer is a module that imports package foo of the hosted module.
func newConsumer(t *testing.T, importPath string) string {
	t.Helper()
	dir := t.TempDir()
	mod := "module consumer\n\ngo 1.21\n"
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte(mod), 0o600); err != nil {
		t.Fatal(err)
	}
	main := "package main\n\nimport \"" + importPath + "\"\n\nfunc main() { println(foo.Name()) }\n"
	if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte(main), 0o600); err != nil {
		t.Fatal(err)
	}
	return dir
}

const fooSource = "package foo\n\nfunc Name() string { return \"foo\" }\n"

// The real go command resolves, downloads, verifies and builds a hosted
// module through /go/<slug>/ with Basic credentials, and a module or version
// the registry does not have is a plain 404 that never reaches the mirror's
// upstream.
func TestGoClient_ConsumesHostedModule(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		base, host, cert := tlsServer(t, e.router())
		router := e.router()

		const mod = "example.com/acme/foo"
		for _, v := range []string{"v1.0.0", "v1.1.0"} {
			e.mustUpload(t, router, mod, v, buildModuleZipWith(t, mod, v, "1.21", fooSource))
		}

		g := newGoRun(t, base+"/go/"+hostedSlug, host, cert, "kurra_test")
		consumer := newConsumer(t, mod)

		versions := g.must(consumer, "list", "-m", "-versions", mod)
		if strings.TrimSpace(versions) != mod+" v1.0.0 v1.1.0" {
			t.Fatalf("go list -m -versions = %q", versions)
		}
		g.must(consumer, "get", mod+"@latest")
		if got := g.must(consumer, "list", "-m", mod); strings.TrimSpace(got) != mod+" v1.1.0" {
			t.Fatalf("go list -m = %q, want v1.1.0", got)
		}
		g.must(consumer, "mod", "verify")
		g.must(consumer, "build", "./...")
		g.must(consumer, "get", mod+"@v1.0.0")
		if got := g.must(consumer, "list", "-m", mod); strings.TrimSpace(got) != mod+" v1.0.0" {
			t.Fatalf("go list -m after downgrade = %q", got)
		}

		for _, query := range []string{"example.com/acme/nope@v1.0.0", mod + "@v9.9.9", "example.com/mirrored@v1.0.0"} {
			out, err := g.cmd(consumer, "get", query)
			if err == nil || !strings.Contains(out, "404") {
				t.Fatalf("go get %s: err = %v, output %q; want a 404", query, err, out)
			}
		}
		if hits := e.upstreamHits.Load(); hits != 0 {
			t.Fatalf("%d requests reached the mirror's upstream", hits)
		}

		// A wrong token is refused, and a registry that does not exist is a
		// 404 the same way.
		wrong := newGoRun(t, base+"/go/"+hostedSlug, host, cert, "wrong")
		if out, err := wrong.cmd(consumer, "list", "-m", "-versions", mod); err == nil || !strings.Contains(out, "401") {
			t.Fatalf("a wrong token: err = %v, output %q; want 401", err, out)
		}
		unknown := newGoRun(t, base+"/go/nope", host, cert, "kurra_test")
		if out, err := unknown.cmd(consumer, "list", "-m", "-versions", mod); err == nil || !strings.Contains(out, "404") {
			t.Fatalf("an unknown registry: err = %v, output %q; want 404", err, out)
		}
	})
}

// A hosted registry first and a mirror second, as GOPROXY=a,b: the hosted
// module comes from the first, and a module the hosted registry does not
// have falls through on its 404 to the mirror.
func TestGoClient_CommaListFallsThroughOnHostedMiss(t *testing.T) {
	e := newEnv(t)
	base, host, cert := tlsServer(t, e.router())
	router := e.router()

	const mod = "example.com/acme/foo"
	e.mustUpload(t, router, mod, "v1.0.0", buildModuleZipWith(t, mod, "v1.0.0", "1.21", fooSource))

	proxies := base + "/go/" + hostedSlug + "," + base + "/go/" + mirrorSlug
	g := newGoRun(t, proxies, host, cert, "kurra_test")
	consumer := newConsumer(t, mod)

	if got := g.must(consumer, "list", "-m", "-versions", mod); strings.TrimSpace(got) != mod+" v1.0.0" {
		t.Fatalf("hosted module: go list -m -versions = %q", got)
	}
	if hits := e.upstreamHits.Load(); hits != 0 {
		t.Fatalf("the hosted module reached the mirror's upstream %d times", hits)
	}
	// example.com/mirrored exists only upstream: the hosted registry's 404
	// sends go on to the mirror.
	if got := g.must(consumer, "list", "-m", "-versions", "example.com/mirrored"); strings.TrimSpace(got) != "example.com/mirrored v1.0.0" {
		t.Fatalf("mirrored module: go list -m -versions = %q", got)
	}
	if e.upstreamHits.Load() == 0 {
		t.Fatal("the mirrored module did not reach the upstream")
	}
}
