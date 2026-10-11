package rubygemshosted_test

import (
	"bytes"
	"context"
	"crypto/md5" //nolint:gosec // the compact index's own checksum
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/rubygemspackage"
	"github.com/kurra-dev/kurra/internal/storage"
)

func TestPush_ThenInfoVersionsNamesAndGemFile(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		gem := fixture(t)
		sum := sha256.Sum256(gem)

		rec := push(router, hostedURL, gem)
		requireStatus(t, rec, http.StatusOK)
		if got := rec.Body.String(); got != "Successfully registered gem: kurra-test (1.0.0)" {
			t.Fatalf("push body = %q", got)
		}

		rec = get(router, hostedURL+"/info/kurra-test")
		requireStatus(t, rec, http.StatusOK)
		wantInfo := "---\n1.0.0 rake:>= 12.0&< 14|checksum:" + hex.EncodeToString(sum[:]) + ",ruby:>= 2.7,created_at:"
		if !strings.HasPrefix(rec.Body.String(), wantInfo) || !strings.HasSuffix(rec.Body.String(), "Z\n") {
			t.Fatalf("info = %q, want it to start with %q and end with a timestamp", rec.Body.String(), wantInfo)
		}
		wantInfo = rec.Body.String()

		rec = get(router, hostedURL+"/versions")
		requireStatus(t, rec, http.StatusOK)
		infoSum := md5.Sum([]byte(wantInfo)) //nolint:gosec // see the import
		versions := rec.Body.String()
		if !strings.HasPrefix(versions, "created_at: ") || !strings.Contains(versions, "\n---\n") {
			t.Fatalf("versions has no header: %q", versions)
		}
		if want := "kurra-test 1.0.0 " + hex.EncodeToString(infoSum[:]) + "\n"; !strings.HasSuffix(versions, "\n---\n"+want) {
			t.Fatalf("versions = %q, want it to end with %q", versions, "---\n"+want)
		}
		if strings.Contains(versions, "rake") {
			t.Errorf("a hosted registry's versions must not carry mirror gems: %q", versions)
		}

		rec = get(router, hostedURL+"/names")
		requireStatus(t, rec, http.StatusOK)
		if rec.Body.String() != "---\nkurra-test\n" {
			t.Fatalf("names = %q", rec.Body.String())
		}

		rec = get(router, hostedURL+"/gems/kurra-test-1.0.0.gem")
		requireStatus(t, rec, http.StatusOK)
		if !bytes.Equal(rec.Body.Bytes(), gem) {
			t.Fatalf("gem GET returned %d bytes, want the pushed %d", rec.Body.Len(), len(gem))
		}
		if got := rec.Header().Get("Content-Length"); got != "4096" && got == "" {
			t.Errorf("Content-Length missing")
		}
	})
}

func TestCompactIndex_ETagAndRange(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		mustPush(t, router, fixture(t))

		for _, path := range []string{"/versions", "/names", "/info/kurra-test"} {
			rec := get(router, hostedURL+path)
			requireStatus(t, rec, http.StatusOK)
			sum := md5.Sum(rec.Body.Bytes()) //nolint:gosec // see the import
			etag := `"` + hex.EncodeToString(sum[:]) + `"`
			if got := rec.Header().Get("ETag"); got != etag {
				t.Fatalf("%s ETag = %q, want the md5 of the body %q", path, got, etag)
			}

			req := httptest.NewRequest(http.MethodGet, hostedURL+path, nil)
			req.Header.Set("Authorization", "kurra_test")
			req.Header.Set("If-None-Match", etag)
			cond := httptest.NewRecorder()
			router.ServeHTTP(cond, req)
			if cond.Code != http.StatusNotModified {
				t.Errorf("%s conditional GET: status = %d, want 304", path, cond.Code)
			}

			// A range request gets the tail, with the validators of the whole
			// document.
			req = httptest.NewRequest(http.MethodGet, hostedURL+path, nil)
			req.Header.Set("Authorization", "kurra_test")
			req.Header.Set("Range", "bytes=4-")
			ranged := httptest.NewRecorder()
			router.ServeHTTP(ranged, req)
			if ranged.Code != http.StatusPartialContent || ranged.Body.String() != rec.Body.String()[4:] || ranged.Header().Get("ETag") != etag {
				t.Errorf("%s ranged GET: status = %d, ETag = %q, want 206 with the tail and the whole document's ETag", path, ranged.Code, ranged.Header().Get("ETag"))
			}
		}

		// The ETag changes when the content does.
		before := get(router, hostedURL+"/info/kurra-test").Header().Get("ETag")
		form := url.Values{"gem_name": {"kurra-test"}, "version": {"1.0.0"}}
		requireStatus(t, request(router, http.MethodDelete, hostedURL+"/api/v1/gems/yank", tokenAdmin, nil, form), http.StatusOK)
		if after := get(router, hostedURL+"/info/kurra-test").Header().Get("ETag"); after == before {
			t.Errorf("info ETag did not change after a yank")
		}
	})
}

