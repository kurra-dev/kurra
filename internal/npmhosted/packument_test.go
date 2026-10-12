package npmhosted_test

import (
	"context"
	"crypto/sha1" //nolint:gosec // npm's dist.shasum is sha1
	"crypto/sha512"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/npmhosted"
	"github.com/kurra-dev/kurra/internal/npmpackage"
)

const corgi = "application/vnd.npm.install-v1+json"

// envKinds runs a test against the in-memory store and the real Postgres
// store (skipped without a test database).
var envKinds = []struct {
	name string
	make func(*testing.T) *npmEnv
}{
	{"fake store", newNpmEnv},
	{"postgres", newPostgresNpmEnv},
}

func getWith(router http.Handler, path, token string, headers map[string]string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, path, nil)
	req.Header.Set("Authorization", "Bearer "+token)
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	return rec
}

func decodeObject(t *testing.T, rec *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var doc map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &doc); err != nil {
		t.Fatalf("body is not a JSON object: %v\n%s", err, rec.Body.String())
	}
	return doc
}

// publishManifest publishes name@version with the given extra manifest
// fields and returns the response.
func publishManifest(router http.Handler, name, version, content string, extra map[string]any) *httptest.ResponseRecorder {
	var doc map[string]any
	_ = json.Unmarshal(buildNpmPublishBody(name, version, content), &doc)
	manifest := doc["versions"].(map[string]any)[version].(map[string]any)
	for k, v := range extra {
		manifest[k] = v
	}
	body, _ := json.Marshal(doc)
	return doNpmRequest(router, http.MethodPut, "/npm/main/"+url.PathEscape(name), "kurra_test", body)
}

func TestPackument_FullDocumentShape(t *testing.T) {
	for _, kind := range envKinds {
		t.Run(kind.name, func(t *testing.T) {
			env := kind.make(t)
			router := api.NewRouter(env.deps)
			for _, name := range []string{"plain-shape", "@acme/shape"} {
				t.Run(name, func(t *testing.T) {
					extra := map[string]any{
						"description": "a widget",
						"license":     "MIT",
						"readme":      "# widget\nhello",
						"maintainers": []any{map[string]any{"name": "alice", "email": "alice@example.com"}},
						"scripts":     map[string]any{"postinstall": "node setup.js"},
					}
					if rec := publishManifest(router, name, "1.0.0", "tarball-one", extra); rec.Code != http.StatusCreated {
						t.Fatalf("publish: %d %s", rec.Code, rec.Body.String())
					}
					time.Sleep(15 * time.Millisecond)
					if rec := publishManifest(router, name, "1.1.0", "tarball-two", map[string]any{"readme": "# newer"}); rec.Code != http.StatusCreated {
						t.Fatalf("publish: %d %s", rec.Code, rec.Body.String())
					}

					rec := getWith(router, "/npm/main/"+url.PathEscape(name), "kurra_test", nil)
					if rec.Code != http.StatusOK {
						t.Fatalf("GET: %d %s", rec.Code, rec.Body.String())
					}
					if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
						t.Errorf("Content-Type = %q", ct)
					}
					if rec.Header().Get("Vary") != "Accept" || rec.Header().Get("ETag") == "" {
						t.Errorf("Vary = %q, ETag = %q", rec.Header().Get("Vary"), rec.Header().Get("ETag"))
					}
					doc := decodeObject(t, rec)
					if doc["name"] != name || doc["_id"] != name || doc["_rev"] == "" || doc["_rev"] == nil {
						t.Errorf("identity fields: %v %v %v", doc["name"], doc["_id"], doc["_rev"])
					}
					if doc["readme"] != "# newer" {
						t.Errorf("readme = %v, want the latest version's", doc["readme"])
					}
					if doc["description"] == "a widget" {
						t.Errorf("description must come from the latest version, got the first's")
					}
					tags := doc["dist-tags"].(map[string]any)
					if tags["latest"] != "1.1.0" {
						t.Errorf("dist-tags = %v", tags)
					}
					m := doc["maintainers"].([]any)
					if len(m) != 1 || m[0].(map[string]any)["name"] != "alice" {
						t.Errorf("maintainers = %v", m)
					}

					times := doc["time"].(map[string]any)
					for _, k := range []string{"created", "modified", "1.0.0", "1.1.0"} {
						s, _ := times[k].(string)
						if _, err := time.Parse("2006-01-02T15:04:05.000Z", s); err != nil {
							t.Errorf("time[%q] = %v: %v", k, times[k], err)
						}
					}
					t1, _ := time.Parse(time.RFC3339, times["1.0.0"].(string))
					t2, _ := time.Parse(time.RFC3339, times["1.1.0"].(string))
					if !t2.After(t1) {
						t.Errorf("1.1.0 (%v) is not after 1.0.0 (%v)", t2, t1)
					}

					versions := doc["versions"].(map[string]any)
					if len(versions) != 2 {
						t.Fatalf("versions = %v", versions)
					}
					v := versions["1.0.0"].(map[string]any)
					if _, ok := v["readme"]; ok {
						t.Error("a version carries the readme; it belongs at the top level")
					}
					if v["hasInstallScript"] != true {
						t.Errorf("hasInstallScript = %v", v["hasInstallScript"])
					}
					dist := v["dist"].(map[string]any)
					sum1 := sha1.Sum([]byte("tarball-one")) //nolint:gosec
					sum512 := sha512.Sum512([]byte("tarball-one"))
					if dist["shasum"] != hex.EncodeToString(sum1[:]) || dist["integrity"] != "sha512-"+base64.StdEncoding.EncodeToString(sum512[:]) {
						t.Errorf("dist = %v", dist)
					}
					if !strings.HasPrefix(dist["tarball"].(string), "https://kurra.example.com/npm/main/"+name+"/-/") {
						t.Errorf("tarball = %v", dist["tarball"])
					}
				})
			}
		})
	}
}

