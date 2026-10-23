package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/ecosystem"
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
	if _, err := env.store.Create(t.Context(), registries.Registry{TenantID: "t1", Ecosystem: ecosystem.PyPI, Kind: registries.KindMirror, Slug: "mirror-age", DisplayName: "age", UpstreamURL: up.URL}); err != nil {
		t.Fatal(err)
	}
	if withRule {
		env.deps.Gateway.Age = ageTestChecker{rule: rule}
	}
	return env, "/pypi/mirror-age/simple/foo/"
}

// A file inside the minimum release age stays listed, yanked with the
// policy's reason and threshold.
func TestPypiAge_ListingYanksFreshFiles(t *testing.T) {
	rule := ageTestRule{cutoff: pypiAgeCutoff}
	t.Run("json", func(t *testing.T) {
		env, path := pypiAgeEnv(t, rule, true)
		rec := env.do(http.MethodGet, path, pypiAgeJSON)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
		}
		var doc struct {
			Versions []string `json:"versions"`
			Files    []struct {
				Filename string `json:"filename"`
				Yanked   any    `json:"yanked"`
			} `json:"files"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &doc); err != nil {
			t.Fatal(err)
		}
		if len(doc.Files) != 2 || len(doc.Versions) != 2 {
			t.Fatalf("every file stays listed: %s", rec.Body)
		}
		for _, f := range doc.Files {
			switch f.Filename {
			case "foo-1.0.tar.gz":
				if f.Yanked != nil {
					t.Fatalf("old file yanked = %v", f.Yanked)
				}
			case "foo-2.0.tar.gz":
				msg, _ := f.Yanked.(string)
				for _, want := range []string{"foo 2.0", "minimum release age policy", "policy requires 7 days"} {
					if !strings.Contains(msg, want) {
						t.Fatalf("yanked = %q, want it to say %q", msg, want)
					}
				}
			}
		}
		if rec.Header().Get("ETag") != "" {
			t.Fatalf("a marked page must not carry an upstream ETag: %q", rec.Header().Get("ETag"))
		}
	})
	t.Run("html", func(t *testing.T) {
		env, path := pypiAgeEnv(t, rule, true)
		rec := env.do(http.MethodGet, path, pypiAgeHTML)
		body := rec.Body.String()
		if rec.Code != http.StatusOK || !strings.Contains(body, "<html") ||
			!strings.Contains(body, "foo-1.0.tar.gz") || !strings.Contains(body, "foo-2.0.tar.gz") {
			t.Fatalf("status = %d, body = %s", rec.Code, body)
		}
		if got := strings.Count(body, "data-yanked="); got != 1 || !strings.Contains(body, `data-yanked="Access is denied: foo 2.0 is blocked by kurra&#39;s minimum release age policy`) {
			t.Fatalf("only the fresh file is yanked, with the policy text, got %d: %s", got, body)
		}
	})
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
			if !strings.Contains(body, "foo-1.0.tar.gz") || !strings.Contains(body, "foo-2.0.tar.gz") || strings.Contains(body, "yanked") {
				t.Fatalf("listing changed: %s", body)
			}
		})
	}
}