func TestBundlerBasicAuthIsAccepted(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		mustPush(t, router, fixture(t))
		rec := requestBasic(router, hostedURL+"/info/kurra-test", "kurra_test")
		requireStatus(t, rec, http.StatusOK)
		if rec := requestBasic(router, hostedURL+"/info/kurra-test", "wrong"); rec.Code != http.StatusUnauthorized {
			t.Errorf("a wrong token: status = %d, want 401", rec.Code)
		}
	})
}

func TestYank_HidesVersionEverywhere(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		mustPush(t, router, fixture(t))

		form := url.Values{"gem_name": {"kurra-test"}, "version": {"1.0.0"}}
		rec := request(router, http.MethodDelete, hostedURL+"/api/v1/gems/yank", tokenAdmin, nil, form)
		requireStatus(t, rec, http.StatusOK)
		if got := rec.Body.String(); got != "Successfully yanked gem: kurra-test (1.0.0)" {
			t.Errorf("yank body = %q", got)
		}

		if body := get(router, hostedURL+"/info/kurra-test").Body.String(); body != "---\n" {
			t.Errorf("yanked version should be absent from info: %q", body)
		}
		if body := get(router, hostedURL+"/versions").Body.String(); !strings.Contains(body, "kurra-test -1.0.0 ") {
			t.Errorf("yanked version should carry a - prefix in versions: %q", body)
		}
		if rec := get(router, hostedURL+"/gems/kurra-test-1.0.0.gem"); rec.Code != http.StatusNotFound {
			t.Errorf("yanked gem download: status = %d, want 404", rec.Code)
		}

		// RubyGems has no unyank: the route does not exist and the version
		// stays gone, and it can never be pushed again.
		requireStatus(t, request(router, http.MethodPut, hostedURL+"/api/v1/gems/unyank", "kurra_test", nil, form), http.StatusNotFound)
		if rec := get(router, hostedURL+"/gems/kurra-test-1.0.0.gem"); rec.Code != http.StatusNotFound {
			t.Errorf("gem download after an unyank attempt: status = %d, want 404", rec.Code)
		}
		requireStatus(t, push(router, hostedURL, fixture(t)), http.StatusConflict)
		// A second yank is refused the way rubygems.org refuses it.
		rec = request(router, http.MethodDelete, hostedURL+"/api/v1/gems/yank", tokenAdmin, nil, form)
		requireStatus(t, rec, http.StatusUnprocessableEntity)
		if !strings.Contains(rec.Body.String(), "already been yanked") {
			t.Errorf("second yank body = %q", rec.Body.String())
		}

		// A yank of a version that is not there, and a request without its
		// parameters.
		missing := url.Values{"gem_name": {"kurra-test"}, "version": {"9.9.9"}}
		requireStatus(t, request(router, http.MethodDelete, hostedURL+"/api/v1/gems/yank", tokenAdmin, nil, missing), http.StatusNotFound)
		requireStatus(t, request(router, http.MethodDelete, hostedURL+"/api/v1/gems/yank", tokenAdmin, nil, url.Values{"gem_name": {"kurra-test"}}), http.StatusBadRequest)
	})
}

