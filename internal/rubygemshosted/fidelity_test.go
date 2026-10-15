package rubygemshosted_test

import (
	"bytes"
	"crypto/md5" //nolint:gosec // the compact index's own checksum
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/rbac"
)

// do sends a request with the publisher token and extra headers.
func do(router http.Handler, method, path string, headers ...string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, nil)
	req.Header.Set("Authorization", "kurra_test")
	for i := 0; i+1 < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	return rec
}

func yank(router http.Handler, token, name, version string) *httptest.ResponseRecorder {
	form := url.Values{"gem_name": {name}, "version": {version}}
	return request(router, http.MethodDelete, hostedURL+"/api/v1/gems/yank", token, nil, form)
}

// Every compact-index document carries the quoted md5 of its whole body as the
// ETag and a Repr-Digest of the same bytes, which is what Bundler verifies a
// downloaded or appended file against.
func TestIndex_ValidatorsBelongToTheBody(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		mustPush(t, router, fixture(t))
		for _, path := range []string{"/versions", "/names", "/info/kurra-test"} {
			rec := get(router, hostedURL+path)
			requireStatus(t, rec, http.StatusOK)
			md5sum := md5.Sum(rec.Body.Bytes()) //nolint:gosec // see the import
			if got, want := rec.Header().Get("ETag"), `"`+hex.EncodeToString(md5sum[:])+`"`; got != want {
				t.Errorf("%s ETag = %q, want %q", path, got, want)
			}
			sha := sha256.Sum256(rec.Body.Bytes())
			if got, want := rec.Header().Get("Repr-Digest"), "sha-256=:"+base64.StdEncoding.EncodeToString(sha[:])+":"; got != want {
				t.Errorf("%s Repr-Digest = %q, want %q", path, got, want)
			}
			if got := rec.Header().Get("Accept-Ranges"); got != "bytes" {
				t.Errorf("%s Accept-Ranges = %q, want bytes", path, got)
			}
			if got := rec.Header().Get("Cache-Control"); got != "private, no-cache" {
				t.Errorf("%s Cache-Control = %q", path, got)
			}
		}
	})
}

// Bundler asks for the bytes it lacks with a Range starting one byte before
// the end of its copy, together with the ETag of that copy. The answer is the
// tail with the whole document's validators; a range past the end is a 416,
// which Bundler answers by fetching the whole document.
func TestIndex_RangeAndConditionalRequests(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		mustPush(t, router, fixture(t))
		for _, path := range []string{"/versions", "/names", "/info/kurra-test"} {
			full := get(router, hostedURL+path)
			body, etag := full.Body.String(), full.Header().Get("ETag")
			start := len(body) - 5

			rec := do(router, http.MethodGet, hostedURL+path, "Range", "bytes="+strconv.Itoa(start)+"-", "If-None-Match", `"stale"`)
			if rec.Code != http.StatusPartialContent || rec.Body.String() != body[start:] {
				t.Fatalf("%s tail: status = %d, body = %q, want 206 with %q", path, rec.Code, rec.Body.String(), body[start:])
			}
			if got := rec.Header().Get("Content-Range"); got != "bytes "+strconv.Itoa(start)+"-"+strconv.Itoa(len(body)-1)+"/"+strconv.Itoa(len(body)) {
				t.Errorf("%s Content-Range = %q", path, got)
			}
			if rec.Header().Get("ETag") != etag || rec.Header().Get("Repr-Digest") != full.Header().Get("Repr-Digest") {
				t.Errorf("%s: a partial response must carry the validators of the whole document", path)
			}

			if rec := do(router, http.MethodGet, hostedURL+path, "Range", "bytes="+strconv.Itoa(len(body)+10)+"-"); rec.Code != http.StatusRequestedRangeNotSatisfiable {
				t.Errorf("%s range past the end: status = %d, want 416", path, rec.Code)
			}
			if rec := do(router, http.MethodGet, hostedURL+path, "If-None-Match", etag, "Range", "bytes="+strconv.Itoa(start)+"-"); rec.Code != http.StatusNotModified {
				t.Errorf("%s current copy with a range: status = %d, want 304", path, rec.Code)
			}
			// If-Range with a stale validator gets the whole document.
			if rec := do(router, http.MethodGet, hostedURL+path, "Range", "bytes=2-", "If-Range", `"stale"`); rec.Code != http.StatusOK || rec.Body.String() != body {
				t.Errorf("%s If-Range with a stale ETag: status = %d, want the whole document", path, rec.Code)
			}
		}
	})
}

