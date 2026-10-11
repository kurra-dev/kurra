package api

import (
	"net/http"
	"testing"
)

// A 401 names the Basic scheme: the go command sends its netrc credentials
// after such a challenge.
func TestGoAuth_UnauthorizedChallenges(t *testing.T) {
	engine := authTestEngine(withGoAuth(authTestTokens(), nil))
	for name, setup := range map[string]func(*http.Request){
		"no credentials": nil,
		"bad bearer":     func(r *http.Request) { r.Header.Set("Authorization", "Bearer kurra_wrong") },
		"bad basic":      func(r *http.Request) { r.SetBasicAuth("anything", "kurra_wrong") },
	} {
		t.Run(name, func(t *testing.T) {
			rec := doAuthRequest(engine, http.MethodGet, "/example.com/m/@v/list", setup)
			if rec.Code != http.StatusUnauthorized {
				t.Fatalf("status = %d, want 401", rec.Code)
			}
			if got := rec.Header().Get("WWW-Authenticate"); got != `Basic realm="kurra"` {
				t.Errorf("WWW-Authenticate = %q", got)
			}
		})
	}
}