func TestPackument_AbbreviatedAndWriteVariants(t *testing.T) {
	env := newNpmEnv(t)
	router := api.NewRouter(env.deps)
	publishManifest(router, "abbr", "1.0.0", "x", map[string]any{
		"description": "d", "dependencies": map[string]any{"left-pad": "^1.0.0"},
		"engines": map[string]any{"node": ">=18"}, "scripts": map[string]any{"test": "x"}, "readme": "r",
	})

	full := getWith(router, "/npm/main/abbr", "kurra_test", map[string]string{"Accept": "application/json"})
	abbr := getWith(router, "/npm/main/abbr", "kurra_test", map[string]string{"Accept": corgi + "; q=1.0, application/json; q=0.8, */*"})
	if ct := abbr.Header().Get("Content-Type"); ct != corgi {
		t.Fatalf("abbreviated Content-Type = %q", ct)
	}
	if abbr.Header().Get("Vary") != "Accept" {
		t.Errorf("Vary = %q", abbr.Header().Get("Vary"))
	}
	if abbr.Header().Get("ETag") == full.Header().Get("ETag") {
		t.Error("the two variants share an ETag")
	}
	doc := decodeObject(t, abbr)
	for _, k := range []string{"time", "_rev", "_id", "readme", "maintainers"} {
		if _, ok := doc[k]; ok {
			t.Errorf("abbreviated document has %q", k)
		}
	}
	if doc["name"] != "abbr" || doc["modified"] == nil || doc["dist-tags"] == nil {
		t.Errorf("abbreviated document = %v", doc)
	}
	v := doc["versions"].(map[string]any)["1.0.0"].(map[string]any)
	for _, k := range []string{"description", "scripts", "_id"} {
		if _, ok := v[k]; ok {
			t.Errorf("abbreviated version has %q", k)
		}
	}
	for _, k := range []string{"name", "version", "dependencies", "engines", "dist"} {
		if _, ok := v[k]; !ok {
			t.Errorf("abbreviated version lacks %q", k)
		}
	}

	// npm sends the abbreviated Accept on ?write=true as well, and needs _rev.
	w := getWith(router, "/npm/main/abbr?write=true", "kurra_test", map[string]string{"Accept": corgi})
	if ct := w.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		t.Errorf("write=true Content-Type = %q", ct)
	}
	if decodeObject(t, w)["_rev"] == nil {
		t.Error("write=true document has no _rev")
	}
}

