package apkhosted_test

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/kurra-dev/kurra/internal/apkfile"
	"github.com/kurra-dev/kurra/internal/apkfile/apkfiletest"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/registries"
)

// fakeAlpine is an Alpine repository of one signed index and the packages it
// lists, for a mirror to point at.
type fakeAlpine struct {
	srv         *httptest.Server
	indexHits   atomic.Int32
	packageHits atomic.Int32
}

func newFakeAlpine(t *testing.T, arch string, s signer, packages ...pkg) *fakeAlpine {
	t.Helper()
	files := map[string][]byte{}
	var entries []apkfile.IndexEntry
	for _, p := range packages {
		raw := p.bytes()
		parsed, err := apkfile.Parse(bytes.NewReader(raw))
		if err != nil {
			t.Fatalf("parse %s: %v", p.filename(), err)
		}
		entries = append(entries, parsed.IndexEntry(int64(len(raw))))
		files["/"+branch+"/main/"+arch+"/"+p.filename()] = raw
	}
	files["/"+branch+"/main/"+arch+"/APKINDEX.tar.gz"] = apkfiletest.BuildIndex(entries, "fake alpine", s.key, s.name, apkfile.AlgoSHA256)

	up := &fakeAlpine{}
	up.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, ok := files[r.URL.Path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		if strings.HasSuffix(r.URL.Path, "APKINDEX.tar.gz") {
			up.indexHits.Add(1)
		} else {
			up.packageHits.Add(1)
		}
		_, _ = w.Write(body)
	}))
	t.Cleanup(up.srv.Close)
	return up
}

func (e *env) createMirror(t *testing.T, slug, upstream string) {
	t.Helper()
	if _, err := e.regs.Create(context.Background(), registries.Registry{
		TenantID: e.tenant, Ecosystem: ecosystem.Apk, Kind: registries.KindMirror, Slug: slug, DisplayName: slug, UpstreamURL: upstream,
	}); err != nil {
		t.Fatalf("create mirror: %v", err)
	}
}

// Real apk, through a mirror of a signed upstream: the upstream's signature
// verifies on the relayed bytes, the package installs and is cached, a second
// client installs without the upstream serving the file again, and with the
// upstream gone apk can still update and install.
func TestApkMirror_UpdatesInstallsAndSurvivesAnOutage(t *testing.T) {
	for _, image := range apkClientImages {
		t.Run(image, func(t *testing.T) {
			e := newEnv(t)
			c := newApkClient(t, e, image)
			s := newSigner(t)
			up := newFakeAlpine(t, c.arch, s, pkg{name: "kurra-hello", version: "1.0-r0", arch: c.arch, key: s.key, keyName: s.name})
			e.createMirror(t, "chain", up.srv.URL)
			keys := map[string]string{s.name: s.publicPEM(t)}
			c.configure("chain", keys)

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
			if up.packageHits.Load() != 1 {
				t.Errorf("upstream package hits = %d, want 1", up.packageHits.Load())
			}
			if reqs := c.requested(); !strings.Contains(reqs, "200 GET /apk/chain/v3.20/main/"+c.arch+"/kurra-hello-1.0-r0.apk") {
				t.Errorf("requests lack the package:\n%s", reqs)
			}

			// A second client: the package is a cache hit.
			c2 := newApkClient(t, e, image)
			c2.configure("chain", keys)
			if out, err := c2.exec("apk --no-cache update && apk --no-cache add kurra-hello && test -f /usr/bin/kurra-hello"); err != nil {
				t.Fatalf("second client: %s", apkFailure(c2, err, out))
			}
			if up.packageHits.Load() != 1 {
				t.Errorf("the second install reached the upstream: package hits = %d", up.packageHits.Load())
			}

			// With the upstream gone the index is served stale and the package
			// from the cache.
			up.srv.Close()
			c3 := newApkClient(t, e, image)
			c3.configure("chain", keys)
			out, err = c3.exec("apk --no-cache update && apk --no-cache add kurra-hello && test -f /usr/bin/kurra-hello")
			if err != nil {
				t.Fatalf("with the upstream down: %s", apkFailure(c3, err, out))
			}

			// A client that does not trust the upstream's key refuses the relayed
			// index: the mirror does not re-sign.
			c4 := newApkClient(t, e, image)
			c4.configure("chain", nil)
			if out, err := c4.exec("apk --no-cache add kurra-hello 2>&1"); err == nil {
				t.Fatalf("apk installed through a mirror without trusting the upstream's key:\n%s", out)
			}
		})
	}
}

// A mirror answers HEAD for a package file with a 405, and apk, which only
// GETs, is not affected.
func TestApkMirror_HeadOnAPackageIsRefused(t *testing.T) {
	e := newEnv(t)
	s := newSigner(t)
	up := newFakeAlpine(t, "x86_64", s, pkg{name: "kurra-hello", version: "1.0-r0", arch: "x86_64", key: s.key, keyName: s.name})
	e.createMirror(t, "chain", up.srv.URL)
	req := httptest.NewRequest(http.MethodHead, "/apk/chain/"+branch+"/main/x86_64/kurra-hello-1.0-r0.apk", nil)
	req.SetBasicAuth("token", tokenMember)
	requireStatus(t, serve(e.router, req), http.StatusMethodNotAllowed)
}