// gem install probes /versions with HEAD before choosing an index; every read
// route answers HEAD with the headers of the GET and no body.
func TestHead_IsAnsweredOnTheReadRoutes(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		gem := fixture(t)
		mustPush(t, router, gem)
		for _, path := range []string{"/versions", "/names", "/info/kurra-test", "/gems/kurra-test-1.0.0.gem"} {
			getRec := get(router, hostedURL+path)
			rec := do(router, http.MethodHead, hostedURL+path)
			requireStatus(t, rec, http.StatusOK)
			if rec.Body.Len() != 0 {
				t.Errorf("HEAD %s returned a body", path)
			}
			if rec.Header().Get("ETag") != getRec.Header().Get("ETag") || rec.Header().Get("ETag") == "" {
				t.Errorf("HEAD %s ETag = %q, want GET's %q", path, rec.Header().Get("ETag"), getRec.Header().Get("ETag"))
			}
			if got, want := rec.Header().Get("Content-Length"), strconv.Itoa(getRec.Body.Len()); got != want {
				t.Errorf("HEAD %s Content-Length = %q, want %s", path, got, want)
			}
		}
		for _, path := range []string{"/info/no-such-gem", "/gems/no-such-1.0.0.gem", "/quick/Marshal.4.8/kurra-test-1.0.0.gemspec.rz", "/specs.4.8.gz"} {
			if rec := do(router, http.MethodHead, hostedURL+path); rec.Code != http.StatusNotFound {
				t.Errorf("HEAD %s: status = %d, want 404", path, rec.Code)
			}
		}
		// Reads of a mirror answer HEAD too, but never to fill its cache.
		requireStatus(t, do(router, http.MethodHead, "/rubygems/"+mirrorSlug+"/versions"), http.StatusOK)
		before := e.upstreamHits.Load()
		requireStatus(t, do(router, http.MethodHead, "/rubygems/"+mirrorSlug+"/gems/rake-13.0.0.gem"), http.StatusMethodNotAllowed)
		if e.upstreamHits.Load() != before {
			t.Errorf("a HEAD of a mirror's gem reached the upstream")
		}
	})
}

// The index changes exactly when what it shows changes: a push and a yank
// change it; a refused push, a refused yank and a repeated read do not.
func TestIndex_ETagTracksContent(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		etags := func() [3]string {
			var out [3]string
			for i, p := range []string{"/versions", "/names", "/info/kurra-test"} {
				out[i] = get(router, hostedURL+p).Header().Get("ETag")
			}
			return out
		}
		mustPush(t, router, buildGem(t, gemOpts{version: "1.0.0"}))
		one := etags()
		if etags() != one {
			t.Fatalf("a repeated read changed the ETags")
		}

		requireStatus(t, push(router, hostedURL, buildGem(t, gemOpts{version: "1.0.0", payload: "other"})), http.StatusConflict)
		requireStatus(t, yank(router, tokenAdmin, "kurra-test", "9.9.9"), http.StatusNotFound)
		requireStatus(t, yank(router, tokenReader, "kurra-test", "1.0.0"), http.StatusForbidden)
		if etags() != one {
			t.Fatalf("a refused write changed the ETags")
		}

		mustPush(t, router, buildGem(t, gemOpts{version: "1.1.0"}))
		two := etags()
		if two[0] == one[0] || two[2] == one[2] || two[1] != one[1] {
			t.Fatalf("after a push versions and info must change and names must not: %v -> %v", one, two)
		}
		requireStatus(t, yank(router, tokenAdmin, "kurra-test", "1.1.0"), http.StatusOK)
		three := etags()
		if three[0] == two[0] || three[2] == two[2] {
			t.Fatalf("a yank did not change versions and info: %v -> %v", two, three)
		}
		if requireYank := yank(router, tokenAdmin, "kurra-test", "1.1.0"); requireYank.Code != http.StatusUnprocessableEntity || etags() != three {
			t.Fatalf("a repeated yank: status = %d, or the ETags changed", requireYank.Code)
		}
	})
}

var createdAtField = regexp.MustCompile(`,created_at:(\d{4}-\d\d-\d\dT\d\d:\d\d:\d\dZ)\n`)

