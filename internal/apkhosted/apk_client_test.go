package apkhosted_test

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

	"github.com/kurra-dev/kurra/internal/apkfile"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/signingkeys"
)

// apkClientImages are the Alpine images the real apk runs from: 3.20 ships
// apk-tools 2, the newest image apk-tools 3, which still reads this format.
var apkClientImages = []string{"alpine:3.20", "alpine:3"}

// apkClient runs the real apk (an Alpine container image) against a kurra
// served on all interfaces, so the container reaches it as
// host.docker.internal. The container lives for the whole test. It skips when
// docker or the image is missing; it never pulls.
type apkClient struct {
	t         *testing.T
	host      string // host:port of the server as the container sees it
	container string
	arch      string // the architecture apk reports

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
func (c *apkClient) requested() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return strings.Join(c.log, "\n")
}

func newApkClient(t *testing.T, e *env, image string) *apkClient {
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
	client := &apkClient{t: t}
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

	client.container = "kurra-apk-" + strconv.FormatInt(time.Now().UnixNano(), 36)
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
	// Only the kurra repository is configured: no Alpine mirror, no network.
	arch, err := client.exec(`: > /etc/apk/repositories; rm -f /etc/apk/keys/*; apk --print-arch`)
	if err != nil {
		t.Fatalf("prepare container: %v\n%s", err, arch)
	}
	client.arch = strings.TrimSpace(arch)
	return client
}

// exec runs script in the container and returns its combined output.
func (c *apkClient) exec(script string) (string, error) {
	c.t.Helper()
	cmd := exec.Command("docker", "exec", c.container, "sh", "-c", script)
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
		return out.String(), fmt.Errorf("apk run timed out")
	}
}

// execIn runs script in the container with stdin and returns its stdout alone,
// byte for byte.
func (c *apkClient) execIn(script string, stdin []byte) ([]byte, error) {
	c.t.Helper()
	cmd := exec.Command("docker", "exec", "-i", c.container, "sh", "-c", script)
	var out, errOut bytes.Buffer
	cmd.Stdin, cmd.Stdout, cmd.Stderr = bytes.NewReader(stdin), &out, &errOut
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("%w: %s", err, errOut.String())
	}
	return out.Bytes(), nil
}

// repoURL is the repository line a user puts in /etc/apk/repositories, with
// the token as the Basic password.
func (c *apkClient) repoURL(slug string) string {
	return fmt.Sprintf("http://token:%s@%s/apk/%s/%s/main", tokenMember, c.host, slug, branch)
}

// configure makes slug the only repository, trusting the public keys (name to
// PEM) in /etc/apk/keys.
func (c *apkClient) configure(slug string, keys map[string]string) {
	c.t.Helper()
	script := fmt.Sprintf("set -e\nrm -f /etc/apk/keys/*\necho '%s' > /etc/apk/repositories\n", c.repoURL(slug))
	for name, pemKey := range keys {
		script += fmt.Sprintf("cat > /etc/apk/keys/%s <<'KEY'\n%sKEY\n", name, pemKey)
	}
	if out, err := c.exec(script); err != nil {
		c.t.Fatalf("configure: %v\n%s", err, out)
	}
}

func apkFailure(c *apkClient, err error, out string) string {
	return fmt.Sprintf("apk failed: %v\n%s\nrequests:\n%s", err, out, c.requested())
}

// signAndActivate signs the pending index of branch/main/arch with s, as a
// tenant would outside kurra, and uploads the signature.
func (e *env) signAndActivate(t *testing.T, s signer, arch string) {
	t.Helper()
	revision, content := e.pending(t, e.signed, arch)
	requireStatus(t, e.putSignature(e.signed, arch, sigQuery(s, revision), s.sign(t, apkfile.AlgoSHA256, content)), http.StatusOK)
}

