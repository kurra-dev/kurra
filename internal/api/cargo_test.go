package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestCargoIndexPath(t *testing.T) {
	cases := map[string]string{
		"a":      "1/a",
		"io":     "2/io",
		"foo":    "3/f/foo",
		"libc":   "li/bc/libc",
		"cfg-if": "cf/g-/cfg-if",
		"LibC":   "li/bc/libc", // always lowercased, regardless of input case
		"":       "",
	}
	for name, want := range cases {
		if got := cargoIndexPath(name); got != want {
			t.Errorf("cargoIndexPath(%q) = %q, want %q", name, got, want)
		}
	}
}

func TestCargoAuthToken(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/cargo/config.json", nil)
	if _, ok := cargoAuthToken(req); ok {
		t.Fatal("expected no token when Authorization header is absent")
	}

	req.Header.Set("Authorization", "cg_sometoken")
	token, ok := cargoAuthToken(req)
	if !ok || token != "cg_sometoken" {
		t.Fatalf("cargoAuthToken = %q, %v; want \"cg_sometoken\", true", token, ok)
	}

	// Cargo sends the raw token with no scheme prefix (RFC 3139) — unlike
	// bearerToken, a "Bearer " prefix should NOT be stripped here.
	req.Header.Set("Authorization", "Bearer cg_sometoken")
	if token, _ := cargoAuthToken(req); token != "Bearer cg_sometoken" {
		t.Fatalf("cargoAuthToken should return the header verbatim, got %q", token)
	}
}

func TestRewriteCargoConfig(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/cargo/config.json", nil)
	req.Host = "cachegate.example"
	c := newTestContext(httptest.NewRecorder(), req)

	body := []byte(`{"dl":"https://static.crates.io/crates","api":"https://crates.io"}`)

	rewritten, err := rewriteCargoConfig(body, c)
	if err != nil {
		t.Fatalf("rewriteCargoConfig: %v", err)
	}
	got := string(rewritten)

	if !strings.Contains(got, `"dl":"http://cachegate.example/cargo/api/v1/crates"`) {
		t.Fatalf("dl not rewritten as expected: %s", got)
	}
	if !strings.Contains(got, `"api":"https://crates.io"`) {
		t.Fatalf("api should be left pointing at the real crates.io: %s", got)
	}
	if !strings.Contains(got, `"auth-required":true`) {
		t.Fatalf("auth-required not forced to true: %s", got)
	}
}

func TestRewriteCargoConfig_InvalidJSON(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/cargo/config.json", nil)
	c := newTestContext(httptest.NewRecorder(), req)
	if _, err := rewriteCargoConfig([]byte("not json"), c); err == nil {
		t.Fatal("expected an error for invalid upstream JSON")
	}
}
