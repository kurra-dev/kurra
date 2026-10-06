package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/registries"
)

const (
	pypiAgeJSON = "application/vnd.pypi.simple.v1+json"
	pypiAgeHTML = "text/html"
)

var pypiAgeCutoff = time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC)

// pypiAgeUpstream serves the project "foo" with an old 1.0 and a fresh 2.0,
// as PEP 691 JSON with upload-time, or as HTML when Accept asks for it only.
func pypiAgeUpstream(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/simple/foo/" {
			http.NotFound(w, r)
			return
		}
		if !strings.Contains(r.Header.Get("Accept"), "json") {
			w.Header().Set("Content-Type", pypiAgeHTML)
			_, _ = w.Write([]byte(`<html><body><a href="https://files.example/foo-1.0.tar.gz#sha256=aa">foo-1.0.tar.gz</a><a href="https://files.example/foo-2.0.tar.gz#sha256=bb">foo-2.0.tar.gz</a></body></html>`))
			return
		}
		w.Header().Set("Content-Type", pypiAgeJSON)
		w.Header().Set("ETag", `"upstream"`)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"meta":     map[string]any{"api-version": "1.1"},
			"name":     "foo",
			"versions": []string{"1.0", "2.0"},
			"files": []map[string]any{
				{"filename": "foo-1.0.tar.gz", "url": "https://files.example/foo-1.0.tar.gz", "hashes": map[string]any{"sha256": "aa"}, "upload-time": "2026-09-01T00:00:00.000000Z"},
				{"filename": "foo-2.0.tar.gz", "url": "https://files.example/foo-2.0.tar.gz", "hashes": map[string]any{"sha256": "bb"}, "upload-time": "2026-10-05T00:00:00.000000Z"},
			},
		})
	}))
	t.Cleanup(srv.Close)
	return srv
}

func pypiAgeEnv(t *testing.T, rule ageTestRule, withRule bool) (*pypiMirrorEnv, string) {
	t.Helper()
	env := newPyPIMirrorEnv(t)
	up := pypiAgeUpstream(t)
	if _, err := env.store.Create(t.Context(), registries.Registry{TenantID: "t1", Ecosystem: registries.PyPI, Kind: registries.KindMirror, Slug: "mirror-age", DisplayName: "age", UpstreamURL: up.URL}); err != nil {
		t.Fatal(err)
	}
	if withRule {
		env.deps.Gateway.Age = ageTestChecker{rule: rule}
	}
	return env, "/pypi/mirror-age/simple/foo/"
}

func TestPypiAge_ListingHidesFreshFiles(t *testing.T) {
	rule := ageTestRule{cutoff: pypiAgeCutoff}
	for _, accept := range []string{pypiAgeJSON, pypiAgeHTML} {
		t.Run(accept, func(t *testing.T) {
			env, path := pypiAgeEnv(t, rule, true)
			rec := env.do(http.MethodGet, path, accept)
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
			}
			body := rec.Body.String()
			if strings.Contains(body, "foo-2.0") {
				t.Fatalf("fresh file listed: %s", body)
			}
			if accept == pypiAgeJSON {
				if !strings.Contains(body, "foo-1.0.tar.gz") {
					t.Fatalf("old file missing: %s", body)
				}
				var doc struct{ Versions []string }
				if err := json.Unmarshal(rec.Body.Bytes(), &doc); err != nil {
					t.Fatal(err)
				}
				if len(doc.Versions) != 1 || doc.Versions[0] != "1.0" {
					t.Fatalf("versions = %v, want [1.0]", doc.Versions)
				}
			}
			if rec.Header().Get("ETag") != "" {
				t.Fatalf("a filtered page must not carry an upstream ETag: %q", rec.Header().Get("ETag"))
			}
		})
	}
}

// Over HTML the upstream gives no upload-time, so every file is unknown and
// the rule (which hides unknown) removes them all; the page stays valid.
func TestPypiAge_HTMLUpstreamUnknownTimes(t *testing.T) {
	env, path := pypiAgeEnv(t, ageTestRule{cutoff: pypiAgeCutoff}, true)
	rec := env.do(http.MethodGet, path, pypiAgeHTML)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "<html") {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
}

func TestPypiAge_NoRuleLeavesListingUntouched(t *testing.T) {
	for _, accept := range []string{pypiAgeJSON, pypiAgeHTML} {
		t.Run(accept, func(t *testing.T) {
			env, path := pypiAgeEnv(t, ageTestRule{}, false)
			rec := env.do(http.MethodGet, path, accept)
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d", rec.Code)
			}
			body := rec.Body.String()
			if !strings.Contains(body, "foo-1.0.tar.gz") || !strings.Contains(body, "foo-2.0.tar.gz") {
				t.Fatalf("files missing: %s", body)
			}
		})
	}
}
