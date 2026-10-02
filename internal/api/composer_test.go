package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestComposerMetadata_RewriteFailureIs502 checks that packages.json and
// p2 documents kurra can't rewrite are a 502, never the raw upstream body
// (UP-CP-02): their metadata-url / dist.url would send Composer straight
// upstream.
func TestComposerMetadata_RewriteFailureIs502(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/packages.json":
			_, _ = w.Write([]byte(`{"metadata-url":"https://repo.packagist.org/p2/%package%.json"`))
		case "/p2/psr/log.json":
			_, _ = w.Write([]byte(`<html><a href="https://api.github.com/repos/php-fig/log/zipball/1.0.0">psr/log</a></html>`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer upstream.Close()
	router := composerAdvisoryTestRouter(upstream.URL, nil)

	for _, path := range []string{"/composer/packagist/packages.json", "/composer/packagist/p2/psr/log.json"} {
		t.Run(path, func(t *testing.T) {
			rec := doComposerRequest(router, http.MethodGet, path, nil)
			if rec.Code != http.StatusBadGateway {
				t.Fatalf("status = %d, want 502; body = %s", rec.Code, rec.Body.String())
			}
			for _, leak := range []string{"packagist.org", "api.github.com"} {
				if strings.Contains(rec.Body.String(), leak) {
					t.Fatalf("response leaked the upstream URL: %s", rec.Body.String())
				}
			}
		})
	}
}