// Each info line says when its version was published, which Bundler's cooldown
// reads to hold back versions that are too new.
func TestInfo_CarriesCreatedAt(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		before := time.Now().UTC().Add(-2 * time.Second)
		mustPush(t, router, buildGem(t, gemOpts{version: "1.0.0"}))
		m := createdAtField.FindStringSubmatch(get(router, hostedURL+"/info/kurra-test").Body.String())
		if m == nil {
			t.Fatalf("info has no created_at: %q", get(router, hostedURL+"/info/kurra-test").Body.String())
		}
		got, err := time.Parse("2006-01-02T15:04:05Z", m[1])
		if err != nil || got.Before(before) || got.After(time.Now().UTC().Add(2*time.Second)) {
			t.Errorf("created_at = %s (%v), want about now", m[1], err)
		}
	})
}

// A yanked gem is a removal: its file, info line and download are gone at
// once, the "-" entry stays in versions, and a gem with every version removed
// still answers an empty info document, as rubygems.org does.
func TestYank_IsARemoval(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		mustPush(t, router, buildGem(t, gemOpts{version: "1.0.0", payload: "a"}))
		mustPush(t, router, buildGem(t, gemOpts{version: "2.0.0", payload: "b"}))
		requireStatus(t, yank(router, tokenAdmin, "Kurra-Test", "1.0"), http.StatusOK) // name case and version spelling vary

		info := get(router, hostedURL+"/info/kurra-test").Body.String()
		if strings.Contains(info, "1.0.0 ") || !strings.Contains(info, "2.0.0 ") {
			t.Errorf("info after yanking 1.0.0 = %q", info)
		}
		versions := get(router, hostedURL+"/versions").Body.String()
		if !strings.Contains(versions, "kurra-test -1.0.0,2.0.0 ") {
			t.Errorf("versions = %q, want -1.0.0,2.0.0", versions)
		}
		requireStatus(t, get(router, hostedURL+"/gems/kurra-test-1.0.0.gem"), http.StatusNotFound)
		requireStatus(t, do(router, http.MethodHead, hostedURL+"/gems/kurra-test-1.0.0.gem"), http.StatusNotFound)
		requireStatus(t, get(router, hostedURL+"/gems/kurra-test-2.0.0.gem"), http.StatusOK)

		requireStatus(t, yank(router, tokenAdmin, "kurra-test", "2.0.0"), http.StatusOK)
		if rec := get(router, hostedURL+"/info/kurra-test"); rec.Code != http.StatusOK || rec.Body.String() != "---\n" {
			t.Errorf("info with every version removed: status = %d, body = %q, want an empty document", rec.Code, rec.Body.String())
		}
		// Pushing a removed version again is refused, in any spelling.
		for _, v := range []string{"1.0.0", "1.0"} {
			requireStatus(t, push(router, hostedURL, buildGem(t, gemOpts{version: v, payload: "again"})), http.StatusConflict)
		}
		// A platform build is yanked on its own.
		mustPush(t, router, buildGem(t, gemOpts{version: "3.0.0", platform: "java", payload: "j"}))
		mustPush(t, router, buildGem(t, gemOpts{version: "3.0.0", payload: "r"}))
		form := url.Values{"gem_name": {"kurra-test"}, "version": {"3.0.0"}, "platform": {"java"}}
		requireStatus(t, request(router, http.MethodDelete, hostedURL+"/api/v1/gems/yank", tokenAdmin, nil, form), http.StatusOK)
		requireStatus(t, get(router, hostedURL+"/gems/kurra-test-3.0.0-java.gem"), http.StatusNotFound)
		requireStatus(t, get(router, hostedURL+"/gems/kurra-test-3.0.0.gem"), http.StatusOK)
	})
}

