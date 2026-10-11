package api

import (
	"net/http"
	"testing"
)

func TestRubygemsAuthToken(t *testing.T) {
	cases := []struct {
		name   string
		header func(*http.Request)
		want   string
		ok     bool
	}{
		{"raw api key (gem push/yank)", func(r *http.Request) { r.Header.Set("Authorization", "kurra_abc") }, "kurra_abc", true},
		{"basic password (bundler)", func(r *http.Request) { r.SetBasicAuth("x", "kurra_abc") }, "kurra_abc", true},
		{"basic token as the user name (bundle config TOKEN, https://TOKEN@host)", func(r *http.Request) { r.SetBasicAuth("kurra_abc", "") }, "kurra_abc", true},
		{"bearer prefix kept in a stored key", func(r *http.Request) { r.Header.Set("Authorization", "Bearer kurra_abc") }, "kurra_abc", true},
		{"bearer in another case", func(r *http.Request) { r.Header.Set("Authorization", "bearer kurra_abc") }, "kurra_abc", true},
		{"bearer without a token", func(r *http.Request) { r.Header.Set("Authorization", "Bearer ") }, "", false},
		{"empty basic", func(r *http.Request) { r.SetBasicAuth("", "") }, "", false},
		{"none", func(r *http.Request) {}, "", false},
	}
	for _, tc := range cases {
		req, _ := http.NewRequest(http.MethodGet, "/rubygems/rubygems/versions", nil)
		tc.header(req)
		got, ok := rubygemsAuthToken(req)
		if got != tc.want || ok != tc.ok {
			t.Errorf("%s: rubygemsAuthToken = (%q, %v), want (%q, %v)", tc.name, got, ok, tc.want, tc.ok)
		}
	}
}
