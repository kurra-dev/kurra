package apthosted_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/debfile/debfiletest"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/reservations"
)

// nameDenier refuses the names it holds, as a hosted registry's reservation
// would.
type nameDenier map[string]bool

func (d nameDenier) MirrorDenied(_ context.Context, _ string, eco ecosystem.Ecosystem, name string, _ registries.Addressing) (reservations.Denial, error) {
	if d[name] {
		return reservations.Denial{Denied: true, Reason: reservations.DenyReserved, Status: reservations.DeniedStatus(eco)}, nil
	}
	return reservations.Denial{}, nil
}

var _ api.MirrorDenier = nameDenier(nil)

// chainMirror makes a mirror registry whose upstream is the tenant's signed
// hosted registry, reached over real HTTP with the token the mirror's
// credential would carry. Closing the returned server is an outage.
func chainMirror(t *testing.T, e *env, slug string) (registries.Registry, *httptest.Server) {
	t.Helper()
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.SetBasicAuth("kurra", tokenMember)
		e.router.ServeHTTP(w, r)
	}))
	t.Cleanup(upstream.Close)
	reg, err := e.regs.Create(context.Background(), registries.Registry{
		TenantID: e.tenant, Ecosystem: registries.Apt, Kind: registries.KindMirror, Slug: slug, DisplayName: slug,
		UpstreamURL: upstream.URL + "/apt/" + signedSlug,
	})
	if err != nil {
		t.Fatalf("create mirror: %v", err)
	}
	return reg, upstream
}

// Real apt, through a mirror of a repository whose Release the tenant signed:
// the signature verifies on the relayed bytes, the index is fetched by hash and
// cached under the mirror's prefix, the package installs, and when the upstream
// goes down apt can still update from the last Release.
func TestAPTMirror_UpdatesInstallsAndSurvivesAnOutage(t *testing.T) {
	for _, image := range []string{"debian:bookworm-slim", "debian:trixie-slim"} {
		t.Run(image, func(t *testing.T) {
			e := newEnv(t)
			c := newAptClient(t, e, image)
			s := newSigner(t)
			e.registerKeys(t, e.signed, s.public(t))
			e.publish(t, e.signed, "stable", deb{name: "kurra-hello", version: "1.0-1", arch: "amd64"})
			e.signAndActivate(t, e.signed, "stable", s)
			mirror, upstream := chainMirror(t, e, "chain")
			c.configure("chain", string(s.public(t)), false)

			out, err := c.exec(`set -e
apt-get update
apt-get install -y kurra-hello
dpkg -s kurra-hello | grep -E '^(Version|Status):'
`)
			if err != nil {
				t.Fatalf("%s", aptFailure(c, err, out))
			}
			if !strings.Contains(out, "Version: 1.0-1") || !strings.Contains(out, "Status: install ok installed") {
				t.Errorf("apt output:\n%s", out)
			}
			reqs := c.requested()
			for _, want := range []string{"200 GET /apt/chain/dists/stable/InRelease", "200 GET /apt/chain/pool/k/kurra-hello/kurra-hello_1.0-1_amd64.deb"} {
				if !strings.Contains(reqs, want) {
					t.Errorf("requests lack %q:\n%s", want, reqs)
				}
			}
			if !strings.Contains(reqs, "200 GET /apt/chain/dists/stable/main/binary-amd64/by-hash/SHA") {
				t.Errorf("apt did not fetch the index by hash through the mirror:\n%s", reqs)
			}
			page, err := e.blobs.ListPrefix(t.Context(), mirror.ID+"/", "", 100)
			if err != nil || len(page.Objects) < 2 {
				t.Errorf("objects under the mirror's prefix = %v (err %v), want the index and the package", page.Objects, err)
			}

			// A second client, with the upstream gone, still updates and installs
			// from what the mirror holds: the Release is served stale, the index
			// and the package from the cache.
			upstream.Close()
			c2 := newAptClient(t, e, image)
			c2.configure("chain", string(s.public(t)), false)
			out, err = c2.exec(`set -e
apt-get update
apt-get install -y kurra-hello
dpkg -s kurra-hello | grep -E '^Status:'
`)
			if err != nil {
				t.Fatalf("with the upstream down: %s", aptFailure(c2, err, out))
			}
			if strings.Contains(out, "Err:") || !strings.Contains(out, "Status: install ok installed") {
				t.Errorf("apt output with the upstream down:\n%s", out)
			}
		})
	}
}