// Downloads carry a strong ETag (the gem's sha256, the index checksum),
// Last-Modified and Accept-Ranges; they answer conditional GETs and Range
// requests, and only a body that was served counts as a download.
func TestDownload_ValidatorsRangeAndMetering(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		gem := fixture(t)
		sum := sha256.Sum256(gem)
		etag := `"` + hex.EncodeToString(sum[:]) + `"`
		mustPush(t, router, gem)
		path := hostedURL + "/gems/kurra-test-1.0.0.gem"

		rec := get(router, path)
		requireStatus(t, rec, http.StatusOK)
		if rec.Header().Get("ETag") != etag || rec.Header().Get("Accept-Ranges") != "bytes" || rec.Header().Get("Last-Modified") == "" {
			t.Fatalf("headers = %v, want a sha256 ETag, Accept-Ranges and Last-Modified", rec.Header())
		}
		if got := rec.Header().Get("Content-Length"); got != strconv.Itoa(len(gem)) {
			t.Errorf("Content-Length = %q, want %d", got, len(gem))
		}
		if e.metered.count() != 1 {
			t.Fatalf("a download metered %d reads, want 1", e.metered.count())
		}

		if rec := do(router, http.MethodGet, path, "If-None-Match", etag); rec.Code != http.StatusNotModified || rec.Body.Len() != 0 {
			t.Errorf("conditional GET: status = %d, want an empty 304", rec.Code)
		}
		if rec := do(router, http.MethodGet, path, "If-Modified-Since", time.Now().Add(time.Hour).UTC().Format(http.TimeFormat)); rec.Code != http.StatusNotModified {
			t.Errorf("If-Modified-Since in the future: status = %d, want 304", rec.Code)
		}
		if rec := do(router, http.MethodHead, path); rec.Code != http.StatusOK || rec.Body.Len() != 0 || rec.Header().Get("Content-Length") != strconv.Itoa(len(gem)) {
			t.Errorf("HEAD: status = %d, Content-Length = %q", rec.Code, rec.Header().Get("Content-Length"))
		}
		if e.metered.count() != 1 {
			t.Errorf("a HEAD or 304 was metered: %d reads", e.metered.count())
		}

		rec = do(router, http.MethodGet, path, "Range", "bytes=10-99")
		if rec.Code != http.StatusPartialContent || !bytes.Equal(rec.Body.Bytes(), gem[10:100]) {
			t.Fatalf("Range: status = %d, %d bytes, want 206 with bytes 10-99", rec.Code, rec.Body.Len())
		}
		if got := rec.Header().Get("Content-Range"); got != "bytes 10-99/"+strconv.Itoa(len(gem)) {
			t.Errorf("Content-Range = %q", got)
		}
		if rec.Header().Get("ETag") != etag {
			t.Errorf("a ranged response lost the ETag")
		}
		if e.metered.count() != 2 {
			t.Errorf("a ranged download metered %d reads, want 2", e.metered.count())
		}
		if rec := do(router, http.MethodGet, path, "Range", "bytes="+strconv.Itoa(len(gem)+5)+"-"); rec.Code != http.StatusRequestedRangeNotSatisfiable {
			t.Errorf("a range past the end: status = %d, want 416", rec.Code)
		}
		if rec := do(router, http.MethodGet, path, "Range", "bytes=0-9", "If-Range", `"other"`); rec.Code != http.StatusOK || !bytes.Equal(rec.Body.Bytes(), gem) {
			t.Errorf("If-Range with another validator: status = %d, want the whole gem", rec.Code)
		}
	})
}

// A 401 carries a Basic challenge; the token is accepted in the shapes the
// clients send it: raw (`gem push`), Basic with the token as the password or,
// as `bundle config` and a token in the source URL do, as the user name, and
// with a Bearer prefix.
func TestAuth_ChallengeAndCredentialStyles(t *testing.T) {
	e := newEnv(t)
	router := e.router()
	mustPush(t, router, fixture(t))
	path := hostedURL + "/info/kurra-test"

	rec := request(router, http.MethodGet, path, "", nil, nil)
	requireStatus(t, rec, http.StatusUnauthorized)
	if got := rec.Header().Get("WWW-Authenticate"); got != `Basic realm="kurra"` {
		t.Errorf("WWW-Authenticate = %q, want a Basic challenge", got)
	}
	rec = request(router, http.MethodGet, path, "wrong", nil, nil)
	if rec.Code != http.StatusUnauthorized || rec.Header().Get("WWW-Authenticate") == "" {
		t.Errorf("a wrong token: status = %d, challenge = %q", rec.Code, rec.Header().Get("WWW-Authenticate"))
	}

	for name, set := range map[string]func(*http.Request){
		"raw":                     func(r *http.Request) { r.Header.Set("Authorization", "kurra_test") },
		"bearer":                  func(r *http.Request) { r.Header.Set("Authorization", "Bearer kurra_test") },
		"basic password":          func(r *http.Request) { r.SetBasicAuth("x", "kurra_test") },
		"basic user, no password": func(r *http.Request) { r.SetBasicAuth("kurra_test", "") },
	} {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		set(req)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Errorf("%s: status = %d, want 200", name, rec.Code)
		}
	}
}

