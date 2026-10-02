package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/kurra-dev/kurra/internal/registry"
)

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
	req.Host = "kurra.example"
	c := newTestContext(httptest.NewRecorder(), req)

	body := []byte(`{"dl":"https://static.crates.io/crates","api":"https://crates.io"}`)

	rewritten, err := rewriteCargoConfig(body, c)
	if err != nil {
		t.Fatalf("rewriteCargoConfig: %v", err)
	}
	got := string(rewritten)

	if !strings.Contains(got, `"dl":"http://kurra.example/cargo/api/v1/crates"`) {
		t.Fatalf("dl not rewritten as expected: %s", got)
	}
	if !strings.Contains(got, `"auth-required":true`) {
		t.Fatalf("auth-required not forced to true: %s", got)
	}
}

// TestRewriteCargoConfig_ApiAlwaysSelf pins UP-CARGO-03: cargo sends the
// kurra token to whatever host "api" names (publish, yank, owner,
// search), so it must never be left pointing at crates.io.
func TestRewriteCargoConfig_ApiAlwaysSelf(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/cargo/config.json", nil)
	req.Host = "kurra.example"
	c := newTestContext(httptest.NewRecorder(), req)

	body := []byte(`{"dl":"https://static.crates.io/crates","api":"https://crates.io"}`)

	rewritten, err := rewriteCargoConfig(body, c)
	if err != nil {
		t.Fatalf("rewriteCargoConfig: %v", err)
	}
	got := string(rewritten)
	if !strings.Contains(got, `"api":"http://kurra.example/cargo"`) {
		t.Fatalf("api should always be kurra's own base: %s", got)
	}
	if strings.Contains(got, "crates.io") {
		t.Fatalf("rewritten config still names crates.io: %s", got)
	}
}

// TestCargoWrite_NoPublishExtension_NotForwarded: with api pointing at
// kurra, an OSS build's publish attempt must stop at kurra.
func TestCargoWrite_NoPublishExtension_NotForwarded(t *testing.T) {
	router := NewRouter(Deps{Registry: registry.NewManager()})
	for _, method := range []string{http.MethodPut, http.MethodDelete} {
		req := httptest.NewRequest(method, "/cargo/api/v1/crates/new", nil)
		req.Header.Set("Authorization", "cg_sometoken")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusMethodNotAllowed {
			t.Fatalf("%s: status = %d, want 405", method, rec.Code)
		}
	}
}

func TestRewriteCargoConfig_InvalidJSON(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/cargo/config.json", nil)
	c := newTestContext(httptest.NewRecorder(), req)
	if _, err := rewriteCargoConfig([]byte("not json"), c); err == nil {
		t.Fatal("expected an error for invalid upstream JSON")
	}
}

// TestCargoConfigHandler_RewriteFailureIs502 checks that a config.json
// kurra can't rewrite is a 502, never the raw upstream body
// (UP-CARGO-02): its "dl"/"api" would send cargo straight upstream.
func TestCargoConfigHandler_RewriteFailureIs502(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"dl":"https://static.crates.io/crates","api":"https://crates.io"`))
	}))
	defer upstream.Close()
	prev := cargoIndexUpstream
	cargoIndexUpstream = upstream.URL
	defer func() { cargoIndexUpstream = prev }()

	rec := httptest.NewRecorder()
	c := newTestContext(rec, httptest.NewRequest(http.MethodGet, "/cargo/config.json", nil))
	callHandler(c, cargoConfigHandler)

	if rec.Code != http.StatusBadGateway {
		t.Fatalf("status = %d, want 502; body = %q", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "crates.io") {
		t.Fatalf("response leaked the upstream URL: %s", rec.Body.String())
	}
}

// TestCargoParseDownloadPath_RejectsTraversal is a regression test for
// the path-traversal fix (Finding 10, the 2026-09-22 security audit):
// Cut only splits on the *first* "/", so version could otherwise absorb
// extra "/"/".." segments that flow into a storage key.
func TestCargoParseDownloadPath_RejectsTraversal(t *testing.T) {
	cases := []struct {
		name        string
		path        string
		wantCrate   string
		wantVersion string
		wantOK      bool
	}{
		{"well-formed", "api/v1/crates/serde/1.0.0/download", "serde", "1.0.0", true},
		{"traversal absorbed into version", "api/v1/crates/foo/../../bar/download", "", "", false},
		{"traversal in crate", "api/v1/crates/../etc/1.0.0/download", "", "", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			crate, version, ok := cargoParseDownloadPath(tc.path)
			if ok != tc.wantOK {
				t.Fatalf("ok = %v, want %v (crate=%q version=%q)", ok, tc.wantOK, crate, version)
			}
			if ok && (crate != tc.wantCrate || version != tc.wantVersion) {
				t.Fatalf("got crate=%q version=%q, want crate=%q version=%q", crate, version, tc.wantCrate, tc.wantVersion)
			}
		})
	}
}

// TestCargoParseYankPath_RejectsTraversal is
// TestCargoParseDownloadPath_RejectsTraversal's yank/unyank sibling —
// same first-"/"-only Cut issue.
func TestCargoParseYankPath_RejectsTraversal(t *testing.T) {
	crate, version, ok := cargoParseYankPath("api/v1/crates/foo/../../bar/yank", "yank")
	if ok {
		t.Fatalf("expected traversal to be rejected, got crate=%q version=%q", crate, version)
	}
}