func TestPush_DuplicateIsRefusedInAnySpelling(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		first := buildGem(t, gemOpts{version: "1.0.0", payload: "first"})
		mustPush(t, router, first)

		for name, gem := range map[string][]byte{
			"the same file":       first,
			"different bytes":     buildGem(t, gemOpts{version: "1.0.0", payload: "second"}),
			"a trailing zero":     buildGem(t, gemOpts{version: "1.0", payload: "third"}),
			"another letter case": buildGem(t, gemOpts{version: "1.0.0", payload: "fourth", name: "Kurra-Test"}),
		} {
			rec := push(router, hostedURL, gem)
			requireStatus(t, rec, http.StatusConflict)
			if name != "another letter case" && !strings.Contains(rec.Body.String(), "Repushing of gem versions is not allowed.") {
				t.Errorf("%s: body = %q, want the message gem prints", name, rec.Body.String())
			}
		}
		rec := get(router, hostedURL+"/gems/kurra-test-1.0.0.gem")
		requireStatus(t, rec, http.StatusOK)
		if !bytes.Equal(rec.Body.Bytes(), first) {
			t.Fatalf("a refused push disturbed the published gem")
		}
	})
}

func TestPush_PlatformsAreSeparateVersions(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		mustPush(t, router, buildGem(t, gemOpts{version: "1.0.0", payload: "ruby"}))
		mustPush(t, router, buildGem(t, gemOpts{version: "1.0.0", platform: "x86_64-linux", payload: "linux"}))
		mustPush(t, router, buildGem(t, gemOpts{version: "1.0.0", platform: "java", payload: "java"}))
		requireStatus(t, push(router, hostedURL, buildGem(t, gemOpts{version: "1.0.0", platform: "java", payload: "again"})), http.StatusConflict)

		info := get(router, hostedURL+"/info/kurra-test").Body.String()
		for _, token := range []string{"\n1.0.0 ", "\n1.0.0-x86_64-linux ", "\n1.0.0-java "} {
			if !strings.Contains(info, token) {
				t.Errorf("info %q lacks the line %q", info, token)
			}
		}
		for file, payload := range map[string]string{
			"kurra-test-1.0.0.gem":              "ruby",
			"kurra-test-1.0.0-x86_64-linux.gem": "linux",
			"kurra-test-1.0.0-java.gem":         "java",
		} {
			rec := get(router, hostedURL+"/gems/"+file)
			requireStatus(t, rec, http.StatusOK)
			if !bytes.Contains(rec.Body.Bytes(), gzipBytes(t, []byte(payload))) {
				t.Errorf("%s did not serve the %s gem", file, payload)
			}
		}

		// Yanking one platform leaves the others.
		form := url.Values{"gem_name": {"kurra-test"}, "version": {"1.0.0"}, "platform": {"java"}}
		requireStatus(t, request(router, http.MethodDelete, hostedURL+"/api/v1/gems/yank", tokenAdmin, nil, form), http.StatusOK)
		if rec := get(router, hostedURL+"/gems/kurra-test-1.0.0-java.gem"); rec.Code != http.StatusNotFound {
			t.Errorf("yanked platform gem: status = %d, want 404", rec.Code)
		}
		if rec := get(router, hostedURL+"/gems/kurra-test-1.0.0.gem"); rec.Code != http.StatusOK {
			t.Errorf("the ruby platform gem was yanked too: status = %d", rec.Code)
		}
		if body := get(router, hostedURL+"/versions").Body.String(); !strings.Contains(body, "kurra-test 1.0.0,1.0.0-x86_64-linux,-1.0.0-java ") {
			t.Errorf("versions = %q", body)
		}
	})
}