func TestPackument_ConditionalGet(t *testing.T) {
	for _, kind := range envKinds {
		t.Run(kind.name, func(t *testing.T) {
			env := kind.make(t)
			router := api.NewRouter(env.deps)
			publishVersions(t, router, "cond", "1.0.0")

			first := getWith(router, "/npm/main/cond", "kurra_test", nil)
			etag := first.Header().Get("ETag")
			if etag == "" {
				t.Fatal("no ETag")
			}
			for _, inm := range []string{etag, "W/" + etag, `"nope", ` + etag, "*"} {
				rec := getWith(router, "/npm/main/cond", "kurra_test", map[string]string{"If-None-Match": inm})
				if rec.Code != http.StatusNotModified || rec.Body.Len() != 0 {
					t.Errorf("If-None-Match %q: %d, %d body bytes", inm, rec.Code, rec.Body.Len())
				}
				if rec.Header().Get("ETag") != etag {
					t.Errorf("304 ETag = %q", rec.Header().Get("ETag"))
				}
			}
			if rec := getWith(router, "/npm/main/cond", "kurra_test", map[string]string{"If-None-Match": `"stale"`}); rec.Code != http.StatusOK {
				t.Errorf("a stale tag answered %d", rec.Code)
			}
			// The abbreviated variant has its own tag.
			if rec := getWith(router, "/npm/main/cond", "kurra_test", map[string]string{"If-None-Match": etag, "Accept": corgi}); rec.Code != http.StatusOK {
				t.Errorf("the full tag matched the abbreviated variant: %d", rec.Code)
			}

			// Every kind of write changes the tag.
			steps := []struct {
				what string
				do   func()
			}{
				{"a publish", func() { publishVersions(t, router, "cond", "1.1.0") }},
				{"a dist-tag", func() {
					body, _ := json.Marshal("1.0.0")
					if rec := doNpmRequest(router, http.MethodPut, "/npm/main/-/package/cond/dist-tags/old", "kurra_test", body); rec.Code != http.StatusOK {
						t.Fatalf("dist-tag: %d %s", rec.Code, rec.Body.String())
					}
				}},
				{"a deprecation", func() {
					rev := currentRev(t, router, "cond")
					body := packumentBody("cond", rev, nil, "1.0.0")
					var doc map[string]any
					_ = json.Unmarshal(body, &doc)
					doc["versions"].(map[string]any)["1.0.0"].(map[string]any)["deprecated"] = "old"
					body, _ = json.Marshal(doc)
					if rec := doNpmRequest(router, http.MethodPut, "/npm/main/cond", "kurra_test", body); rec.Code != http.StatusOK {
						t.Fatalf("deprecate: %d %s", rec.Code, rec.Body.String())
					}
				}},
			}
			prev := etag
			for _, s := range steps {
				s.do()
				rec := getWith(router, "/npm/main/cond", "kurra_test", map[string]string{"If-None-Match": prev})
				if rec.Code != http.StatusOK || rec.Header().Get("ETag") == prev {
					t.Fatalf("after %s: %d, ETag %q (was %q)", s.what, rec.Code, rec.Header().Get("ETag"), prev)
				}
				prev = rec.Header().Get("ETag")
			}
			if v := decodeObject(t, getWith(router, "/npm/main/cond", "kurra_test", nil))["versions"].(map[string]any)["1.0.0"].(map[string]any); v["deprecated"] != "old" {
				t.Errorf("the deprecation is not served: %v", v["deprecated"])
			}
		})
	}
}

