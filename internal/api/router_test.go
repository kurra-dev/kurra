package api

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/registry"
)

// TestRouter_StaticVsWildcardPriority guards gin's route tree against a
// regression on the places this package registers a literal-prefix route
// alongside a param/catch-all route under the same parent segment (nuget's
// literal "index.json" vs. its :version param one level under :id;
// terraform's literal "archive" segment vs. :namespace). gin resolves
// these the way stdlib's net/http.ServeMux did — preferring the more
// specific match — but, unlike stdlib, it only does so reliably when the
// param/catch-all sibling is registered *before* its static sibling under
// the same parent (verified empirically against gin v1.12.0's tree;
// router.go's registration order for these pairs is deliberate, not
// incidental — see its inline comments).
//
// Deliberately sends no Authorization header and asserts 401, not "not
// 404": every route here sits behind a with*Auth middleware that only
// ever runs once the route itself has matched, so a 401 unambiguously
// proves routing succeeded — unlike a bare "not 404" check, which
// wouldn't distinguish an unmatched route from a matched one whose
// handler legitimately 404s further down (e.g. an unregistered
// ecosystem adapter in a minimal test registry.Manager).
func TestRouter_StaticVsWildcardPriority(t *testing.T) {
	// A resolver makes the registry-addressed routes register; auth runs
	// before it, so it is never called.
	deps := Deps{Registry: registry.NewManager(), RegistryResolver: registries.NewResolver(nil)}
	router := NewRouter(deps)

	cases := []struct {
		name   string
		method string
		path   string
	}{
		{"nuget static index.json beats :version param", http.MethodGet, "/nuget/main/v3-flatcontainer/foo/index.json"},
		{"nuget :version param still matches", http.MethodGet, "/nuget/main/v3-flatcontainer/foo/1.0.0/foo.1.0.0.nupkg"},
		{"nuget registration index", http.MethodGet, "/nuget/main/v3/registration/foo/index.json"},
		{"nuget registration page", http.MethodGet, "/nuget/main/v3/registration/foo/page/1.0.0/2.0.0.json"},
		{"nuget registration leaf", http.MethodGet, "/nuget/main/v3/registration-semver2/foo/1.0.0.json"},
		{"nuget push with a trailing slash", http.MethodPut, "/nuget/main/v3/push/"},
		{"nuget push without one", http.MethodPut, "/nuget/main/v3/push"},
		{"nuget unlist", http.MethodDelete, "/nuget/main/v3/push/foo/1.0.0"},
		{"nuget relist", http.MethodPost, "/nuget/main/v3/push/foo/1.0.0"},
		{"terraform static archive segment beats :namespace", http.MethodGet, "/terraform/providers/v1/archive/hashicorp/random/1.0.0/linux/amd64/enc"},
		{"terraform :namespace param still matches", http.MethodGet, "/terraform/providers/v1/hashicorp/random/versions"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(tc.method, tc.path, nil)
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, req)

			if rec.Code == http.StatusNotFound {
				t.Fatalf("path %q was not routed at all (404) — static/param route conflict", tc.path)
			}
			if rec.Code != http.StatusUnauthorized {
				t.Fatalf("path %q: status = %d, want 401 (routed, rejected by auth for lacking a token)", tc.path, rec.Code)
			}
		})
	}
}