// Real apk installs from a registry without signing when told to accept an
// untrusted index, and refuses it otherwise.
func TestApk_InstallsFromAnUnsignedRegistry(t *testing.T) {
	for _, image := range apkClientImages {
		t.Run(image, func(t *testing.T) {
			e := newEnv(t)
			c := newApkClient(t, e, image)
			e.publish(t, e.hosted, pkg{name: "kurra-hello", version: "1.0-r0", arch: c.arch})
			c.configure(hostedSlug, nil)

			out, err := c.exec("apk --no-cache add kurra-hello 2>&1")
			if err == nil {
				t.Fatalf("apk installed from an unsigned index without --allow-untrusted:\n%s", out)
			}
			if !strings.Contains(strings.ToUpper(out), "UNTRUSTED") {
				t.Errorf("apk's refusal does not say untrusted:\n%s", out)
			}

			out, err = c.exec(`set -e
apk --no-cache --allow-untrusted add kurra-hello
apk info -e kurra-hello
cat /usr/bin/kurra-hello
`)
			if err != nil {
				t.Fatalf("%s", apkFailure(c, err, out))
			}
			if !strings.Contains(out, "kurra-hello 1.0-r0") {
				t.Errorf("installed file content missing:\n%s", out)
			}
			reqs := c.requested()
			for _, want := range []string{
				"200 GET /apk/corp/v3.20/main/" + c.arch + "/APKINDEX.tar.gz",
				"200 GET /apk/corp/v3.20/main/" + c.arch + "/kurra-hello-1.0-r0.apk",
			} {
				if !strings.Contains(reqs, want) {
					t.Errorf("requests lack %q:\n%s", want, reqs)
				}
			}
		})
	}
}

// Real apk, from a registry whose index the tenant signed outside kurra,
// installs with the tenant's key trusted and no --allow-untrusted, and refuses
// the same repository when the key it trusts under that name is another one.
func TestApk_InstallsFromATenantSignedRegistry(t *testing.T) {
	for _, image := range apkClientImages {
		t.Run(image, func(t *testing.T) {
			e := newEnv(t)
			c := newApkClient(t, e, image)
			s, stranger := newSigner(t), newSigner(t)
			e.register(t, e.signed, s)
			p := pkg{name: "kurra-hello", version: "1.0-r0", arch: c.arch, key: s.key, keyName: s.name}
			e.publish(t, e.signed, p)
			e.signAndActivate(t, s, c.arch)

			c.configure(signedSlug, map[string]string{s.name: s.publicPEM(t)})
			out, err := c.exec(`set -e
apk --no-cache update
apk --no-cache add kurra-hello
cat /usr/bin/kurra-hello
`)
			if err != nil {
				t.Fatalf("%s", apkFailure(c, err, out))
			}
			if !strings.Contains(out, "kurra-hello 1.0-r0") {
				t.Errorf("installed file content missing:\n%s", out)
			}

			// A newer package makes a pending index; clients keep the signed one
			// until the tenant signs again, then find the upgrade.
			e.publish(t, e.signed, pkg{name: "kurra-hello", version: "1.1-r0", arch: c.arch, key: s.key, keyName: s.name})
			out, err = c.exec("apk --no-cache update && apk --no-cache version kurra-hello 2>&1")
			if err != nil || strings.Contains(out, "<") {
				t.Fatalf("apk saw the unsigned pending index (err %v):\n%s", err, out)
			}
			e.signAndActivate(t, s, c.arch)
			out, err = c.exec("apk --no-cache update && apk --no-cache upgrade kurra-hello 2>&1 && cat /usr/bin/kurra-hello")
			if err != nil || !strings.Contains(out, "kurra-hello 1.1-r0") {
				t.Fatalf("upgrade after the second signature: %s", apkFailure(c, err, out))
			}

			// The same repository against a client that trusts another key under
			// the name the index is signed with.
			c2 := newApkClient(t, e, image)
			c2.configure(signedSlug, map[string]string{s.name: stranger.publicPEM(t)})
			out, err = c2.exec("apk --no-cache update 2>&1; apk --no-cache add kurra-hello 2>&1")
			if err == nil {
				t.Fatalf("apk installed from an index signed with a key it does not trust:\n%s", out)
			}
			t.Logf("apk's refusal of a wrong key:\n%s", out)
			if !strings.Contains(out, "BAD signature") && !strings.Contains(strings.ToUpper(out), "UNTRUSTED") {
				t.Errorf("apk's refusal:\n%s", out)
			}

			// And one that has no key at all.
			c3 := newApkClient(t, e, image)
			c3.configure(signedSlug, nil)
			if out, err := c3.exec("apk --no-cache add kurra-hello 2>&1"); err == nil {
				t.Fatalf("apk installed with no trusted key:\n%s", out)
			}
		})
	}
}

