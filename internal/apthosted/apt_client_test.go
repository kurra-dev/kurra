package apthosted_test

import (
	"bytes"
	"context"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/registries"
)

// aptClient runs the real apt (a Debian container image) against a kurra served
// on all interfaces, so the container reaches it as host.docker.internal. The
// container lives for the whole test, so a test can look at the repository,
// change it and look again. It skips when docker or the image is missing; it
// never pulls.
type aptClient struct {
	t         *testing.T
	host      string // host:port of the server as the container sees it
	container string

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
func (c *aptClient) requested() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return strings.Join(c.log, "\n")
}

func newAptClient(t *testing.T, e *env, image string) *aptClient {
	t.Helper()
	if _, err := exec.LookPath("docker"); err != nil {
		t.Skip("docker not installed")
	}
	inspectCtx, cancelInspect := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancelInspect()
	if err := exec.CommandContext(inspectCtx, "docker", "image", "inspect", image).Run(); err != nil {
		t.Skipf("the %s image is not available locally", image)
	}
	ln, err := net.Listen("tcp", "0.0.0.0:0")
	if err != nil {
		t.Skipf("cannot listen on all interfaces: %v", err)
	}
	client := &aptClient{t: t}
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

	client.container = "kurra-apt-" + strconv.FormatInt(time.Now().UnixNano(), 36)
	runCtx, cancelRun := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancelRun()
	out, err := exec.CommandContext(runCtx, "docker", "run", "-d", "--name", client.container, "--add-host", "host.docker.internal:host-gateway",
		image, "sleep", "600").CombinedOutput()
	if err != nil {
		t.Skipf("cannot start a container: %v\n%s", err, out)
	}
	t.Cleanup(func() {
		rmCtx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		_ = exec.CommandContext(rmCtx, "docker", "rm", "-f", client.container).Run()
	})
	// Only the kurra repository is configured: no Debian archive, no network.
	if out, err := client.exec(`rm -f /etc/apt/sources.list /etc/apt/sources.list.d/* && mkdir -p /etc/apt/keyrings`); err != nil {
		t.Fatalf("prepare container: %v\n%s", err, out)
	}
	return client
}

// exec runs script in the container and returns its combined output.
func (c *aptClient) exec(script string) (string, error) {
	c.t.Helper()
	cmd := exec.Command("docker", "exec", c.container, "bash", "-c", script)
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
	case <-time.After(3 * time.Minute):
		_ = cmd.Process.Kill()
		return out.String(), fmt.Errorf("apt run timed out")
	}
}

// configure writes the repository entry for slug: signed with the key
// (armored, may be empty for "no key"), or trusted without a signature when
// trusted is set. The token goes to auth.conf, as a real user would put it.
func (c *aptClient) configure(slug, armoredKey string, trusted bool) {
	c.t.Helper()
	options := "signed-by=/etc/apt/keyrings/kurra.asc"
	if trusted {
		options = "trusted=yes"
	}
	script := fmt.Sprintf(`set -e
cat > /etc/apt/keyrings/kurra.asc <<'KEY'
%s
KEY
echo 'deb [%s] http://%s/apt/%s/ stable main' > /etc/apt/sources.list.d/kurra.list
mkdir -p /etc/apt/auth.conf.d
echo 'machine http://%s/apt/%s/ login x password %s' > /etc/apt/auth.conf.d/kurra.conf
`, armoredKey, options, c.host, slug, c.host, slug, tokenMember)
	if out, err := c.exec(script); err != nil {
		c.t.Fatalf("configure: %v\n%s", err, out)
	}
}

func aptFailure(c *aptClient, err error, out string) string {
	return fmt.Sprintf("apt failed: %v\n%s\nrequests:\n%s", err, out, c.requested())
}

