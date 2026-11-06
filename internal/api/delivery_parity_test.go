package api

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/policy"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/storage/storagetest"
)

// deliveryRig is one ecosystem's mirror, served through its real routes: the
// deps it runs on, a way to send it a request, and the paths and bytes the
// parity cases use.
type deliveryRig struct {
	deps *Deps
	// do sends a request to the mirror; path is what follows the mirror's
	// own prefix in the table below, as the ecosystem's tests spell it.
	do func(method, path string) *httptest.ResponseRecorder
	// rebuild remakes the router after deps change, for environments that
	// build it once. nil when every request reads deps afresh.
	rebuild func()
	// prime lists documents fetched, in proxy mode, before the artifact.
	prime []string
	// artifact is a route of the redirectable class and body is exactly what
	// it serves.
	artifact string
	body     string
	// metadata is a route that always streams; empty when the ecosystem's
	// fake upstream serves none through the gateway.
	metadata string
}

// deliveryRow is one ecosystem in the parity table.
type deliveryRow struct {
	name      string
	ecosystem ecosystem.Ecosystem
	// proxyOnly rows never redirect, whatever the tenant's delivery_mode.
	proxyOnly bool
	build     func(t *testing.T) *deliveryRig
	// skip maps a case name to why it can't run for this ecosystem.
	skip map[string]string
}

func deliveryRows() []deliveryRow {
	return []deliveryRow{
		{name: "npm", ecosystem: ecosystem.NPM, build: npmDeliveryRig},
		{name: "pypi", ecosystem: ecosystem.PyPI, build: pypiDeliveryRig},
		{name: "maven", ecosystem: ecosystem.Maven, build: mavenDeliveryRig},
		{name: "nuget", ecosystem: ecosystem.NuGet, build: nugetDeliveryRig},
		{name: "go", ecosystem: ecosystem.Go, build: goDeliveryRig},
		{name: "cargo", ecosystem: ecosystem.Cargo, build: cargoDeliveryRig},
		{name: "rubygems", ecosystem: ecosystem.RubyGems, build: rubygemsDeliveryRig},
		{name: "composer", ecosystem: ecosystem.Composer, build: composerDeliveryRig},
		{name: "terraform", ecosystem: ecosystem.Terraform, build: terraformDeliveryRig},
		{name: "apt", ecosystem: ecosystem.Apt, build: aptDeliveryRig},
		{name: "rpm", ecosystem: ecosystem.RPM, build: rpmDeliveryRig},
		{name: "apk", ecosystem: ecosystem.Apk, proxyOnly: true, build: apkDeliveryRig},
		{name: "docker", ecosystem: ecosystem.Docker, build: dockerDeliveryRig},
		{name: "helm-classic", ecosystem: ecosystem.Helm, proxyOnly: true, build: helmClassicDeliveryRig},
		{name: "helm-oci", ecosystem: ecosystem.Helm, build: helmOCIDeliveryRig},
		{name: "homebrew", ecosystem: ecosystem.Homebrew, build: homebrewDeliveryRig},
	}
}

// homebrewDeliveryRig serves a bottle the map knows, through a router the
// environment keeps, with its index as the route that always streams.
func homebrewDeliveryRig(t *testing.T) *deliveryRig {
	env := newHomebrewEnv(t)
	const body = "jq bottle bytes"
	digest := env.bottle("jq", "1.8.2", body)
	tag, _, _ := env.index("jq", "1.8.2", "jq sonoma")
	return &deliveryRig{
		deps:     &env.deps,
		do:       func(method, path string) *httptest.ResponseRecorder { return env.do(method, "/homebrew/brew/v2"+path) },
		rebuild:  func() { env.router = nil },
		artifact: "/homebrew/core/jq/blobs/" + digest,
		body:     body,
		metadata: "/homebrew/core/jq/manifests/" + tag,
	}
}

func npmDeliveryRig(t *testing.T) *deliveryRig {
	env := newNpmMirrorEnv(t)
	return &deliveryRig{
		deps: &env.deps,
		do: func(method, path string) *httptest.ResponseRecorder {
			return doNpmRequest(NewRouter(env.deps), method, "/npm/mirror-a"+path, "kurra_test", nil)
		},
		artifact: "/lodash/-/lodash-1.0.0.tgz",
		body:     "bytes-from-a",
		metadata: "/lodash",
	}
}

