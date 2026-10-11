package api

import (
	"net/http"
	"strings"
	"testing"
)

func TestGoAuth_BearerAndBasic(t *testing.T) {
	logs := captureLogs(t)
	engine := authTestEngine(withGoAuth(authTestTokens(), nil))

	cases := []struct {
		name  string
		setup func(*http.Request)
		want  int
	}{
		{"no credentials", nil, 401},
		{"bearer (GOAUTH)", func(r *http.Request) { r.Header.Set("Authorization", "Bearer kurra_secret") }, 200},
		{"basic (netrc)", func(r *http.Request) { r.SetBasicAuth("anything", "kurra_secret") }, 200},
		{"bearer invalid", func(r *http.Request) { r.Header.Set("Authorization", "Bearer kurra_wrong") }, 401},
		{"basic invalid", func(r *http.Request) { r.SetBasicAuth("anything", "kurra_wrong") }, 401},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := doAuthRequest(engine, http.MethodGet, "/example.com/m/@v/list", tc.setup)
			if rec.Code != tc.want {
				t.Fatalf("status = %d, want %d", rec.Code, tc.want)
			}
			if strings.Contains(rec.Body.String(), "kurra_") {
				t.Fatal("response body echoes a token")
			}
		})
	}
	if strings.Contains(logs.String(), "kurra_") {
		t.Fatal("token appeared in logs")
	}
}