// Real apt, from a repository whose Release the tenant signed outside kurra,
// updates, installs, finds a newer version after a supersede and can still
// install the superseded one from the index it already holds.
func TestAPT_InstallsFromATenantSignedRegistry(t *testing.T) {
	for _, image := range []string{"debian:bookworm-slim", "debian:trixie-slim"} {
		t.Run(image, func(t *testing.T) {
			e := newEnv(t)
			c := newAptClient(t, e, image)
			s := newSigner(t)
			e.registerKeys(t, e.signed, s.public(t))
			pkg := func(version string) deb { return deb{name: "kurra-hello", version: version, arch: "amd64"} }
			e.publish(t, e.signed, "stable", pkg("1.0-1"))
			e.signAndActivate(t, e.signed, "stable", s)
			c.configure("signed", string(s.public(t)), false)

			out, err := c.exec(`set -e
apt-get update
apt-get install -y kurra-hello
dpkg -s kurra-hello | grep -E '^(Package|Version|Status):'
test -f /opt/kurra/README && echo installed-file-present
`)
			if err != nil {
				t.Fatalf("%s", aptFailure(c, err, out))
			}
			for _, want := range []string{"Version: 1.0-1", "Status: install ok installed", "installed-file-present"} {
				if !strings.Contains(out, want) {
					t.Errorf("apt output lacks %q:\n%s", want, out)
				}
			}
			reqs := c.requested()
			for _, want := range []string{"200 GET /apt/signed/dists/stable/InRelease", "200 GET /apt/signed/pool/k/kurra-hello/kurra-hello_1.0-1_amd64.deb"} {
				if !strings.Contains(reqs, want) {
					t.Errorf("requests lack %q:\n%s", want, reqs)
				}
			}
			if !strings.Contains(reqs, "/by-hash/SHA") {
				t.Errorf("apt did not fetch the index by hash:\n%s", reqs)
			}

			// The tenant publishes and signs 1.1. The client still holds the
			// index of 1.0, which names a file kurra no longer lists but still
			// serves.
			e.publish(t, e.signed, "stable", pkg("1.1-1"))
			e.signAndActivate(t, e.signed, "stable", s)
			out, err = c.exec(`set -e
apt-get install -y --reinstall kurra-hello=1.0-1
dpkg -s kurra-hello | grep -E '^Version:'
apt-get update
apt-cache policy kurra-hello | grep -E 'Candidate|Installed'
apt-get install -y --only-upgrade kurra-hello
dpkg -s kurra-hello | grep -E '^Version:'
`)
			if err != nil {
				t.Fatalf("%s", aptFailure(c, err, out))
			}
			if !strings.Contains(out, "Candidate: 1.1-1") || strings.Count(out, "Version: 1.1-1") != 1 || !strings.Contains(out, "Version: 1.0-1") {
				t.Errorf("apt output:\n%s", out)
			}
			if !strings.Contains(c.requested(), "200 GET /apt/signed/pool/k/kurra-hello/kurra-hello_1.1-1_amd64.deb") {
				t.Errorf("the upgrade did not download 1.1:\n%s", c.requested())
			}
		})
	}
}

// Real apt reads Release and Release.gpg when there is no InRelease, and
// refuses a repository whose signature it cannot verify.
func TestAPT_ReleaseGPGAloneWorksAndAWrongKeyIsRefused(t *testing.T) {
	e := newEnv(t)
	c := newAptClient(t, e, "debian:bookworm-slim")
	s, stranger := newSigner(t), newSigner(t)
	e.registerKeys(t, e.expiring, s.public(t))
	e.publish(t, e.expiring, "stable", deb{name: "kurra-hello", version: "1.0-1", arch: "amd64"})
	revision, release := e.pending(t, e.expiring, "stable")
	requireStatus(t, e.putSignatures(e.expiring, "stable", revision, s.detach(t, release), nil), http.StatusOK)

	c.configure("expiring", string(s.public(t)), false)
	out, err := c.exec("set -e\napt-get update\napt-get install -y kurra-hello\ndpkg -s kurra-hello | grep -E '^Status:'\n")
	if err != nil {
		t.Fatalf("%s", aptFailure(c, err, out))
	}
	reqs := c.requested()
	if !strings.Contains(reqs, "404 GET /apt/expiring/dists/stable/InRelease") || !strings.Contains(reqs, "200 GET /apt/expiring/dists/stable/Release.gpg") {
		t.Errorf("apt did not fall back to Release.gpg:\n%s", reqs)
	}

	// The same repository with the key of someone else.
	c2 := newAptClient(t, e, "debian:bookworm-slim")
	c2.configure("expiring", string(stranger.public(t)), false)
	out, err = c2.exec("apt-get update 2>&1; apt-get install -y kurra-hello")
	if err == nil {
		t.Fatalf("apt installed from a repository signed with a key it does not trust:\n%s", out)
	}
	if !strings.Contains(out, "not signed") && !strings.Contains(out, "NO_PUBKEY") && !strings.Contains(out, "public key") {
		t.Errorf("apt's refusal:\n%s", out)
	}
}