// countingStore counts the calls that read every version of a package.
type countingStore struct {
	npmpackage.Store
	lists atomic.Int32
}

func (s *countingStore) ListVersions(ctx context.Context, tenantID, registryID, name string) ([]npmpackage.Version, error) {
	s.lists.Add(1)
	return s.Store.ListVersions(ctx, tenantID, registryID, name)
}

func TestPackument_ServedFromCacheByRevision(t *testing.T) {
	env := newNpmEnv(t)
	counter := &countingStore{Store: env.packages}
	env.deps.NpmHosted.(*npmhosted.Handler).Store = counter
	router := api.NewRouter(env.deps)
	publishVersions(t, router, "cached", "1.0.0")

	get := func(headers map[string]string) *httptest.ResponseRecorder {
		return getWith(router, "/npm/main/cached", "kurra_test", headers)
	}
	a := get(nil)
	b := get(nil)
	if a.Body.String() != b.Body.String() || counter.lists.Load() != 1 {
		t.Fatalf("two reads of one revision read the versions %d times", counter.lists.Load())
	}
	get(map[string]string{"Accept": corgi})
	if counter.lists.Load() != 2 {
		t.Fatalf("the abbreviated variant was not rendered separately: %d", counter.lists.Load())
	}
	// A conditional request that matches reads no versions at all.
	get(map[string]string{"If-None-Match": a.Header().Get("ETag")})
	if counter.lists.Load() != 2 {
		t.Fatalf("a 304 read the versions: %d", counter.lists.Load())
	}
	// A write changes the revision, so the next read renders again and shows it.
	publishVersions(t, router, "cached", "1.1.0")
	doc := decodeObject(t, get(nil))
	if len(doc["versions"].(map[string]any)) != 2 || counter.lists.Load() != 3 {
		t.Fatalf("after a publish: %v versions, %d renders", doc["versions"], counter.lists.Load())
	}
}

func TestPackument_OtherRegistryDoesNotShareDocuments(t *testing.T) {
	env := newNpmEnv(t)
	router := api.NewRouter(env.deps)
	publishVersions(t, router, "isolated", "1.0.0")
	env.addHosted("t1", "second")
	if rec := getWith(router, "/npm/second/isolated", "kurra_test", nil); rec.Code != http.StatusNotFound {
		t.Fatalf("another registry served the package: %d", rec.Code)
	}
}

func TestVersionDocument(t *testing.T) {
	for _, kind := range envKinds {
		t.Run(kind.name, func(t *testing.T) {
			env := kind.make(t)
			router := api.NewRouter(env.deps)
			for _, name := range []string{"ver-plain", "@acme/ver"} {
				publishVersions(t, router, name, "1.0.0", "1.1.0")
				base := "/npm/main/" + name // the router decodes an escaped scope the same way
				for _, c := range []struct {
					path, want string
					status     int
				}{
					{base + "/1.0.0", "1.0.0", 200},
					{base + "/latest", "1.1.0", 200},
					{"/npm/main/" + url.PathEscape(name) + "/1.1.0", "1.1.0", 200},
					{base + "/9.9.9", "", 404},
					{base + "/nosuchtag", "", 404},
				} {
					rec := getWith(router, c.path, "kurra_test", nil)
					if rec.Code != c.status {
						t.Errorf("%s: %d %s", c.path, rec.Code, rec.Body.String())
						continue
					}
					if c.status == 404 {
						errorBody(t, rec)
						continue
					}
					doc := decodeObject(t, rec)
					if doc["version"] != c.want || doc["name"] != name || doc["_id"] != name+"@"+c.want {
						t.Errorf("%s: %v", c.path, doc)
					}
					dist := doc["dist"].(map[string]any)
					if dist["integrity"] == nil || dist["shasum"] == nil || dist["tarball"] == nil {
						t.Errorf("%s: dist = %v", c.path, dist)
					}
				}
			}
			if rec := getWith(router, "/npm/main/never-published/1.0.0", "kurra_test", nil); rec.Code != http.StatusNotFound {
				t.Errorf("version of an unknown package: %d", rec.Code)
			}
		})
	}
}

