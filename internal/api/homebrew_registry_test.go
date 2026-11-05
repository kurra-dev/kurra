package api

import (
	"net/http"
	"testing"
)

func TestRegistries_HomebrewIsMirrorOfGHCROnly(t *testing.T) {
	mirror := func(slug, upstream string) map[string]any {
		return map[string]any{"ecosystem": "homebrew", "kind": "mirror", "slug": slug, "upstream_url": upstream}
	}

	t.Run("a mirror of ghcr.io is created, trailing slash dropped", func(t *testing.T) {
		e := newRegistryEnv(t)
		r := e.mustCreate(t, mirror("brew", "https://ghcr.io/"))
		if r.UpstreamURL != "https://ghcr.io" {
			t.Fatalf("upstream = %q, want https://ghcr.io", r.UpstreamURL)
		}
	})

	refused := []struct {
		name string
		body map[string]any
	}{
		{"hosted", map[string]any{"ecosystem": "homebrew", "kind": "hosted", "slug": "brew"}},
		{"another upstream", mirror("brew", publicUpstream)},
		{"a path under ghcr.io", mirror("brew", "https://ghcr.io/homebrew")},
		{"plain http", mirror("brew", "http://ghcr.io")},
		{"the reserved slug api", mirror("api", "https://ghcr.io")},
	}
	for _, tc := range refused {
		t.Run("refuses "+tc.name, func(t *testing.T) {
			e := newRegistryEnv(t)
			if rec := e.do(http.MethodPost, registriesPath, "tok-admin", tc.body); rec.Code != http.StatusUnprocessableEntity {
				t.Fatalf("status %d, want 422: %s", rec.Code, rec.Body.String())
			}
			if len(e.store.rows) != 0 {
				t.Fatalf("rows = %d, want none", len(e.store.rows))
			}
		})
	}

	t.Run("an update cannot move it off ghcr.io", func(t *testing.T) {
		e := newRegistryEnv(t)
		r := e.mustCreate(t, mirror("brew", "https://ghcr.io"))
		rec := e.do(http.MethodPatch, registriesPath+"/"+r.ID, "tok-admin", map[string]any{"upstream_url": publicUpstream})
		if rec.Code != http.StatusUnprocessableEntity {
			t.Fatalf("status %d, want 422: %s", rec.Code, rec.Body.String())
		}
		rec = e.do(http.MethodPatch, registriesPath+"/"+r.ID, "tok-admin", map[string]any{"upstream_url": "https://ghcr.io/"})
		if rec.Code != http.StatusOK {
			t.Fatalf("status %d, want 200: %s", rec.Code, rec.Body.String())
		}
	})

	t.Run("an npm registry may use the slug api", func(t *testing.T) {
		e := newRegistryEnv(t)
		e.mustCreate(t, map[string]any{"ecosystem": "npm", "kind": "mirror", "slug": "api", "upstream_url": publicUpstream})
	})
}