func TestPush_ReadsMetadataIncludingDependencies(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		gem := buildGem(t, gemOpts{
			name: "deps.gem_1", version: "2.10", rubyReq: "3.1",
			deps: [][2]string{{"rake", "12.0"}, {"rack", "2.10"}}, dev: "rspec",
		})
		mustPush(t, router, gem)
		info := get(router, hostedURL+"/info/deps.gem_1").Body.String()
		if !strings.HasPrefix(info, "---\n2.10 rake:>= 12.0,rack:>= 2.10|checksum:") || !strings.Contains(info, ",ruby:>= 3.1,created_at:") {
			t.Fatalf("info = %q", info)
		}
		if strings.Contains(info, "rspec") {
			t.Errorf("a development dependency reached the index: %q", info)
		}
		requireStatus(t, get(router, hostedURL+"/gems/deps.gem_1-2.10.gem"), http.StatusOK)
	})
}

func TestPush_UnlicensedForbidden(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		e.ent.licensed.Store(false)
		rec := push(e.router(), hostedURL, fixture(t))
		requireStatus(t, rec, http.StatusForbidden)
		if !strings.Contains(rec.Body.String(), "not licensed") {
			t.Errorf("body = %q, want it to name the license", rec.Body.String())
		}
	})
}

// An organization whose license lapses after pushing can no longer push, but
// keeps serving what it published and can still yank it.
func TestLapsedLicense_PushRefusedReadsAndYankStillWork(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		gem := fixture(t)
		mustPush(t, router, gem)
		e.ent.licensed.Store(false)

		rec := push(router, hostedURL, buildGem(t, gemOpts{version: "2.0.0"}))
		if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "not licensed") {
			t.Fatalf("push after lapse: status = %d, body = %q, want 403 naming the license", rec.Code, rec.Body.String())
		}
		if rec := get(router, hostedURL+"/info/kurra-test"); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "1.0.0 ") {
			t.Errorf("info after lapse: status = %d, body = %q", rec.Code, rec.Body.String())
		}
		if rec := get(router, hostedURL+"/versions"); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "kurra-test 1.0.0 ") {
			t.Errorf("versions after lapse: status = %d, body = %q", rec.Code, rec.Body.String())
		}
		if rec := get(router, hostedURL+"/gems/kurra-test-1.0.0.gem"); rec.Code != http.StatusOK || !bytes.Equal(rec.Body.Bytes(), gem) {
			t.Errorf("gem download after lapse: status = %d", rec.Code)
		}
		form := url.Values{"gem_name": {"kurra-test"}, "version": {"1.0.0"}}
		requireStatus(t, request(router, http.MethodDelete, hostedURL+"/api/v1/gems/yank", tokenAdmin, nil, form), http.StatusOK)
		if rec := get(router, hostedURL+"/gems/kurra-test-1.0.0.gem"); rec.Code != http.StatusNotFound {
			t.Errorf("yanked gem after lapse: status = %d, want 404", rec.Code)
		}
	})
}

// A hosted miss, or a removed or yanked gem, is a 404 and never reaches
// rubygems.org, even for a name the mirror serves.
func TestHosted_NoFallThroughToTheMirror(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		before := e.upstreamHits.Load()

		requireStatus(t, get(router, hostedURL+"/info/rake"), http.StatusNotFound)
		requireStatus(t, get(router, hostedURL+"/gems/rake-13.0.0.gem"), http.StatusNotFound)
		if body := get(router, hostedURL+"/versions").Body.String(); strings.Contains(body, "rake") {
			t.Errorf("versions of an empty hosted registry: %q", body)
		}
		if body := get(router, hostedURL+"/names").Body.String(); body != "---\n" {
			t.Errorf("names of an empty hosted registry: %q", body)
		}
		// A gem that was pushed and then removed from service.
		mustPush(t, router, buildGem(t, gemOpts{name: "rake", version: "13.0.0"}))
		form := url.Values{"gem_name": {"rake"}, "version": {"13.0.0"}}
		requireStatus(t, request(router, http.MethodDelete, hostedURL+"/api/v1/gems/yank", tokenAdmin, nil, form), http.StatusOK)
		requireStatus(t, get(router, hostedURL+"/gems/rake-13.0.0.gem"), http.StatusNotFound)
		requireStatus(t, get(router, hostedURL+"/info/rake-no-such"), http.StatusNotFound)

		if n := e.upstreamHits.Load() - before; n != 0 {
			t.Fatalf("%d requests reached the upstream, want none", n)
		}
	})
}