func pypiDeliveryRig(t *testing.T) *deliveryRig {
	env := newPyPIMirrorEnv(t)
	filesHost := strings.TrimPrefix(env.a.files.URL, "http://")
	file := "/files/foo/http/" + filesHost + "/packages/aa/foo-1.0-py3-none-any.whl"
	return &deliveryRig{
		deps:     &env.deps,
		do:       func(method, path string) *httptest.ResponseRecorder { return env.do(method, "/pypi/mirror-a"+path, "") },
		prime:    []string{"/simple/foo/"},
		artifact: file,
		body:     "file-from-a:/packages/aa/foo-1.0-py3-none-any.whl",
		metadata: file + ".metadata",
	}
}

func mavenDeliveryRig(t *testing.T) *deliveryRig {
	env := newMavenMirrorEnv(t)
	return &deliveryRig{
		deps:     &env.deps,
		do:       func(method, path string) *httptest.ResponseRecorder { return env.do(method, "/maven/mirror-a"+path) },
		artifact: "/" + mavenLibJar,
		body:     "jar-from-a:" + mavenLibJar,
		metadata: "/" + mavenLibMeta,
	}
}

func nugetDeliveryRig(t *testing.T) *deliveryRig {
	env := newNuGetMirrorEnv(t)
	return &deliveryRig{
		deps:     &env.deps,
		do:       func(method, path string) *httptest.ResponseRecorder { return env.do(method, nugetA+path) },
		rebuild:  func() { env.router = nil },
		artifact: "/v3-flatcontainer/newtonsoft.json/13.0.3/newtonsoft.json.13.0.3.nupkg",
		body:     nugetPackageBytes("a", "newtonsoft.json", "13.0.3"),
		metadata: "/v3-flatcontainer/newtonsoft.json/13.0.3/newtonsoft.json.nuspec",
	}
}

func goDeliveryRig(t *testing.T) *deliveryRig {
	env := newGoMirrorEnv(t)
	return &deliveryRig{
		deps: &env.deps,
		do: func(method, path string) *httptest.ResponseRecorder {
			req := httptest.NewRequest(method, "/go/mirror-a"+path, nil)
			req.Header.Set("Authorization", "Bearer kurra_test")
			rec := httptest.NewRecorder()
			NewRouter(env.deps).ServeHTTP(rec, req)
			return rec
		},
		artifact: "/example.com/m/@v/v1.0.0.zip",
		body:     string(goFileBytes("a", "example.com/m", "v1.0.0.zip")),
		metadata: "/example.com/m/@v/v1.0.0.info",
	}
}

func cargoDeliveryRig(t *testing.T) *deliveryRig {
	env := newCargoMirrorEnv(t)
	return &deliveryRig{
		deps:     &env.deps,
		do:       func(method, path string) *httptest.ResponseRecorder { return env.do(method, "/cargo/mirror-a"+path) },
		artifact: "/api/v1/crates/foo/1.0.0/download",
		body:     string(cargoCrateBytes("a", "foo", "1.0.0")),
		metadata: "/3/f/foo",
	}
}

func rubygemsDeliveryRig(t *testing.T) *deliveryRig {
	env := newRubyGemsMirrorEnv(t)
	return &deliveryRig{
		deps:     &env.deps,
		do:       func(method, path string) *httptest.ResponseRecorder { return env.do(method, "/rubygems/mirror-a"+path) },
		prime:    []string{"/info/foo"},
		artifact: "/gems/foo-1.0.0.gem",
		body:     string(rubygemsGemBytes("a", "foo-1.0.0.gem")),
		metadata: "/info/foo",
	}
}

func composerDeliveryRig(t *testing.T) *deliveryRig {
	env := newComposerMirrorEnv(t)
	return &deliveryRig{
		deps: &env.deps,
		do: func(method, path string) *httptest.ResponseRecorder {
			return env.do(method, "/composer/mirror-a"+path, nil)
		},
		artifact: "/dists/psr/log/ref110.zip",
		body:     composerDistBytes("a", "/psr/log/1.1.0.zip"),
		metadata: "/p2/psr/log.json",
	}
}

