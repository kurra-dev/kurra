package api

import (
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

// The stored credential goes to the repository's own scheme and host only:
// packages.json chooses the advisory URL.
func TestComposerAdvisories_CredentialStaysOnTheUpstreamOrigin(t *testing.T) {
	for apiURL, want := range map[string]bool{
		"https://packages.example.com/advisories": true,
		"/advisories":                                  true,
		"http://packages.example.com/advisories":       false,
		"https://packages.example.com:8443/advisories": false,
		"https://other.example.com/advisories":         false,
	} {
		t.Run(apiURL, func(t *testing.T) {
			var called string
			sent := false
			deps := composerTestDeps("https://packages.example.com", "11111111-1111-4111-8111-111111111111", nil)
			deps.Gateway.UpstreamCredentials = fixedCredentials{}
			deps.UpstreamHTTPClient = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
				body := `{"advisories":{}}`
				if r.URL.Path == "/packages.json" {
					body = `{"metadata-url":"/p2/%package%.json","security-advisories":{"metadata":true,"api-url":"` + apiURL + `"}}`
				} else {
					called, sent = r.URL.String(), r.Header.Get("Authorization") != ""
				}
				return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"application/json"}},
					Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
			})}
			rec := doComposerRequest(NewRouter(deps), http.MethodPost, "/composer/packagist/api/security-advisories/", url.Values{"packages[]": {"psr/log"}})
			if called == "" {
				t.Fatalf("the advisory API was not called: %d %s", rec.Code, rec.Body.String())
			}
			if sent != want {
				t.Errorf("credential sent to %s = %v, want %v", called, sent, want)
			}
		})
	}
}
