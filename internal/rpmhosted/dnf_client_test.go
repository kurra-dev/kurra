package rpmhosted_test

import (
	"bytes"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"strings"
	"sync"
	"testing"
	"time"
)

// dnfClient runs the real dnf (the fedora container image) against a kurra
// served on all interfaces, so the container reaches it as
// host.docker.internal. It skips when docker or the image is missing; it never
// pulls.
type dnfClient struct {
	t    *testing.T
	host string // host:port of the server as the container sees it

	mu  sync.Mutex
	log []string
}

type statusWriter struct {
	http.ResponseWriter
	status int
}

func (s *statusWriter) WriteHeader(code int) {
	s.status = code
	s.ResponseWriter.WriteHeader(code)
}

func (s *statusWriter) Write(b []byte) (int, error) {
	if s.status == 0 {
		s.status = http.StatusOK
	}
	return s.ResponseWriter.Write(b)
}

// requested returns the "STATUS METHOD path" lines logged so far.
func (c *dnfClient) requested() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return strings.Join(c.log, "\n")
}

func newDNFClient(t *testing.T, e *env) *dnfClient {
	t.Helper()
	if _, err := exec.LookPath("docker"); err != nil {
		t.Skip("docker not installed")
	}
	if err := exec.Command("docker", "image", "inspect", "fedora:latest").Run(); err != nil {
		t.Skip("the fedora:latest image is not available locally")
	}
	ln, err := net.Listen("tcp", "0.0.0.0:0")
	if err != nil {
		t.Skipf("cannot listen on all interfaces: %v", err)
	}
	client := &dnfClient{t: t}
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sw := &statusWriter{ResponseWriter: w}
		e.router.ServeHTTP(sw, r)
		client.mu.Lock()
		client.log = append(client.log, fmt.Sprintf("%d %s %s", sw.status, r.Method, r.URL.Path))
		client.mu.Unlock()
	}))
	_ = srv.Listener.Close()
	srv.Listener = ln
	srv.Start()
	t.Cleanup(srv.Close)
	client.host = fmt.Sprintf("host.docker.internal:%d", ln.Addr().(*net.TCPAddr).Port)
	return client
}

// run executes script in a fresh container whose kurra repository is repo
// (the options after the [kurra] header), returning its combined output.
func (c *dnfClient) run(slug, repoOptions, script string) (string, error) {
	c.t.Helper()
	repo := fmt.Sprintf("[kurra]\nname=kurra\nbaseurl=http://%s/rpm/%s/\nusername=x\npassword=%s\n%s", c.host, slug, tokenMember, repoOptions)
	return c.runRaw(repo, script)
}

// runRaw is run with the whole contents of the .repo file.
func (c *dnfClient) runRaw(repo, script string) (string, error) {
	c.t.Helper()
	full := "cat > /etc/yum.repos.d/kurra.repo <<'REPO'\n" + repo + "REPO\n" + script
	cmd := exec.Command("docker", "run", "--rm", "--add-host", "host.docker.internal:host-gateway", "fedora:latest", "bash", "-c", full)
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
	case <-time.After(4 * time.Minute):
		_ = cmd.Process.Kill()
		return out.String(), fmt.Errorf("dnf run timed out")
	}
}

// Real dnf lists and installs packages from kurra-generated repodata and
// downloads the byte-for-byte upload.
func TestDNF_InstallsFromHostedRegistry(t *testing.T) {
	e := newEnv(t)
	c := newDNFClient(t, e)
	rpmBytes := testRPM(t)
	e.mustUpload(t, e.hosted, rpmBytes)
	e.mustUpload(t, e.hosted, headerFixture(t, "unsigned-v4.vfy-sup-1.0-1.noarch.rpm"))

	out, err := c.run("corp", "gpgcheck=0\nrepo_gpgcheck=0\n", `
set -e
dnf --disablerepo='*' --enablerepo=kurra makecache
dnf --disablerepo='*' --enablerepo=kurra repoquery --queryformat '%{name}-%{version}-%{release}.%{arch}\n' | sort
dnf --disablerepo='*' --enablerepo=kurra install -y kurra-test
rpm -q kurra-test
dnf --disablerepo='*' --enablerepo=kurra download --destdir /dl kurra-test
sha256sum /dl/kurra-test-1.0.0-1.noarch.rpm
`)
	if err != nil {
		t.Fatalf("dnf failed: %v\n%s\nrequests:\n%s", err, out, c.requested())
	}
	for _, want := range []string{"kurra-test-1.0.0-1.noarch", "vfy-sup-1.0-1.noarch", sha256Hex(rpmBytes) + "  /dl/kurra-test-1.0.0-1.noarch.rpm"} {
		if !strings.Contains(out, want) {
			t.Errorf("dnf output lacks %q:\n%s", want, out)
		}
	}
	if reqs := c.requested(); !strings.Contains(reqs, "200 GET /rpm/corp/repodata/repomd.xml") || !strings.Contains(reqs, "200 GET /rpm/corp/Packages/kurra-test-1.0.0-1.noarch.rpm") {
		t.Errorf("requests:\n%s", reqs)
	}
}

// A repository without tenant signing has no signature, so dnf with
// repo_gpgcheck=1 refuses it instead of installing from unsigned metadata.
func TestDNF_RefusesUnsignedRepositoryWhenSignatureIsRequired(t *testing.T) {
	e := newEnv(t)
	c := newDNFClient(t, e)
	e.mustUpload(t, e.hosted, testRPM(t))

	out, err := c.run("corp", "gpgcheck=0\nrepo_gpgcheck=1\n", `
dnf --disablerepo='*' --enablerepo=kurra install -y kurra-test
rpm -q kurra-test
`)
	if err == nil {
		t.Fatalf("dnf installed from an unsigned repository with repo_gpgcheck=1:\n%s", out)
	}
}

// Real dnf with repo_gpgcheck=1 imports the repository key kurra serves and
// accepts the tenant's signature of repomd.xml.
func TestDNF_VerifiesTenantSignedRepomd(t *testing.T) {
	e := newEnv(t)
	c := newDNFClient(t, e)
	s := newSigner(t)
	e.registerKeys(t, e.signed, s.public(t))
	e.mustUpload(t, e.signed, testRPM(t))
	_, repomd := e.pending(t, e.signed)
	requireStatus(t, e.putSignature(e.signed, "", s.sign(t, repomd)), http.StatusOK)

	// dnf does not send the repository's username and password when it
	// fetches gpgkey, so the key URL carries them itself.
	opts := fmt.Sprintf("gpgcheck=0\nrepo_gpgcheck=1\ngpgkey=http://x:%s@%s/rpm/signed/repodata/repomd.xml.key\n", tokenMember, c.host)
	out, err := c.run("signed", opts, `
set -e
dnf --disablerepo='*' --enablerepo=kurra makecache -y
dnf --disablerepo='*' --enablerepo=kurra install -y kurra-test
rpm -q kurra-test
`)
	if err != nil {
		t.Fatalf("dnf failed: %v\n%s\nrequests:\n%s", err, out, c.requested())
	}
	if !strings.Contains(out, "kurra-test-1.0.0-1.noarch") {
		t.Errorf("dnf output:\n%s", out)
	}
	if reqs := c.requested(); !strings.Contains(reqs, "200 GET /rpm/signed/repodata/repomd.xml.asc") || !strings.Contains(reqs, "200 GET /rpm/signed/repodata/repomd.xml.key") {
		t.Errorf("dnf did not fetch the signature and the key:\n%s", reqs)
	}
}