func terraformDeliveryRig(t *testing.T) *deliveryRig {
	env := newTFMirrorEnv(t)
	zip, shasums, _ := env.providerLocations(t, tfHostA)
	return &deliveryRig{
		deps: &env.deps,
		// The download URLs kurra hands out are fetched without credentials,
		// as Terraform does.
		do:       func(method, path string) *httptest.ResponseRecorder { return env.request(method, tfHostA, path, "") },
		rebuild:  env.rebuild,
		artifact: zip,
		body:     string(tfZipBytes("a")),
		metadata: shasums,
	}
}

func aptDeliveryRig(t *testing.T) *deliveryRig {
	env := newAptMirrorEnv(t)
	return &deliveryRig{
		deps:     &env.deps,
		do:       func(method, path string) *httptest.ResponseRecorder { return env.do(method, "/apt/mirror-a"+path) },
		artifact: "/" + aptBashDeb,
		body:     env.a.body(aptBashDeb),
		metadata: "/" + aptInRelease,
	}
}

func rpmDeliveryRig(t *testing.T) *deliveryRig {
	env := newRPMMirrorEnv(t)
	return &deliveryRig{
		deps:     &env.deps,
		do:       func(method, path string) *httptest.ResponseRecorder { return env.do(method, "/rpm/mirror-a"+path) },
		artifact: "/" + rpmBashPath,
		body:     env.a.body(rpmBashPath),
		metadata: "/repodata/repomd.xml",
	}
}

func apkDeliveryRig(t *testing.T) *deliveryRig {
	env := newApkMirrorEnv(t, nil)
	return &deliveryRig{
		deps:     &env.deps,
		do:       func(method, path string) *httptest.ResponseRecorder { return env.do(method, "/apk/alpine"+path, true) },
		artifact: "/" + apkBashPath,
		body:     "pkg:/" + apkBashPath,
		metadata: "/" + apkIndexPath,
	}
}

func helmClassicDeliveryRig(t *testing.T) *deliveryRig {
	env := newHelmMirrorEnv(t, newHelmMirrorDeps(t), nil)
	chart := []byte("chart-archive-bytes")
	env.repo.set(func() {
		env.repo.index = helmIndexOf(helmIndexEntry("nginx", "1.2.0", "charts/nginx-1.2.0.tgz", helmDigest(chart)))
		env.repo.files["/stable/charts/nginx-1.2.0.tgz"] = chart
	})
	return &deliveryRig{
		deps:     &env.deps,
		do:       func(method, path string) *httptest.ResponseRecorder { return env.do(method, "up", path, nil) },
		rebuild:  func() { env.rebuild(env.reg) },
		artifact: helmChartPath("nginx", "1.2.0"),
		body:     string(chart),
		metadata: "/index.yaml",
	}
}

// ociDeliveryRig serves a mirror on its own hostname with a stubbed upstream
// adapter, as the OCI tests do.
func ociDeliveryRig(t *testing.T, reg registries.Registry, ecosystem, repository string) *deliveryRig {
	deps, _, _ := newOCITestDeps(t)
	const body = "layer-bytes-for-delivery-parity"
	stubOCIAdapterFactory(t, &fakeOCIAdapter{ecosystem: ecosystem, body: body})
	reg.UpstreamCredentialID = ""
	rig := &deliveryRig{
		deps:     &deps,
		artifact: "/v2/" + repository + "/blobs/" + ociDigestOf(body),
		body:     body,
		metadata: "/v2/" + repository + "/tags/list",
	}
	rig.do = func(method, path string) *httptest.ResponseRecorder {
		req := ociGetReq(path)
		req.Method = method
		return serveOCIHost(*rig.deps, reg, req)
	}
	return rig
}

func dockerDeliveryRig(t *testing.T) *deliveryRig {
	return ociDeliveryRig(t, ociMirrorRegistry(), "docker", "library/alpine")
}