func TestResolution(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		mustPush(t, router, fixture(t))

		// An unknown slug, the old unprefixed routes and the registry root.
		for _, path := range []string{"/rubygems/nope/versions", "/rubygems/nope/info/kurra-test", "/rubygems/versions", "/rubygems/info/kurra-test", "/rubygems/gems/kurra-test-1.0.0.gem"} {
			if rec := get(router, path); rec.Code != http.StatusNotFound {
				t.Errorf("GET %s: status = %d, want 404", path, rec.Code)
			}
		}
		if rec := push(router, "/rubygems/nope", fixture(t)); rec.Code != http.StatusNotFound {
			t.Errorf("push to an unknown registry: status = %d, want 404", rec.Code)
		}
		if rec := push(router, "/rubygems", fixture(t)); rec.Code != http.StatusNotFound {
			t.Errorf("push to the unprefixed route: status = %d, want 404", rec.Code)
		}

		// Another tenant sees none of this tenant's registries by slug.
		other := request(router, http.MethodGet, hostedURL+"/info/kurra-test", tokenOther, nil, nil)
		requireStatus(t, other, http.StatusNotFound)
		if rec := request(router, http.MethodGet, hostedURL+"/versions", "", nil, nil); rec.Code != http.StatusUnauthorized {
			t.Errorf("no token: status = %d, want 401", rec.Code)
		}

		// A removed registry is a 404.
		e.removeRegistry()
		requireStatus(t, get(router, hostedURL+"/info/kurra-test"), http.StatusNotFound)
		requireStatus(t, push(router, hostedURL, buildGem(t, gemOpts{version: "3.0.0"})), http.StatusNotFound)
	})
}

func TestPermissions(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		mustPush(t, router, fixture(t))

		// A reader token reads but cannot push, yank or un-yank.
		requireStatus(t, request(router, http.MethodGet, hostedURL+"/info/kurra-test", tokenReader, nil, nil), http.StatusOK)
		requireStatus(t, request(router, http.MethodPost, hostedURL+"/api/v1/gems", tokenReader, buildGem(t, gemOpts{version: "2.0.0"}), nil), http.StatusForbidden)
		form := url.Values{"gem_name": {"kurra-test"}, "version": {"1.0.0"}}
		requireStatus(t, request(router, http.MethodDelete, hostedURL+"/api/v1/gems/yank", tokenReader, nil, form), http.StatusForbidden)
		requireStatus(t, request(router, http.MethodPost, hostedURL+"/api/v1/gems/kurra-test/owners", tokenReader, nil, url.Values{"email": {"a@example.com"}}), http.StatusForbidden)
	})
}

func TestMirrorTakesNoWrites(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		mirror := "/rubygems/" + mirrorSlug
		rec := push(router, mirror, fixture(t))
		requireStatus(t, rec, http.StatusMethodNotAllowed)
		if !strings.Contains(rec.Body.String(), "mirror") {
			t.Errorf("body = %q, want it to say the registry is a mirror", rec.Body.String())
		}
		form := url.Values{"gem_name": {"kurra-test"}, "version": {"1.0.0"}}
		requireStatus(t, request(router, http.MethodDelete, mirror+"/api/v1/gems/yank", tokenAdmin, nil, form), http.StatusMethodNotAllowed)
		requireStatus(t, request(router, http.MethodPost, mirror+"/api/v1/gems/kurra-test/owners", "kurra_test", nil, form), http.StatusMethodNotAllowed)
		requireStatus(t, request(router, http.MethodPost, mirror+"/api/v1/api_key", "kurra_test", nil, nil), http.StatusMethodNotAllowed)
		// Without the permission the answer is 403, as for any registry.
		requireStatus(t, request(router, http.MethodPost, mirror+"/api/v1/gems", tokenReader, fixture(t), nil), http.StatusForbidden)
	})
}