// The documented signing workflow, with the tools a tenant has: openssl makes
// the key and the signature of the pending index, and abuild-sign makes the same
// signature inside a signed index. Both are accepted by kurra and trusted by
// apk. It needs network access in the container to install the tools, and
// skips without it.
func TestApk_TenantSignsWithOpenSSLAndAbuildSign(t *testing.T) {
	e := newEnv(t)
	c := newApkClient(t, e, "alpine:3.20")
	const cdn = "https://dl-cdn.alpinelinux.org/alpine/v3.20"
	if out, err := c.exec("apk add --no-cache --allow-untrusted --repositories-file /dev/null -X " + cdn + "/main -X " + cdn + "/community openssl abuild 2>&1"); err != nil {
		t.Skipf("cannot install openssl and abuild in the container: %v\n%s", err, out)
	}
	const name = "tenant@example.test-5f3a9c10.rsa.pub"
	script := `set -e
cd /tmp
openssl genrsa -out tenant.rsa 2048 2>/dev/null
openssl rsa -in tenant.rsa -pubout -out ` + name + ` 2>/dev/null
cat ` + name
	pub, err := c.execIn(script, nil)
	if err != nil {
		t.Fatalf("generate a key: %v", err)
	}

	// Upload before the key is registered, so the package carries no signature.
	e.publish(t, e.signed, pkg{name: "kurra-hello", version: "1.0-r0", arch: c.arch})
	registerPEM(t, e, e.signed, name, pub)

	revision, content := e.pending(t, e.signed, c.arch)
	sig, err := c.execIn("openssl dgst -sha256 -sign /tmp/tenant.rsa", content)
	if err != nil {
		t.Fatalf("openssl: %v", err)
	}
	// abuild-sign signs a whole APKINDEX.tar.gz and writes it back; the raw
	// signature is the content of the first entry of its signature segment.
	signed, err := c.execIn("cat > /tmp/APKINDEX.tar.gz && abuild-sign -k /tmp/tenant.rsa -p /tmp/"+name+" /tmp/APKINDEX.tar.gz >&2 && cat /tmp/APKINDEX.tar.gz", content)
	if err != nil {
		t.Fatalf("abuild-sign: %v", err)
	}
	idx, err := apkfile.ParseIndex(bytes.NewReader(signed))
	if err != nil {
		t.Fatalf("parse the index abuild-sign wrote: %v", err)
	}
	// abuild-sign signs indexes with SHA-1 (a .SIGN.RSA. entry).
	if idx.Signature == nil || idx.Signature.KeyName != name || idx.Signature.Algo != apkfile.AlgoSHA1 {
		t.Fatalf("abuild-sign signature = %+v", idx.Signature)
	}
	if !bytes.Equal(idx.SignedBytes(), content) {
		t.Fatal("abuild-sign changed the content segment")
	}
	// PKCS#1 v1.5 is deterministic: openssl makes the same SHA-1 signature.
	sha1Sig, err := c.execIn("openssl dgst -sha1 -sign /tmp/tenant.rsa", content)
	if err != nil {
		t.Fatalf("openssl sha1: %v", err)
	}
	if !bytes.Equal(idx.Signature.Sig, sha1Sig) {
		t.Fatal("openssl and abuild-sign made different SHA-1 signatures")
	}
	q := "key_name=" + name + "&hash=sha256&revision=" + revision
	if rec := e.putSignature(e.signed, c.arch, q, sig); rec.Code != http.StatusOK {
		t.Fatalf("signature refused: %d %s", rec.Code, rec.Body.String())
	}

	c2 := newApkClient(t, e, "alpine:3.20")
	c2.configure(signedSlug, map[string]string{name: string(pub)})
	out, err := c2.exec("apk --no-cache update && apk --no-cache add kurra-hello && cat /usr/bin/kurra-hello")
	if err != nil || !strings.Contains(out, "kurra-hello 1.0-r0") {
		t.Fatalf("%s", apkFailure(c2, err, out))
	}
}

