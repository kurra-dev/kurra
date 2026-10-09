package redact

import (
	"net/http"
	"strings"
	"testing"
)

func TestString(t *testing.T) {
	Reset()
	Register("kurra_supersecrettoken")
	tests := []struct{ name, in, mustNotContain string }{
		{"registered literal", "token is kurra_supersecrettoken here", "supersecret"},
		{"bearer", "Authorization: Bearer abc123def456", "abc123def456"},
		{"basic", "Authorization: Basic dXNlcjpwYXNz", "dXNlcjpwYXNz"},
		{"npmrc authToken", "//host/:_authToken=npm_abcdefghijkl", "npm_abcdefghijkl"},
		{"password pair", `password: "hunter2hunter2"`, "hunter2hunter2"},
		{"api key", "api_key=AKIA1234567890", "AKIA1234567890"},
		{"url userinfo", "https://user:s3cretpw@host/path", "s3cretpw"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := String(tt.in)
			if strings.Contains(got, tt.mustNotContain) {
				t.Fatalf("String(%q) = %q still contains the secret", tt.in, got)
			}
			if !strings.Contains(got, Mask) {
				t.Fatalf("String(%q) = %q has no mask", tt.in, got)
			}
		})
	}
	if got := String("GET /lodash 200"); got != "GET /lodash 200" {
		t.Fatalf("benign text changed: %q", got)
	}
}

func TestHeaders(t *testing.T) {
	Reset()
	h := http.Header{}
	h.Set("Authorization", "Bearer abcdef123456")
	h.Set("X-Api-Key", "k1k1k1k1k1")
	h.Set("User-Agent", "npm/11.0.0")
	got := Headers(h)
	if got["Authorization"] != Mask || got["X-Api-Key"] != Mask {
		t.Fatalf("sensitive headers not masked: %v", got)
	}
	if got["User-Agent"] != "npm/11.0.0" {
		t.Fatalf("User-Agent = %q", got["User-Agent"])
	}
}

func TestRegisterIgnoresShort(t *testing.T) {
	Reset()
	Register("ab")
	if got := String("abcabc"); got != "abcabc" {
		t.Fatalf("short secret was applied: %q", got)
	}
}