func TestMirrorIsServedFromItsOwnPath(t *testing.T) {
	e := newEnv(t)
	router := e.router()
	rec := get(router, "/rubygems/"+mirrorSlug+"/versions")
	requireStatus(t, rec, http.StatusOK)
	if !strings.Contains(rec.Body.String(), "rake 13.0.0 abc") {
		t.Errorf("mirror versions = %q, want the upstream's", rec.Body.String())
	}
	if rec := get(router, "/rubygems/"+mirrorSlug+"/names"); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "rake") {
		t.Errorf("mirror names: status = %d, body = %q", rec.Code, rec.Body.String())
	}
	if rec := get(router, "/rubygems/"+mirrorSlug+"/info/rake"); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "13.0.0") {
		t.Errorf("mirror info: status = %d, body = %q", rec.Code, rec.Body.String())
	}
	if e.upstreamHits.Load() != 3 {
		t.Errorf("upstream hits = %d, want 3", e.upstreamHits.Load())
	}
	// Hosted gems never appear in a mirror, and mirror gems never in a hosted registry.
	mustPush(t, router, buildGem(t, gemOpts{name: "mine"}))
	if body := get(router, "/rubygems/"+mirrorSlug+"/versions").Body.String(); strings.Contains(body, "mine") {
		t.Errorf("a hosted gem leaked into the mirror's versions: %q", body)
	}
}

func TestLegacyIndexesAreNotServed(t *testing.T) {
	e := newEnv(t)
	router := e.router()
	for _, path := range []string{"/specs.4.8.gz", "/latest_specs.4.8.gz", "/prerelease_specs.4.8.gz", "/quick/Marshal.4.8/kurra-test-1.0.0.gemspec.rz", "/api/v1/dependencies?gems=kurra-test", "/api/v1/dependencies.json?gems=kurra-test"} {
		rec := get(router, hostedURL+path)
		requireStatus(t, rec, http.StatusNotFound)
		if !strings.Contains(rec.Body.String(), "Bundler") {
			t.Errorf("%s: body = %q, want the Bundler-only explanation", path, rec.Body.String())
		}
	}
	before := e.upstreamHits.Load()
	requireStatus(t, get(router, "/rubygems/"+mirrorSlug+"/specs.4.8.gz"), http.StatusNotFound)
	if e.upstreamHits.Load() != before {
		t.Errorf("a legacy request reached the upstream")
	}
}

// The same gem in two hosted registries is two independent gems.
func TestRegistriesAreIndependent(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		second := "/rubygems/" + otherSlug
		mustPush(t, router, buildGem(t, gemOpts{payload: "main"}))
		requireStatus(t, get(router, second+"/info/kurra-test"), http.StatusNotFound)
		requireStatus(t, push(router, second, buildGem(t, gemOpts{payload: "second"})), http.StatusOK)

		a := get(router, hostedURL+"/gems/kurra-test-1.0.0.gem")
		b := get(router, second+"/gems/kurra-test-1.0.0.gem")
		requireStatus(t, a, http.StatusOK)
		requireStatus(t, b, http.StatusOK)
		if bytes.Equal(a.Body.Bytes(), b.Body.Bytes()) {
			t.Fatalf("two registries served the same gem")
		}

		// Yanking in one leaves the other.
		form := url.Values{"gem_name": {"kurra-test"}, "version": {"1.0.0"}}
		requireStatus(t, request(router, http.MethodDelete, second+"/api/v1/gems/yank", tokenAdmin, nil, form), http.StatusOK)
		requireStatus(t, get(router, hostedURL+"/gems/kurra-test-1.0.0.gem"), http.StatusOK)
		requireStatus(t, get(router, second+"/gems/kurra-test-1.0.0.gem"), http.StatusNotFound)
	})
}