func helmOCIDeliveryRig(t *testing.T) *deliveryRig {
	return ociDeliveryRig(t, helmOCIMirror(), "helm", "bitnamicharts/nginx")
}

// deliveryFixture is a rig on a presigning store, with the delivery and fetch
// modes it runs under set through the tenant's settings.
type deliveryFixture struct {
	t     *testing.T
	rig   *deliveryRig
	store *storagetest.PresignStore
	usage *fakeOCIUsageStore
}

func newDeliveryFixture(t *testing.T, row deliveryRow) *deliveryFixture {
	t.Helper()
	rig := row.build(t)
	store := storagetest.NewPresignStore()
	rig.deps.Gateway.Buckets = storagetest.Shared{Store: store}
	usage, ok := rig.deps.Usage.(*fakeOCIUsageStore)
	if !ok {
		t.Fatalf("deps.Usage is %T, want *fakeOCIUsageStore", rig.deps.Usage)
	}
	return &deliveryFixture{t: t, rig: rig, store: store, usage: usage}
}

// configure sets the tenant's delivery_mode and fetch_mode ("" leaves the
// fetch mode unset) and the smallest object that redirects.
func (f *deliveryFixture) configure(deliveryMode, fetchMode string, minBytes int64) {
	settings := map[string]any{registries.SettingDeliveryMode: deliveryMode}
	if fetchMode != "" {
		settings["fetch_mode"] = fetchMode
	}
	f.rig.deps.Gateway.Settings = fakeSettingsResolver{settings: settings}
	f.rig.deps.RedirectMinBytes = minBytes
	if f.rig.rebuild != nil {
		f.rig.rebuild()
	}
}

func (f *deliveryFixture) resetUsage() { *f.usage = fakeOCIUsageStore{} }

// prime caches the artifact by fetching it in proxy mode, then clears what
// that fetch recorded.
func (f *deliveryFixture) prime() {
	f.t.Helper()
	f.configure(registries.DeliveryProxy, "", 0)
	for _, p := range f.rig.prime {
		if rec := f.rig.do(http.MethodGet, p); rec.Code != http.StatusOK {
			f.t.Fatalf("prime GET %s = %d, body %q", p, rec.Code, rec.Body.String())
		}
	}
	rec := f.rig.do(http.MethodGet, f.rig.artifact)
	if rec.Code != http.StatusOK || rec.Body.String() != f.rig.body {
		f.t.Fatalf("prime GET %s = %d, body %q, want 200 with %q", f.rig.artifact, rec.Code, rec.Body.String(), f.rig.body)
	}
	f.resetUsage()
	f.noPresigns("while priming the cache")
}

func (f *deliveryFixture) noPresigns(when string) {
	f.t.Helper()
	if calls := f.store.Presigns(); len(calls) != 0 {
		f.t.Fatalf("%d URLs presigned %s: %v", len(calls), when, calls)
	}
}

// objectKey is the storage key the artifact's bytes were cached under, found
// by looking at the store, not by asking the code under test.
func (f *deliveryFixture) objectKey() string {
	f.t.Helper()
	ctx := context.Background()
	var found []string
	for _, c := range "0123456789abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ_-./" {
		page, err := f.store.ListPrefix(ctx, string(c), "", 1000)
		if err != nil {
			f.t.Fatalf("list %q: %v", string(c), err)
		}
		for _, o := range page.Objects {
			rc, err := f.store.Get(ctx, o.Key)
			if err != nil {
				f.t.Fatalf("get %s: %v", o.Key, err)
			}
			b, _ := io.ReadAll(rc)
			_ = rc.Close()
			if string(b) == f.rig.body {
				found = append(found, o.Key)
			}
		}
	}
	if len(found) != 1 {
		f.t.Fatalf("the artifact's bytes are stored under %d keys %v, want 1", len(found), found)
	}
	return found[0]
}

