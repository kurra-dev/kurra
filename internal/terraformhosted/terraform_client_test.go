package terraformhosted_test

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"fmt"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/terraformpackage"
)

// The real clients: terraform and tofu installing a hosted module and a hosted
// provider through the registry hostname handler over TLS. They run in
// containers (the clients refuse an untrusted certificate and need a dotted
// registry host, so the container is given the registry hostname and a CA file),
// and the tests skip when docker or the client image is not available locally.
var clientImages = []struct{ name, image, entrypoint string }{
	{"terraform", "hashicorp/terraform:latest", ""},
	{"tofu", "ghcr.io/opentofu/opentofu:minimal", "/usr/local/bin/tofu"},
}

func requireDockerImage(t *testing.T, image string) {
	t.Helper()
	if _, err := exec.LookPath("docker"); err != nil {
		t.Skip("docker is not installed")
	}
	if err := exec.Command("docker", "image", "inspect", image).Run(); err != nil {
		t.Skipf("image %s is not available locally (docker pull %s)", image, image)
	}
}

// selfSignedCert is a certificate valid for every host under baseDomain.
func selfSignedCert(t *testing.T) (tls.Certificate, []byte) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "kurra test registry"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(24 * time.Hour),
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
		IsCA:                  true,
		DNSNames:              []string{"*." + baseDomain},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	cert := tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}
	return cert, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
}

// tlsRegistry serves the env's host handler over TLS on every interface (the
// container reaches the host through its gateway address) and returns the
// registry's host:port as clients address it.
func tlsRegistry(t *testing.T, e *env) (addr string, caPEM []byte) {
	t.Helper()
	return tlsRegistryFor(t, e, e.hosted)
}

// tlsRegistryFor is tlsRegistry addressed at the hostname of reg.
func tlsRegistryFor(t *testing.T, e *env, reg registries.Registry) (addr string, caPEM []byte) {
	t.Helper()
	cert, caPEM := selfSignedCert(t)
	ln, err := net.Listen("tcp", ":0")
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewUnstartedServer(e.host)
	srv.Listener.Close()
	srv.Listener = ln
	srv.TLS = &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12}
	srv.StartTLS()
	t.Cleanup(srv.Close)
	_, port, _ := net.SplitHostPort(ln.Addr().String())
	return reg.Hostname + ":" + port, caPEM
}

// client runs one terraform or tofu command in a container with the registry
// hostname pointing at the host, the CA trusted and a credentials block for the
// registry.
type client struct {
	t          *testing.T
	image      string
	entrypoint string
	dir        string
	host       string // hostname without port
	hostport   string
}

func newClient(t *testing.T, image, entrypoint, hostport string, caPEM []byte, token string) *client {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "ca.pem"), caPEM, 0o600); err != nil {
		t.Fatal(err)
	}
	c := &client{t: t, image: image, entrypoint: entrypoint, dir: dir, hostport: hostport}
	c.host, _, _ = net.SplitHostPort(hostport)
	c.setToken(token)
	return c
}

func (c *client) setToken(token string) {
	rc := fmt.Sprintf("credentials %q {\n  token = %q\n}\n", c.hostport, token)
	if err := os.WriteFile(filepath.Join(c.dir, "tfrc"), []byte(rc), 0o600); err != nil {
		c.t.Fatal(err)
	}
}

func (c *client) write(name, content string) {
	c.t.Helper()
	if err := os.WriteFile(filepath.Join(c.dir, name), []byte(content), 0o600); err != nil {
		c.t.Fatal(err)
	}
}

func (c *client) reset() {
	_ = os.RemoveAll(filepath.Join(c.dir, ".terraform"))
	_ = os.Remove(filepath.Join(c.dir, ".terraform.lock.hcl"))
}