// A version removed earlier is never pushed again.
func TestPush_RemovedVersionIsRefused(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		e.tombstone("kurra-test", "1.0.0", "ruby")
		router := e.router()
		rec := push(router, hostedURL, buildGem(t, gemOpts{version: "1.0.0"}))
		requireStatus(t, rec, http.StatusConflict)
		if !strings.Contains(rec.Body.String(), "removed") {
			t.Errorf("body = %q, want it to say the version was removed", rec.Body.String())
		}
		// Another spelling of the same version, and another version, are different.
		requireStatus(t, push(router, hostedURL, buildGem(t, gemOpts{version: "1.0"})), http.StatusConflict)
		requireStatus(t, push(router, hostedURL, buildGem(t, gemOpts{version: "1.0.1"})), http.StatusOK)
		// The platform is part of the tombstone.
		requireStatus(t, push(router, hostedURL, buildGem(t, gemOpts{version: "1.0.0", platform: "java"})), http.StatusOK)
	})
}

// Pushed gems are stored under the registry's own prefix at a key derived from
// their content.
func TestPush_StorageLayoutIsContentAddressedUnderTheRegistryPrefix(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		gem := fixture(t)
		mustPush(t, router, gem)
		sum := sha256.Sum256(gem)
		key := rubygemspackage.BlobKey(e.hosted, hex.EncodeToString(sum[:]))
		if !strings.HasPrefix(key, e.hosted+"/") {
			t.Fatalf("blob key %q is not under the registry prefix", key)
		}
		page, err := e.blobs.ListPrefix(context.Background(), registries.StoragePrefix(e.hosted), "", 100)
		if err != nil {
			t.Fatal(err)
		}
		if len(page.Objects) != 1 || page.Objects[0].Key != key {
			t.Fatalf("objects under the registry prefix = %+v, want exactly %s", page.Objects, key)
		}
		if e.blobs.Len() != 1 {
			t.Fatalf("%d objects in the bucket, want 1: nothing may be stored outside the registry's prefix", e.blobs.Len())
		}
	})
}

// flakyStore wraps a store and fails or holds writes, and fails or loses
// reads, on demand.
type flakyStore struct {
	storage.Store
	failPut, failGet atomic.Bool
	puts             atomic.Int64
	// hold, when set, blocks every Put until it is closed; entered is told
	// (without blocking) when one starts.
	hold    chan struct{}
	entered chan struct{}
}

var errStorageDown = errors.New("storage is down")

func (f *flakyStore) Put(ctx context.Context, key string, r io.Reader) (int64, error) {
	f.puts.Add(1)
	if f.entered != nil {
		select {
		case f.entered <- struct{}{}:
		default:
		}
	}
	if f.hold != nil {
		<-f.hold
	}
	if f.failPut.Load() {
		return 0, errStorageDown
	}
	return f.Store.Put(ctx, key, r)
}

func (f *flakyStore) Get(ctx context.Context, key string) (io.ReadCloser, error) {
	if f.failGet.Load() {
		return nil, errStorageDown
	}
	return f.Store.Get(ctx, key)
}

type fixedBucket struct{ store storage.Store }

func (f fixedBucket) ResolveStore(context.Context, string) (storage.Store, bool, error) {
	return f.store, true, nil
}

func flaky(e *env) *flakyStore {
	f := &flakyStore{Store: e.blobs}
	e.gateway.Buckets = fixedBucket{f}
	return f
}

// A push whose storage write fails is a 502 that leaves nothing behind: the
// claim is released, so the same version pushes once storage recovers, and the
// name is not owned by the failed attempt.
func TestPush_FailedStorageWriteLeavesNoClaim(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		store := flaky(e)
		store.failPut.Store(true)
		router := e.router()
		gem := fixture(t)

		requireStatus(t, push(router, hostedURL, gem), http.StatusBadGateway)
		requireStatus(t, get(router, hostedURL+"/info/kurra-test"), http.StatusNotFound)
		requireStatus(t, get(router, hostedURL+"/gems/kurra-test-1.0.0.gem"), http.StatusNotFound)

		store.failPut.Store(false)
		mustPush(t, router, gem)
		requireStatus(t, get(router, hostedURL+"/gems/kurra-test-1.0.0.gem"), http.StatusOK)
	})
}