func (f *deliveryFixture) expectRedirect(rec *httptest.ResponseRecorder, key string, hit bool) {
	f.t.Helper()
	if rec.Code != http.StatusTemporaryRedirect {
		f.t.Fatalf("status = %d, want 307 (body %q)", rec.Code, rec.Body.String())
	}
	if got, want := rec.Header().Get("Location"), storagetest.URLFor(key); got != want {
		f.t.Fatalf("Location = %q, want %q", got, want)
	}
	if got := rec.Header().Get("Cache-Control"); got != "no-store" {
		f.t.Fatalf("Cache-Control = %q, want no-store", got)
	}
	if rec.Body.Len() != 0 {
		f.t.Fatalf("a redirect carried a %d byte body", rec.Body.Len())
	}
	if calls := f.store.Presigns(); len(calls) != 1 || calls[0].Key != key {
		f.t.Fatalf("presigns = %v, want exactly one for %s", calls, key)
	}
	f.expectUsage(true, hit)
}

func (f *deliveryFixture) expectStream(rec *httptest.ResponseRecorder, hit bool) {
	f.t.Helper()
	if rec.Code != http.StatusOK || rec.Body.String() != f.rig.body {
		f.t.Fatalf("status = %d, body %q, want 200 with %q", rec.Code, rec.Body.String(), f.rig.body)
	}
	if loc := rec.Header().Get("Location"); loc != "" {
		f.t.Fatalf("a streamed answer carries Location %q", loc)
	}
	f.noPresigns("for a streamed answer")
	f.expectUsage(false, hit)
}

// expectUsage checks the one usage record the request made: the object's real
// size, metered as redirected or as served.
func (f *deliveryFixture) expectUsage(redirected, hit bool) {
	f.t.Helper()
	u := f.usage
	if len(u.calls) != 1 {
		f.t.Fatalf("usage records = %v, want exactly one", u.calls)
	}
	if u.redirected[0] != redirected {
		f.t.Fatalf("usage redirected = %v, want %v", u.redirected[0], redirected)
	}
	if u.hits[0] != hit {
		f.t.Fatalf("usage hit = %v, want %v", u.hits[0], hit)
	}
	if want := int64(len(f.rig.body)); u.sizes[0] != want {
		f.t.Fatalf("usage size = %d, want %d", u.sizes[0], want)
	}
}