// A package built and signed by Alpine itself uploads to a hosted registry and
// installs from it. It needs network access to fetch the package, and skips
// without it.
func TestApk_InstallsARealAlpinePackage(t *testing.T) {
	e := newEnv(t)
	c := newApkClient(t, e, "alpine:3.20")
	const cdn = "https://dl-cdn.alpinelinux.org/alpine/v3.20/main"
	file, err := c.execIn("cd /tmp && apk fetch --no-cache --allow-untrusted --repositories-file /dev/null -X "+cdn+" -o /tmp tzdata >&2 && cat /tmp/tzdata-*.apk", nil)
	if err != nil || len(file) == 0 {
		t.Skipf("cannot fetch a package from the Alpine mirror: %v", err)
	}
	parsed, err := apkfile.Parse(bytes.NewReader(file))
	if err != nil {
		t.Fatalf("parse the real package: %v", err)
	}
	if parsed.Signature == nil || parsed.Info.Arch != c.arch {
		t.Fatalf("package = %+v, %+v", parsed.Signature, parsed.Info)
	}
	rec := e.upload(t, e.hosted, uploadForm{data: file, filename: parsed.Info.Name + "-" + parsed.Info.Version + ".apk", branch: branch})
	requireStatus(t, rec, http.StatusCreated)

	c.configure(hostedSlug, nil)
	out, err := c.exec("apk --no-cache --allow-untrusted add tzdata && ls /usr/share/zoneinfo/UTC")
	if err != nil || !strings.Contains(out, "zoneinfo/UTC") {
		t.Fatalf("%s", apkFailure(c, err, out))
	}
}

// registerPEM adds a PEM public key to the registry under name.
func registerPEM(t *testing.T, e *env, reg registries.Registry, name string, pem []byte) {
	t.Helper()
	parsed, err := signingkeys.ParseRSA(pem)
	if err != nil {
		t.Fatalf("parse key: %v", err)
	}
	if _, err := e.keys.Add(context.Background(), reg.TenantID, reg.ID, name, "user-admin", []signingkeys.ParsedKey{parsed}); err != nil {
		t.Fatalf("add key: %v", err)
	}
}