func (c *client) run(args ...string) (string, error) {
	c.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	cmd := []string{"run", "--rm", "--add-host", c.host + ":host-gateway",
		"-v", c.dir + ":/work", "-w", "/work", "--tmpfs", "/tmp",
		"-e", "SSL_CERT_FILE=/work/ca.pem", "-e", "TF_CLI_CONFIG_FILE=/work/tfrc",
		"-e", "TF_IN_AUTOMATION=1", "-e", "TF_INPUT=0", "-e", "CHECKPOINT_DISABLE=1"}
	if c.entrypoint != "" {
		cmd = append(cmd, "--entrypoint", c.entrypoint)
	}
	cmd = append(cmd, c.image)
	cmd = append(cmd, args...)
	var out bytes.Buffer
	run := exec.CommandContext(ctx, "docker", cmd...)
	run.Stdout, run.Stderr = &out, &out
	err := run.Run()
	return out.String(), err
}

func (c *client) exists(rel string) bool {
	_, err := os.Stat(filepath.Join(c.dir, rel))
	return err == nil
}

func eachClient(t *testing.T, fn func(t *testing.T, name, image, entrypoint string)) {
	t.Helper()
	for _, c := range clientImages {
		t.Run(c.name, func(t *testing.T) {
			requireDockerImage(t, c.image)
			fn(t, c.name, c.image, c.entrypoint)
		})
	}
}

// Terraform and OpenTofu install a hosted module: the download answer is a
// relative URL with the archive type and the checksum the clients verify, the
// archive route authenticates by its token (the clients send no credentials to
// it), a wrong token is refused, and a corrupted archive fails the checksum.
func TestClient_InstallsHostedModule(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		archive := buildArchive(t, []tarEntry{{name: "main.tf", body: "output \"hello\" { value = \"from kurra\" }\n"}})
		e.mustUploadModule(t, "kurra", "vpc", "aws", "1.0.0", archive)
		hostport, ca := tlsRegistry(t, e)

		eachClient(t, func(t *testing.T, name, image, entrypoint string) {
			c := newClient(t, image, entrypoint, hostport, ca, tokenOwner)
			c.write("main.tf", fmt.Sprintf("module \"m\" {\n  source  = %q\n  version = \"1.0.0\"\n}\n", hostport+"/kurra/vpc/aws"))

			if out, err := c.run("init", "-no-color"); err != nil {
				t.Fatalf("%s init: %v\n%s", name, err, out)
			}
			if !c.exists(".terraform/modules/m/main.tf") {
				t.Fatalf("%s did not install the module", name)
			}

			c.reset()
			c.setToken("kurra_wrong")
			out, err := c.run("init", "-no-color")
			t.Logf("%s init with a wrong token:\n%s", name, out)
			if err == nil || !strings.Contains(out, "401") && !strings.Contains(strings.ToLower(out), "unauthorized") && !strings.Contains(strings.ToLower(out), "credentials") {
				t.Fatalf("%s init with a wrong token: err = %v, output:\n%s", name, err, out)
			}

			// A token of another tenant is refused too.
			c.reset()
			c.setToken(tokenOther)
			if out, err := c.run("init", "-no-color"); err == nil {
				t.Fatalf("%s init with another tenant's token succeeded:\n%s", name, out)
			}

			// An archive that no longer matches the checksum in the download
			// answer is refused by the client.
			c.reset()
			c.setToken(tokenOwner)
			key := terraformpackage.BlobKey(e.hosted.ID, sha256Hex(archive))
			forged := buildArchive(t, []tarEntry{{name: "main.tf", body: "output \"hello\" { value = \"forged\" }\n"}})
			if _, err := e.blobs.Put(context.Background(), key, bytes.NewReader(forged)); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _, _ = e.blobs.Put(context.Background(), key, bytes.NewReader(archive)) })
			out, err = c.run("init", "-no-color")
			t.Logf("%s init with a forged archive:\n%s", name, out)
			if err == nil || !strings.Contains(strings.ToLower(out), "checksum") {
				t.Fatalf("%s did not refuse an archive that does not match the checksum (err %v):\n%s", name, err, out)
			}
			if _, err := e.blobs.Put(context.Background(), key, bytes.NewReader(archive)); err != nil {
				t.Fatal(err)
			}
		})
	})
}