func TestPing_Whoami_Visibility_DistTags(t *testing.T) {
	env := newNpmEnv(t)
	env.deps.Profile = fakeProfiles{"user-admin": api.Profile{Login: "alice-admin"}, "user-reader": api.Profile{Name: "Rita Reader"}}
	router := api.NewRouter(env.deps)
	publishVersions(t, router, "@acme/tagged", "1.0.0", "1.1.0")

	t.Run("ping", func(t *testing.T) {
		rec := getWith(router, "/npm/main/-/ping", "kurra_test", nil)
		if rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != "{}" {
			t.Fatalf("%d %s", rec.Code, rec.Body.String())
		}
		if rec := getWith(router, "/npm/main/-/ping", "bad", nil); rec.Code != http.StatusUnauthorized {
			t.Fatalf("ping without a valid token: %d", rec.Code)
		}
	})

	t.Run("whoami", func(t *testing.T) {
		for _, c := range []struct{ slug, token, want string }{
			{"main", tokenAdmin, "alice-admin"},
			{"main", tokenReadOnly, "Rita Reader"},
			{"main", "kurra_test", "user:user-member"},
			// A mirror answers about the kurra token, not its upstream.
			{mirrorSlug, tokenAdmin, "alice-admin"},
		} {
			rec := getWith(router, "/npm/"+c.slug+"/-/whoami", c.token, nil)
			if got := decodeObject(t, rec)["username"]; rec.Code != http.StatusOK || got != c.want {
				t.Errorf("%s %s: %d username = %v, want %q", c.slug, c.token, rec.Code, got, c.want)
			}
		}
		if rec := getWith(router, "/npm/main/-/whoami", "bad", nil); rec.Code != http.StatusUnauthorized {
			t.Errorf("whoami without a valid token: %d", rec.Code)
		}
	})

	t.Run("visibility", func(t *testing.T) {
		// Public for existing and not-yet-published names alike, so a first
		// `npm publish --provenance` passes libnpmpublish's check.
		for _, name := range []string{"@acme/tagged", "never-published", "@acme/new"} {
			rec := getWith(router, "/npm/main/-/package/"+url.PathEscape(name)+"/visibility", "kurra_test", nil)
			if got := decodeObject(t, rec)["public"]; rec.Code != http.StatusOK || got != true {
				t.Errorf("%s: %d public = %v", name, rec.Code, got)
			}
		}
		// npm sends a doubled slash when the registry URL ends in one.
		rec := getWith(router, "/npm/main//-/package/"+url.PathEscape("@acme/new")+"/visibility", "kurra_test", nil)
		if got := decodeObject(t, rec)["public"]; rec.Code != http.StatusOK || got != true {
			t.Errorf("doubled slash: %d public = %v", rec.Code, got)
		}
		if rec := getWith(router, "/npm/main/-/package/x/visibility", "bad", nil); rec.Code != http.StatusUnauthorized {
			t.Errorf("visibility without a valid token: %d", rec.Code)
		}
	})

	t.Run("dist-tags", func(t *testing.T) {
		rec := getWith(router, "/npm/main/-/package/"+url.PathEscape("@acme/tagged")+"/dist-tags", "kurra_test", nil)
		if rec.Code != http.StatusOK || decodeObject(t, rec)["latest"] != "1.1.0" {
			t.Fatalf("%d %s", rec.Code, rec.Body.String())
		}
		if rec := getWith(router, "/npm/main/-/package/nope/dist-tags", "kurra_test", nil); rec.Code != http.StatusNotFound {
			t.Fatalf("dist-tags of an unknown package: %d", rec.Code)
		}
	})
}