// A removed package leaves the index at once and is a 404 for a client that
// still holds the old index; a restore brings it back, a purge ends it.
func TestApk_RemovedPackageIsGoneUntilRestored(t *testing.T) {
	e := newEnv(t)
	c := newApkClient(t, e, "alpine:3.20")
	e.publish(t, e.hosted, pkg{name: "kurra-hello", version: "1.0-r0", arch: c.arch})
	e.publish(t, e.hosted, pkg{name: "kurra-other", version: "1.0-r0", arch: c.arch})
	c.configure(hostedSlug, nil)
	body := []byte(`{"name":"kurra-hello","version":"1.0-r0"}`)
	call := func(action string) {
		t.Helper()
		requireStatus(t, e.admin(http.MethodPost, e.adminPath(e.hosted, "/apk-packages/"+action), tokenAdmin, body), http.StatusOK)
	}

	// With a cache apk keeps the index it fetched until the next update, so
	// it stands for a client holding an old index.
	out, err := c.exec(`set -e
mkdir -p /var/cache/apk && ln -sf /var/cache/apk /etc/apk/cache
apk --allow-untrusted update
`)
	if err != nil {
		t.Fatalf("update: %s", apkFailure(c, err, out))
	}
	call("remove")
	// The old index still names the file, and the file is a 404.
	out, err = c.exec("apk --allow-untrusted add kurra-hello 2>&1")
	if err == nil {
		t.Fatalf("apk installed a removed package from its old index:\n%s", out)
	}
	if !strings.Contains(c.requested(), "404 GET /apk/corp/v3.20/main/"+c.arch+"/kurra-hello-1.0-r0.apk") {
		t.Errorf("apk did not ask for the removed file:\n%s\n%s", out, c.requested())
	}

	// After an update the package is unknown, and others still install.
	out, err = c.exec("apk --allow-untrusted update 2>&1; apk --allow-untrusted add kurra-hello 2>&1")
	if err == nil || !strings.Contains(out, "unable to select packages") {
		t.Fatalf("apk offered a removed package after update (err %v):\n%s", err, out)
	}
	// A refused add leaves the name in the world file, which blocks the next
	// transaction.
	if out, err := c.exec("sed -i '/kurra-hello/d' /etc/apk/world; apk --allow-untrusted add kurra-other 2>&1"); err != nil {
		t.Fatalf("an untouched package: %s", apkFailure(c, err, out))
	}

	call("restore")
	if out, err := c.exec("apk --allow-untrusted update && apk --allow-untrusted add kurra-hello && cat /usr/bin/kurra-hello"); err != nil || !strings.Contains(out, "kurra-hello 1.0-r0") {
		t.Fatalf("install after the restore: %s", apkFailure(c, err, out))
	}

	call("remove")
	call("purge")
	c2 := newApkClient(t, e, "alpine:3.20")
	c2.configure(hostedSlug, nil)
	if out, err := c2.exec("apk --no-cache --allow-untrusted add kurra-hello 2>&1"); err == nil {
		t.Fatalf("a fresh client installed a purged package:\n%s", out)
	}
	requireStatus(t, e.admin(http.MethodPost, e.adminPath(e.hosted, "/apk-packages/restore"), tokenAdmin, body), http.StatusConflict)
}

// With tenant signing the signed index keeps listing a removed package until
// the tenant signs the new snapshot: apk fails on the missing file in between,
// and no longer sees the package after.
func TestApk_RemovalUnderTenantSigningWaitsForANewSignature(t *testing.T) {
	e := newEnv(t)
	c := newApkClient(t, e, "alpine:3.20")
	s := newSigner(t)
	e.register(t, e.signed, s)
	for _, name := range []string{"kurra-hello", "kurra-other"} {
		e.publish(t, e.signed, pkg{name: name, version: "1.0-r0", arch: c.arch, key: s.key, keyName: s.name})
	}
	e.signAndActivate(t, s, c.arch)
	c.configure(signedSlug, map[string]string{s.name: s.publicPEM(t)})
	// The cache keeps the signed index apk fetched until the next update.
	if out, err := c.exec("mkdir -p /var/cache/apk && ln -sf /var/cache/apk /etc/apk/cache && apk update"); err != nil {
		t.Fatalf("update: %s", apkFailure(c, err, out))
	}

	requireStatus(t, e.admin(http.MethodPost, e.adminPath(e.signed, "/apk-packages/remove"), tokenAdmin, []byte(`{"name":"kurra-hello","version":"1.0-r0"}`)), http.StatusOK)
	out, err := c.exec("apk add kurra-hello 2>&1")
	if err == nil {
		t.Fatalf("apk installed a removed package from the old signed index:\n%s", out)
	}
	if !strings.Contains(c.requested(), "404 GET /apk/signed/v3.20/main/"+c.arch+"/kurra-hello-1.0-r0.apk") {
		t.Errorf("apk did not try the removed file, so it did not see the old listing:\n%s", c.requested())
	}

	e.signAndActivate(t, s, c.arch)
	out, err = c.exec("apk update 2>&1; apk add kurra-hello 2>&1")
	if err == nil || !strings.Contains(out, "unable to select packages") {
		t.Fatalf("apk did not report the package as unknown (err %v):\n%s", err, out)
	}
	if out, err := c.exec("sed -i '/kurra-hello/d' /etc/apk/world; apk add kurra-other 2>&1"); err != nil {
		t.Fatalf("an untouched package no longer installs: %v\n%s", err, out)
	}
}