// Every write is audited, the refused ones too, with the gem it named; the
// reads are metered through the same seam.
func TestWrites_AreAudited(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		lastDetail := func() string { return e.audit.last(t).Detail }

		mustPush(t, router, buildGem(t, gemOpts{version: "1.0.0"}))
		if ev := e.audit.last(t); ev.Action != audit.ActionHostedPublish || !strings.Contains(ev.Detail, `name="kurra-test"`) || !strings.Contains(ev.Detail, `version="1.0.0"`) || !strings.Contains(ev.Detail, "outcome=success") {
			t.Fatalf("push event = %+v", ev)
		}

		requireStatus(t, push(router, hostedURL, buildGem(t, gemOpts{version: "1.0.0", payload: "x"})), http.StatusConflict)
		if ev := e.audit.last(t); ev.Action != audit.ActionHostedRefused || !strings.Contains(ev.Detail, "outcome=conflict") || !strings.Contains(ev.Detail, `operation="push"`) || !strings.Contains(ev.Detail, `name="kurra-test"`) {
			t.Errorf("duplicate push event = %+v", ev)
		}
		requireStatus(t, push(router, hostedURL, []byte("not a gem")), http.StatusBadRequest)
		if ev := e.audit.last(t); ev.Action != audit.ActionHostedRefused || !strings.Contains(ev.Detail, `operation="push"`) {
			t.Errorf("invalid gem event = %+v", ev)
		}
		requireStatus(t, request(router, http.MethodPost, hostedURL+"/api/v1/gems", tokenReader, buildGem(t, gemOpts{version: "2.0.0"}), nil), http.StatusForbidden)
		if d := lastDetail(); !strings.Contains(d, "outcome=refused") || !strings.Contains(d, string(rbac.PermissionRubyGemsPublish)) {
			t.Errorf("permission refusal detail = %q", d)
		}
		e.ent.licensed.Store(false)
		requireStatus(t, push(router, hostedURL, buildGem(t, gemOpts{version: "2.0.0"})), http.StatusForbidden)
		if d := lastDetail(); !strings.Contains(d, "not licensed") {
			t.Errorf("license refusal detail = %q", d)
		}

		// Yank is not gated by the license.
		requireStatus(t, yank(router, tokenAdmin, "kurra-test", "9.9.9"), http.StatusNotFound)
		if ev := e.audit.last(t); ev.Action != audit.ActionHostedRefused || !strings.Contains(ev.Detail, `operation="yank"`) || !strings.Contains(ev.Detail, `version="9.9.9"`) {
			t.Errorf("unknown version event = %+v", ev)
		}
		requireStatus(t, yank(router, tokenReader, "kurra-test", "1.0.0"), http.StatusForbidden)
		// A token that may push but not delete is refused, and audited.
		requireStatus(t, yank(router, "kurra_test", "kurra-test", "1.0.0"), http.StatusForbidden)
		if ev := e.audit.last(t); ev.Action != audit.ActionHostedRefused || !strings.Contains(ev.Detail, `operation="yank"`) || !strings.Contains(ev.Detail, string(rbac.PermissionRubyGemsDelete)) {
			t.Errorf("publish-only yank event = %+v", ev)
		}
		requireStatus(t, yank(router, tokenAdmin, "kurra-test", "1.0.0"), http.StatusOK)
		if ev := e.audit.last(t); ev.Action != audit.ActionHostedDelete || !strings.Contains(ev.Detail, `name="kurra-test"`) || !strings.Contains(ev.Detail, `version="1.0.0"`) || ev.Actor == "" {
			t.Errorf("yank event = %+v", ev)
		}
		before := len(e.audit.actions())
		requireStatus(t, yank(router, tokenAdmin, "kurra-test", "1.0.0"), http.StatusUnprocessableEntity)
		requireStatus(t, request(router, http.MethodDelete, hostedURL+"/api/v1/gems/yank", tokenAdmin, nil, url.Values{"gem_name": {"kurra-test"}}), http.StatusBadRequest)
		if got := e.audit.actions(); len(got) != before+2 || got[before] != audit.ActionHostedRefused || got[before+1] != audit.ActionHostedRefused {
			t.Errorf("repeated and malformed yanks were not both audited as refused: %v", got[before:])
		}
	})
}

