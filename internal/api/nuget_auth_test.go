package api

import (
	"net/http"
	"strings"
	"testing"
)

func TestNugetAuth(t *testing.T) {
	logs := captureLogs(t)
	engine := authTestEngine(withNugetAuth(authTestTokens(), nil))

	cases := []struct {
		name   string
		method string
		setup  func(*http.Request)
		want   int
	}{
		{"no credentials", http.MethodGet, nil, 401},
		{"bearer", http.MethodGet, func(r *http.Request) { r.Header.Set("Authorization", "Bearer kurra_secret") }, 200},
		{"basic after challenge", http.MethodGet, func(r *http.Request) { r.SetBasicAuth("u", "kurra_secret") }, 200},
		{"basic invalid", http.MethodGet, func(r *http.Request) { r.SetBasicAuth("u", "kurra_wrong") }, 401},
		{"api key on push", http.MethodPut, func(r *http.Request) { r.Header.Set("X-NuGet-ApiKey", "kurra_secret") }, 200},
		{"api key invalid on push", http.MethodPut, func(r *http.Request) { r.Header.Set("X-NuGet-ApiKey", "kurra_wrong") }, 401},
		{"api key ignored on read", http.MethodGet, func(r *http.Request) { r.Header.Set("X-NuGet-ApiKey", "kurra_secret") }, 401},
		{"api key and basic agree", http.MethodPut, func(r *http.Request) {
			r.Header.Set("X-NuGet-ApiKey", "kurra_secret")
			r.SetBasicAuth("u", "kurra_secret")
		}, 200},
		{"api key and basic differ", http.MethodPut, func(r *http.Request) {
			r.Header.Set("X-NuGet-ApiKey", "kurra_secret")
			r.SetBasicAuth("u", "kurra_wrong")
		}, 401},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := doAuthRequest(engine, tc.method, "/v3/index.json", tc.setup)
			if rec.Code != tc.want {
				t.Fatalf("status = %d, want %d", rec.Code, tc.want)
			}
			if tc.want == 401 {
				if got := rec.Header().Get("WWW-Authenticate"); got != `Basic realm="kurra"` {
					t.Fatalf("WWW-Authenticate = %q", got)
				}
				if strings.Contains(rec.Body.String(), "kurra_") {
					t.Fatal("response body echoes a token")
				}
			}
		})
	}
	if strings.Contains(logs.String(), "kurra_") {
		t.Fatal("token appeared in logs")
	}
}