// A storage outage while serving is a 502, not a 404: it must not look like the
// gem was removed. A gem whose object is gone is a 404.
func TestDownload_StorageFailureIsNotAMiss(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		gem := fixture(t)
		mustPush(t, router, gem)

		store := flaky(e)
		store.failGet.Store(true)
		requireStatus(t, get(router, hostedURL+"/gems/kurra-test-1.0.0.gem"), http.StatusBadGateway)

		store.failGet.Store(false)
		requireStatus(t, get(router, hostedURL+"/gems/kurra-test-1.0.0.gem"), http.StatusOK)

		sum := sha256.Sum256(gem)
		if err := e.blobs.Delete(context.Background(), rubygemspackage.BlobKey(e.hosted, hex.EncodeToString(sum[:]))); err != nil {
			t.Fatal(err)
		}
		requireStatus(t, get(router, hostedURL+"/gems/kurra-test-1.0.0.gem"), http.StatusNotFound)
	})
}

// While one push holds the claim on a version, a second push of it is refused
// before it touches storage, with Retry-After; the first still succeeds.
func TestPush_PendingClaimRefusesConcurrentPush(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		store := flaky(e)
		store.hold = make(chan struct{})
		store.entered = make(chan struct{}, 1)
		router := e.router()

		var wg sync.WaitGroup
		var first *httptest.ResponseRecorder
		slow := buildGem(t, gemOpts{payload: "slow"})
		wg.Add(1)
		go func() {
			defer wg.Done()
			first = push(router, hostedURL, slow)
		}()
		select {
		case <-store.entered:
		case <-time.After(10 * time.Second):
			t.Fatal("the first push never reached storage")
		}

		puts := store.puts.Load()
		rec := push(router, hostedURL, buildGem(t, gemOpts{payload: "fast"}))
		requireStatus(t, rec, http.StatusConflict)
		if rec.Header().Get("Retry-After") == "" || !strings.Contains(rec.Body.String(), "in progress") {
			t.Errorf("pending refusal: Retry-After = %q, body = %q", rec.Header().Get("Retry-After"), rec.Body.String())
		}
		if store.puts.Load() != puts {
			t.Errorf("the refused push reached storage")
		}
		// The pending version is not served yet.
		requireStatus(t, get(router, hostedURL+"/info/kurra-test"), http.StatusNotFound)

		close(store.hold)
		wg.Wait()
		requireStatus(t, first, http.StatusOK)
		requireStatus(t, get(router, hostedURL+"/gems/kurra-test-1.0.0.gem"), http.StatusOK)
	})
}

// Purging a registry deletes its gem rows through the purge hook; a gem of
// another registry is untouched.
func TestPurgeHook_DeletesTheRegistrysGems(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		mustPush(t, router, fixture(t))
		mustPush(t, router, buildGem(t, gemOpts{name: "other-gem"}))
		second := "/rubygems/" + otherSlug
		requireStatus(t, push(router, second, buildGem(t, gemOpts{name: "kept"})), http.StatusOK)

		hook := rubygemspackage.NewPurgeHook(e.packages)
		reg, err := e.deps.RegistryResolver.ResolvePath(context.Background(), e.tenant, "rubygems", hostedSlug)
		if err != nil {
			t.Fatalf("resolve: %v", err)
		}
		if err := hook.PurgeRegistry(context.Background(), reg); err != nil {
			t.Fatalf("purge hook: %v", err)
		}
		if _, err := e.packages.GetByFilename(context.Background(), e.tenant, e.hosted, "kurra-test-1.0.0.gem"); err == nil {
			t.Errorf("the purged registry still has its gem")
		}
		if all, _ := e.packages.ListAllVersions(context.Background(), e.tenant, e.hosted); len(all) != 0 {
			t.Errorf("the purged registry still has %d versions", len(all))
		}
		requireStatus(t, get(router, second+"/info/kept"), http.StatusOK)
		// Idempotent.
		if err := hook.PurgeRegistry(context.Background(), reg); err != nil {
			t.Fatalf("second purge: %v", err)
		}
	})
}