// zipOf builds a provider zip holding the plugin binary the clients look for.
func zipOf(t *testing.T, typ, version string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, err := zw.Create("terraform-provider-" + typ + "_v" + version)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = w.Write([]byte("#!/bin/sh\nexit 0\n"))
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// realRelease is newRelease with real zips, so a client can unpack them.
func realRelease(t *testing.T, s signer, typ, version string, platforms ...string) release {
	t.Helper()
	r := newRelease(t, s, typ, version, platforms...)
	var sums strings.Builder
	for i := range r.zips {
		r.zips[i].data = append(zipOf(t, typ, version), byte(i)) // distinct bytes per platform
		fmt.Fprintf(&sums, "%s  %s\n", sha256Hex(r.zips[i].data), r.zips[i].name)
	}
	r.shasums = []byte(sums.String())
	r.sig = s.signBinary(t, r.shasums)
	return r
}

// Terraform and OpenTofu install a hosted provider: they verify the SHA256SUMS
// signature against the key in the download metadata, which kurra holds only as
// a registered public key, and the zip against SHA256SUMS. A tampered zip is
// refused.
func TestClient_InstallsHostedProvider(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		s := newSigner(t, "release")
		e.registerKey(t, e.hosted.ID, s)
		r := realRelease(t, s, "random", "1.0.0", "linux_amd64", "linux_arm64")
		e.mustUploadProvider(t, "kurra", r, "5.0")
		hostport, ca := tlsRegistry(t, e)

		eachClient(t, func(t *testing.T, name, image, entrypoint string) {
			c := newClient(t, image, entrypoint, hostport, ca, tokenOwner)
			c.write("main.tf", fmt.Sprintf("terraform {\n  required_providers {\n    random = {\n      source  = %q\n      version = \"1.0.0\"\n    }\n  }\n}\n", hostport+"/kurra/random"))

			out, err := c.run("init", "-no-color")
			if err != nil {
				t.Fatalf("%s init: %v\n%s", name, err, out)
			}
			if !c.exists(".terraform.lock.hcl") {
				t.Fatalf("%s wrote no lock file:\n%s", name, out)
			}
			lock, _ := os.ReadFile(filepath.Join(c.dir, ".terraform.lock.hcl"))
			if !strings.Contains(string(lock), "1.0.0") || !strings.Contains(string(lock), "zh:"+sha256Hex(r.zips[0].data)) {
				t.Fatalf("%s lock file does not pin the hosted zip:\n%s", name, lock)
			}

			// A wrong token is refused.
			c.reset()
			c.setToken("kurra_wrong")
			if out, err := c.run("init", "-no-color"); err == nil {
				t.Fatalf("%s init with a wrong token succeeded:\n%s", name, out)
			}

			// A zip that no longer matches the signed SHA256SUMS is refused.
			c.reset()
			c.setToken(tokenOwner)
			key := terraformpackage.BlobKey(e.hosted.ID, sha256Hex(r.zips[0].data))
			// Same length as the real zip, so only the checksum can tell.
			if _, err := e.blobs.Put(context.Background(), key, bytes.NewReader(bytes.Repeat([]byte("x"), len(r.zips[0].data)))); err != nil {
				t.Fatal(err)
			}
			out, err = c.run("init", "-no-color")
			if _, putErr := e.blobs.Put(context.Background(), key, bytes.NewReader(r.zips[0].data)); putErr != nil {
				t.Fatal(putErr)
			}
			t.Logf("%s init with a tampered zip:\n%s", name, out)
			if err == nil || !strings.Contains(strings.ToLower(out), "checksum") && !strings.Contains(strings.ToLower(out), "does not match") {
				t.Fatalf("%s did not refuse a zip that does not match SHA256SUMS (err %v):\n%s", name, err, out)
			}
		})
	})
}

// A provider signed by a key that was never registered cannot be uploaded, so
// no client can be served an unverifiable release: the unsigned install path
// does not exist.
func TestClient_HostedProviderNeedsARegisteredKey(t *testing.T) {
	e := newEnv(t)
	stranger := newSigner(t, "stranger")
	rec := e.uploadProvider(t, e.hosted.ID, "kurra", realRelease(t, stranger, "random", "1.0.0", "linux_amd64"), "5.0")
	requireStatus(t, rec, http.StatusBadRequest)
}