// A registry without tenant signing serves an unsigned Release: apt refuses it
// when a key is required, and takes it from a source marked trusted.
func TestAPT_UnsignedRegistryNeedsTrustedYes(t *testing.T) {
	e := newEnv(t)
	c := newAptClient(t, e, "debian:bookworm-slim")
	s := newSigner(t)
	e.publish(t, e.hosted, "stable", deb{name: "kurra-hello", version: "1.0-1", arch: "amd64"})

	c.configure("corp", string(s.public(t)), false)
	if out, err := c.exec("apt-get update 2>&1; apt-get install -y kurra-hello"); err == nil {
		t.Fatalf("apt installed from an unsigned repository that must be signed:\n%s", out)
	}

	c.configure("corp", "", true)
	out, err := c.exec("set -e\napt-get update\napt-get install -y kurra-hello\ndpkg -s kurra-hello | grep -E '^Status:'\n")
	if err != nil {
		t.Fatalf("%s", aptFailure(c, err, out))
	}
	if !strings.Contains(out, "Status: install ok installed") {
		t.Errorf("apt output:\n%s", out)
	}
}

// apt matches an auth.conf entry by path prefix. Without a trailing slash the
// entry for one registry also matches a registry whose slug begins with it and
// its credentials are sent there; with the slash they are not.
func TestAPT_AuthConfEntryNeedsATrailingSlash(t *testing.T) {
	e := newEnv(t)
	c := newAptClient(t, e, "debian:bookworm-slim")
	off := false
	sibling, err := e.regs.Create(t.Context(), registries.Registry{TenantID: e.tenant, Ecosystem: ecosystem.Apt, Kind: registries.KindHosted, Slug: "corp-eu", DisplayName: "corp-eu", StrictMode: &off})
	if err != nil {
		t.Fatal(err)
	}
	e.publish(t, sibling, "stable", deb{name: "kurra-hello", version: "1.0-1", arch: "amd64"})
	update := func(machine string) string {
		script := fmt.Sprintf(`set -e
echo 'deb [trusted=yes] http://%s/apt/corp-eu/ stable main' > /etc/apt/sources.list.d/kurra.list
echo 'machine http://%s login x password %s' > /etc/apt/auth.conf.d/kurra.conf
apt-get update 2>&1 || true
`, c.host, machine, tokenMember)
		out, _ := c.exec("mkdir -p /etc/apt/auth.conf.d\n" + script)
		return out
	}
	if out := update(c.host + "/apt/corp"); strings.Contains(out, "401") {
		t.Errorf("an entry without a trailing slash was not matched by the sibling registry:\n%s", out)
	}
	if out := update(c.host + "/apt/corp/"); !strings.Contains(out, "401") {
		t.Errorf("an entry with a trailing slash was matched by the sibling registry:\n%s", out)
	}
}

// A hosted registry has no source packages: apt-get source finds nothing, and
// a deb-src line gets no Sources index.
func TestAPT_HostedRegistriesAreBinaryOnly(t *testing.T) {
	e := newEnv(t)
	c := newAptClient(t, e, "debian:bookworm-slim")
	e.publish(t, e.hosted, "stable", deb{name: "kurra-hello", version: "1.0-1", arch: "amd64"})
	c.configure("corp", "", true)
	out, err := c.exec(fmt.Sprintf(`echo 'deb-src [trusted=yes] http://%s/apt/corp/ stable main' >> /etc/apt/sources.list.d/kurra.list
apt-get update 2>&1
apt-get source kurra-hello 2>&1
`, c.host))
	if err == nil {
		t.Fatalf("apt-get source succeeded:\n%s", out)
	}
	t.Logf("apt's answer to a deb-src line and apt-get source:\n%s", out)
	if strings.Contains(c.requested(), "200 GET /apt/corp/dists/stable/main/source/Sources") {
		t.Errorf("kurra served a Sources index:\n%s", c.requested())
	}
}