type fakeProfiles map[string]api.Profile

func (f fakeProfiles) ResolveProfile(_ context.Context, userID string) (api.Profile, bool, error) {
	p, ok := f[userID]
	return p, ok, nil
}

// publishWithDist publishes with the given client-sent dist object.
func publishWithDist(router http.Handler, name, version, content string, dist any) *httptest.ResponseRecorder {
	return publishManifest(router, name, version, content, map[string]any{"dist": dist})
}

func sriAndSha(content string) (integrity, shasum string) {
	s512 := sha512.Sum512([]byte(content))
	s1 := sha1.Sum([]byte(content)) //nolint:gosec
	return "sha512-" + base64.StdEncoding.EncodeToString(s512[:]), hex.EncodeToString(s1[:])
}

func TestPublish_ClientDistIsChecked(t *testing.T) {
	for _, kind := range envKinds {
		t.Run(kind.name, func(t *testing.T) {
			env := kind.make(t)
			router := api.NewRouter(env.deps)
			integrity, shasum := sriAndSha("the bytes")
			otherIntegrity, otherShasum := sriAndSha("other bytes")

			bad := []struct {
				name string
				dist any
				want string
			}{
				{"integrity", map[string]any{"integrity": otherIntegrity, "shasum": shasum}, "dist.integrity"},
				{"shasum", map[string]any{"integrity": integrity, "shasum": otherShasum}, "dist.shasum"},
				{"shasum only", map[string]any{"shasum": otherShasum}, "dist.shasum"},
				{"one wrong of two hashes", map[string]any{"integrity": "sha1-" + base64.StdEncoding.EncodeToString([]byte("0123456789abcdefghij")) + " " + integrity}, "dist.integrity"},
				{"not an object", "nonsense", "dist"},
				{"integrity not a string", map[string]any{"integrity": 5}, "dist.integrity"},
				{"invalid base64", map[string]any{"integrity": "sha512-@@@"}, "dist.integrity"},
			}
			for i, c := range bad {
				version := "1.0." + string(rune('0'+i))
				rec := publishWithDist(router, "dist-check", version, "the bytes", c.dist)
				if rec.Code != http.StatusBadRequest {
					t.Errorf("%s: status %d, want 400 (%s)", c.name, rec.Code, rec.Body.String())
					continue
				}
				if msg := errorBody(t, rec); !strings.Contains(msg, c.want) {
					t.Errorf("%s: error %q", c.name, msg)
				}
			}
			if got := versionsOf(t, env, "dist-check"); len(got) != 0 {
				t.Fatalf("rejected publishes left versions %v", got)
			}

			// Matching values, in any case or with extra algorithms, publish,
			// and what is served is derived from the bytes, never the client's.
			good := []any{
				map[string]any{"integrity": integrity, "shasum": shasum, "tarball": "https://evil.example/x.tgz"},
				map[string]any{"integrity": integrity + " sha256-unchecked"},
				map[string]any{"shasum": strings.ToUpper(shasum)},
				map[string]any{},
				nil,
			}
			for i, dist := range good {
				version := "2.0." + string(rune('0'+i))
				if rec := publishWithDist(router, "dist-check", version, "the bytes", dist); rec.Code != http.StatusCreated {
					t.Fatalf("case %d: %d %s", i, rec.Code, rec.Body.String())
				}
				doc := decodeObject(t, getWith(router, "/npm/main/dist-check/"+version, "kurra_test", nil))
				d := doc["dist"].(map[string]any)
				if d["integrity"] != integrity || d["shasum"] != shasum || strings.Contains(d["tarball"].(string), "evil") {
					t.Errorf("case %d: dist = %v", i, d)
				}
			}
		})
	}
}
