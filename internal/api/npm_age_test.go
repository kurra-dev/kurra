package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/registries"
)

const npmAgeSlug = "mirror-age"

// npmAgeEnv serves a two-version packument (1.0.0 old, 2.0.0 fresh, latest at
// 2.0.0) from a fake upstream through a mirror of env.
func npmAgeEnv(t *testing.T, rule ageTestRule, withRule bool) *npmMirrorEnv {
	t.Helper()
	env := newNpmMirrorEnv(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/pkg" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("ETag", `"upstream"`)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"name":      "pkg",
			"dist-tags": map[string]string{"latest": "2.0.0"},
			"versions": map[string]any{
				"1.0.0": map[string]any{"dist": map[string]any{"tarball": "http://x/pkg/-/pkg-1.0.0.tgz"}},
				"2.0.0": map[string]any{"dist": map[string]any{"tarball": "http://x/pkg/-/pkg-2.0.0.tgz"}},
			},
			"time": map[string]string{
				"created": "2019-01-01T00:00:00.000Z", "modified": "2026-01-01T00:00:00.000Z",
				"1.0.0": "2020-01-01T00:00:00.000Z", "2.0.0": "2026-01-01T00:00:00.000Z",
			},
		})
	}))
	t.Cleanup(srv.Close)
	reg := registries.Registry{TenantID: "t1", Ecosystem: ecosystem.NPM, Kind: registries.KindMirror, Slug: npmAgeSlug, DisplayName: "age", UpstreamURL: srv.URL}
	if _, err := env.store.Create(context.Background(), reg); err != nil {
		t.Fatal(err)
	}
	if withRule {
		env.deps.Gateway.Age = ageTestChecker{rule: rule}
	}
	return env
}

// A version inside the minimum release age stays listed, deprecated with the
// policy's reason and threshold, and is not what "latest" points at.
func TestNpmAge_PackumentMarksFreshVersions(t *testing.T) {
	cutoff := time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC)
	env := npmAgeEnv(t, ageTestRule{cutoff: cutoff}, true)

	rec := env.get("/npm/" + npmAgeSlug + "/pkg")
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body)
	}
	var doc struct {
		DistTags map[string]string `json:"dist-tags"`
		Versions map[string]struct {
			Deprecated string `json:"deprecated"`
		} `json:"versions"`
		Time map[string]string `json:"time"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &doc); err != nil {
		t.Fatal(err)
	}
	if len(doc.Versions) != 2 || doc.Time["2.0.0"] == "" {
		t.Fatalf("every version stays listed: %s", rec.Body)
	}
	if doc.Versions["1.0.0"].Deprecated != "" {
		t.Fatal("an old version must not be marked")
	}
	msg := doc.Versions["2.0.0"].Deprecated
	for _, want := range []string{"pkg 2.0.0", "minimum release age policy", "policy requires 7 days"} {
		if !strings.Contains(msg, want) {
			t.Fatalf("deprecated = %q, want it to say %q", msg, want)
		}
	}
	if doc.DistTags["latest"] != "1.0.0" {
		t.Fatalf("latest = %q", doc.DistTags["latest"])
	}
	if rec.Header().Get("ETag") != "" {
		t.Fatal("upstream validator must not be relayed")
	}
}

func TestNpmAge_NoRuleLeavesPackumentUntouched(t *testing.T) {
	env := npmAgeEnv(t, ageTestRule{}, true)
	env.deps.Gateway.Age = ageTestChecker{}

	rec := env.get("/npm/" + npmAgeSlug + "/pkg")
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body)
	}
	if strings.Contains(rec.Body.String(), "deprecated") || !strings.Contains(rec.Body.String(), `"latest":"2.0.0"`) {
		t.Fatalf("body changed: %s", rec.Body)
	}
}