// gem owner and gem signin are answered with clear errors in plain text, audited
// and without side effects.
func TestUnsupportedOperations_AreRefusedClearly(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		mustPush(t, router, fixture(t))
		versions := get(router, hostedURL+"/versions").Header().Get("ETag")

		rec := get(router, hostedURL+"/api/v1/gems/kurra-test/owners.yaml")
		requireStatus(t, rec, http.StatusNotImplemented)
		if !strings.Contains(rec.Body.String(), "roles") {
			t.Errorf("owners list body = %q", rec.Body.String())
		}
		requireStatus(t, get(router, hostedURL+"/api/v1/gems/kurra-test/owners.json"), http.StatusNotImplemented)
		requireStatus(t, get(router, hostedURL+"/api/v1/gems/no-such-gem/owners.yaml"), http.StatusNotFound)

		form := url.Values{"email": {"someone@example.com"}}
		for _, method := range []string{http.MethodPost, http.MethodDelete} {
			rec := request(router, method, hostedURL+"/api/v1/gems/kurra-test/owners", "kurra_test", nil, form)
			requireStatus(t, rec, http.StatusNotImplemented)
			if ev := e.audit.last(t); ev.Action != audit.ActionHostedRefused || !strings.Contains(ev.Detail, "outcome=unsupported") || !strings.Contains(ev.Detail, `operation="owners"`) || !strings.Contains(ev.Detail, `name="kurra-test"`) {
				t.Errorf("%s owners event = %+v", method, ev)
			}
		}
		requireStatus(t, request(router, http.MethodPost, hostedURL+"/api/v1/gems/kurra-test/owners", tokenReader, nil, form), http.StatusForbidden)

		for _, method := range []string{http.MethodGet, http.MethodPost} {
			rec := request(router, method, hostedURL+"/api/v1/api_key", "kurra_test", nil, nil)
			requireStatus(t, rec, http.StatusNotImplemented)
			if !strings.Contains(rec.Body.String(), "token") {
				t.Errorf("api_key body = %q, want it to point at tokens", rec.Body.String())
			}
		}
		if ev := e.audit.last(t); !strings.Contains(ev.Detail, `operation="api_key"`) {
			t.Errorf("api_key event = %+v", ev)
		}

		if get(router, hostedURL+"/versions").Header().Get("ETag") != versions {
			t.Errorf("an unsupported operation changed the registry")
		}
		requireStatus(t, get(router, hostedURL+"/gems/kurra-test-1.0.0.gem"), http.StatusOK)
	})
}

// An empty hosted registry answers the legacy routes with a message that says
// so, instead of the generic one.
func TestLegacyIndexes_EmptyRegistryMessage(t *testing.T) {
	e := newEnv(t)
	router := e.router()
	rec := get(router, hostedURL+"/specs.4.8.gz")
	requireStatus(t, rec, http.StatusNotFound)
	if !strings.Contains(rec.Body.String(), "no gems yet") {
		t.Errorf("empty registry body = %q", rec.Body.String())
	}
	mustPush(t, router, fixture(t))
	rec = get(router, hostedURL+"/specs.4.8.gz")
	requireStatus(t, rec, http.StatusNotFound)
	if strings.Contains(rec.Body.String(), "no gems yet") || !strings.Contains(rec.Body.String(), "Bundler") {
		t.Errorf("registry with gems body = %q", rec.Body.String())
	}
}

// A mirror's documents get the same validators and Range support, computed
// from the bytes it serves.
func TestMirrorIndex_ValidatorsAndRange(t *testing.T) {
	e := newEnv(t)
	router := e.router()
	path := "/rubygems/" + mirrorSlug + "/versions"
	full := get(router, path)
	requireStatus(t, full, http.StatusOK)
	sha := sha256.Sum256(full.Body.Bytes())
	if got, want := full.Header().Get("Repr-Digest"), "sha-256=:"+base64.StdEncoding.EncodeToString(sha[:])+":"; got != want {
		t.Errorf("Repr-Digest = %q, want %q", got, want)
	}
	rec := do(router, http.MethodGet, path, "Range", "bytes=5-")
	if rec.Code != http.StatusPartialContent || rec.Body.String() != full.Body.String()[5:] || rec.Header().Get("ETag") != full.Header().Get("ETag") {
		t.Errorf("mirror Range: status = %d, want 206 with the tail", rec.Code)
	}
}