// A package a hosted registry's names cover is refused when apt downloads it,
// and apt aborts the whole install; the listing itself is untouched, so update
// still works and an unrelated package installs.
func TestAPTMirror_DeniedPackageAbortsTheInstall(t *testing.T) {
	e := newEnv(t)
	c := newAptClient(t, e, "debian:bookworm-slim")
	s := newSigner(t)
	e.registerKeys(t, e.signed, s.public(t))
	e.publish(t, e.signed, "stable", deb{name: "kurra-hello", version: "1.0-1", arch: "amd64"})
	e.publish(t, e.signed, "stable", deb{name: "kurra-other", version: "2.0-1", arch: "amd64"})
	e.signAndActivate(t, e.signed, "stable", s)
	mirror, _ := chainMirror(t, e, "chain")

	e.deps.MirrorDenier = nameDenier{"kurra-hello": true}
	e.router = api.NewRouter(e.deps)
	c.configure("chain", string(s.public(t)), false)

	out, err := c.exec("apt-get update 2>&1")
	if err != nil {
		t.Fatalf("update with a denied package listed: %s", aptFailure(c, err, out))
	}
	out, err = c.exec("apt-get install -y kurra-hello kurra-other 2>&1; echo exit=$?")
	if !strings.Contains(out, "exit=100") {
		t.Fatalf("apt did not abort the install (err %v):\n%s\nrequests:\n%s", err, out, c.requested())
	}
	if !strings.Contains(c.requested(), "403 GET /apt/chain/pool/k/kurra-hello/kurra-hello_1.0-1_amd64.deb") {
		t.Errorf("the denied package was not refused with a 403:\n%s", c.requested())
	}
	t.Logf("apt's report of a denied package:\n%s", out)
	if out, _ := c.exec("dpkg -s kurra-other 2>&1 | grep -E '^Status:'"); strings.Contains(out, "installed") {
		t.Errorf("a package was installed although the transaction was refused:\n%s", out)
	}

	// The unrelated package installs on its own.
	out, err = c.exec("apt-get install -y kurra-other 2>&1 && dpkg -s kurra-other | grep -E '^Status:'")
	if err != nil || !strings.Contains(out, "Status: install ok installed") {
		t.Fatalf("an unrelated package: %s", aptFailure(c, err, out))
	}
	// The denied package was never stored in the mirror's cache.
	page, err := e.blobs.ListPrefix(t.Context(), mirror.ID+"/", "", 100)
	if err != nil {
		t.Fatal(err)
	}
	for _, o := range page.Objects {
		if strings.Contains(o.Key, "kurra-hello_1.0-1") {
			t.Errorf("the denied package is cached: %s", o.Key)
		}
	}
}

// A flat repository (no dists/, packages beside the index, suite "./") is
// served by a mirror and apt installs from it, with Filename entries relative
// to the sources.list line.
func TestAPTMirror_FlatRepository(t *testing.T) {
	e := newEnv(t)
	c := newAptClient(t, e, "debian:bookworm-slim")

	d := deb{name: "kurra-flat", version: "1.0-1", arch: "amd64"}
	pkg := d.bytes()
	sum := sha256.Sum256(pkg)
	packages := debfiletest.ControlFile(debfiletest.Options{Package: d.name, Version: d.version, Arch: d.arch}) +
		fmt.Sprintf("Filename: ./kurra-flat_1.0-1_amd64.deb\nSize: %d\nSHA256: %s\n", len(pkg), hex.EncodeToString(sum[:]))
	pkgSum := sha256.Sum256([]byte(packages))
	release := fmt.Sprintf("Origin: flat\nLabel: flat\nSuite: flat\nDate: %s\nSHA256:\n %s %d Packages\n",
		time.Now().UTC().Format("Mon, 02 Jan 2006 15:04:05 UTC"), hex.EncodeToString(pkgSum[:]), len(packages))
	files := map[string][]byte{
		"/flat/Release":                    []byte(release),
		"/flat/Packages":                   []byte(packages),
		"/flat/kurra-flat_1.0-1_amd64.deb": pkg,
	}
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, ok := files[r.URL.Path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write(body)
	}))
	t.Cleanup(upstream.Close)
	if _, err := e.regs.Create(context.Background(), registries.Registry{
		TenantID: e.tenant, Ecosystem: registries.Apt, Kind: registries.KindMirror, Slug: "flat", DisplayName: "flat",
		UpstreamURL: upstream.URL + "/flat",
	}); err != nil {
		t.Fatalf("create mirror: %v", err)
	}

	script := fmt.Sprintf(`set -e
echo 'deb [trusted=yes] http://%[1]s/apt/flat/ ./' > /etc/apt/sources.list.d/kurra.list
mkdir -p /etc/apt/auth.conf.d
echo 'machine http://%[1]s/apt/flat/ login x password %[2]s' > /etc/apt/auth.conf.d/kurra.conf
apt-get update
apt-get install -y kurra-flat
dpkg -s kurra-flat | grep -E '^Status:'
`, c.host, tokenMember)
	out, err := c.exec(script)
	if err != nil {
		t.Fatalf("%s", aptFailure(c, err, out))
	}
	if !strings.Contains(out, "Status: install ok installed") {
		t.Errorf("apt output:\n%s", out)
	}
	reqs := c.requested()
	if !strings.Contains(reqs, "GET /apt/flat/Release") && !strings.Contains(reqs, "GET /apt/flat/./Release") {
		t.Errorf("apt did not read the flat repository's Release:\n%s", reqs)
	}
	t.Logf("requests apt made to a flat repository:\n%s", reqs)
}