// Every mirror ecosystem answers an artifact request the same way: a 307 to
// the stored object in redirect mode, the bytes in proxy mode, never a
// redirect for metadata, HEAD, a small object, a proxy-only ecosystem or a
// governance refusal.
func TestDeliveryParity(t *testing.T) {
	rows := deliveryRows()
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			run := func(name string, fn func(t *testing.T, f *deliveryFixture)) {
				t.Run(name, func(t *testing.T) {
					if reason := row.skip[name]; reason != "" {
						t.Skip(reason)
					}
					fn(t, newDeliveryFixture(t, row))
				})
			}

			run("redirect_mode", func(t *testing.T, f *deliveryFixture) {
				f.prime()
				key := f.objectKey()
				// An object exactly the minimum size still redirects.
				f.configure(registries.DeliveryRedirect, "", int64(len(f.rig.body)))
				rec := f.rig.do(http.MethodGet, f.rig.artifact)
				if row.proxyOnly {
					f.expectStream(rec, true)
					return
				}
				f.expectRedirect(rec, key, true)
			})

			run("redirect_without_public_endpoint_streams", func(t *testing.T, f *deliveryFixture) {
				f.rig.deps.Gateway.Buckets = storagetest.Shared{Store: noPublicEndpointStore{f.store}}
				f.prime()
				f.configure(registries.DeliveryRedirect, "", 1)
				f.expectStream(f.rig.do(http.MethodGet, f.rig.artifact), true)
			})

			run("proxy_mode", func(t *testing.T, f *deliveryFixture) {
				f.prime()
				f.configure(registries.DeliveryProxy, "", 1)
				f.expectStream(f.rig.do(http.MethodGet, f.rig.artifact), true)
			})

			run("small_object_streams", func(t *testing.T, f *deliveryFixture) {
				f.prime()
				f.configure(registries.DeliveryRedirect, "", int64(len(f.rig.body))+1)
				f.expectStream(f.rig.do(http.MethodGet, f.rig.artifact), true)
			})

			run("metadata_and_head_never_redirect", func(t *testing.T, f *deliveryFixture) {
				f.prime()
				for _, mode := range []string{registries.DeliveryProxy, registries.DeliveryRedirect} {
					f.configure(mode, "", 1)
					if f.rig.metadata != "" {
						rec := f.rig.do(http.MethodGet, f.rig.metadata)
						if rec.Code != http.StatusOK || rec.Header().Get("Location") != "" || rec.Body.Len() == 0 {
							t.Fatalf("%s mode: GET %s = %d, Location %q, %d byte body, want a streamed 200",
								mode, f.rig.metadata, rec.Code, rec.Header().Get("Location"), rec.Body.Len())
						}
					}
					rec := f.rig.do(http.MethodHead, f.rig.artifact)
					// Some ecosystems answer HEAD with a 404 or 405; whatever the
					// status, it is no redirect, and a success carries no body.
					if rec.Code == http.StatusTemporaryRedirect || rec.Header().Get("Location") != "" || (rec.Code == http.StatusOK && rec.Body.Len() != 0) {
						t.Fatalf("%s mode: HEAD = %d, Location %q, %d byte body, want no redirect and no body on success",
							mode, rec.Code, rec.Header().Get("Location"), rec.Body.Len())
					}
				}
				f.noPresigns("for metadata and HEAD")
			})

			run("blocked_artifact_is_refused_in_both_modes", func(t *testing.T, f *deliveryFixture) {
				f.prime()
				f.rig.deps.Gateway.Blocklist = &fakeBlocklistChecker{verdict: policy.Verdict{Decision: policy.Block, Reasons: []string{"flagged"}}}
				var statuses []int
				for _, mode := range []string{registries.DeliveryProxy, registries.DeliveryRedirect} {
					f.configure(mode, "", 1)
					rec := f.rig.do(http.MethodGet, f.rig.artifact)
					if rec.Code != http.StatusUnavailableForLegalReasons {
						t.Fatalf("%s mode: status = %d, want 451 (body %q)", mode, rec.Code, rec.Body.String())
					}
					if loc := rec.Header().Get("Location"); loc != "" {
						t.Fatalf("%s mode: a blocked artifact was redirected to %q", mode, loc)
					}
					statuses = append(statuses, rec.Code)
				}
				if statuses[0] != statuses[1] {
					t.Fatalf("status differs by mode: proxy %d, redirect %d", statuses[0], statuses[1])
				}
				f.noPresigns("for a blocked artifact")
			})

			run("cache_first_miss_redirects_after_populate", func(t *testing.T, f *deliveryFixture) {
				f.configure(registries.DeliveryRedirect, "cache_first", 1)
				for _, p := range f.rig.prime {
					if rec := f.rig.do(http.MethodGet, p); rec.Code != http.StatusOK {
						t.Fatalf("GET %s = %d", p, rec.Code)
					}
				}
				f.resetUsage()
				rec := f.rig.do(http.MethodGet, f.rig.artifact)
				if row.proxyOnly {
					f.expectStream(rec, false)
					return
				}
				f.expectRedirect(rec, f.objectKey(), false)
			})

			// The retired direct is filled like cache_first, so it redirects too.
			run("stored_direct_miss_redirects_after_populate", func(t *testing.T, f *deliveryFixture) {
				f.configure(registries.DeliveryRedirect, "direct", 1)
				for _, p := range f.rig.prime {
					if rec := f.rig.do(http.MethodGet, p); rec.Code != http.StatusOK {
						t.Fatalf("GET %s = %d", p, rec.Code)
					}
				}
				f.resetUsage()
				rec := f.rig.do(http.MethodGet, f.rig.artifact)
				if row.proxyOnly {
					f.expectStream(rec, false)
					return
				}
				f.expectRedirect(rec, f.objectKey(), false)
			})
		})
	}

	have := map[string]bool{}
	for _, row := range rows {
		have[string(row.ecosystem)] = true
	}
	for _, eco := range ecosystem.Names() {
		if !have[eco] {
			t.Errorf("ecosystem %q has no row in the delivery parity table", eco)
		}
	}
}
