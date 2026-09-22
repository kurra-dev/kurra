package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/auth"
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

	rewritten, err := rewriteCargoConfig(body, c, Deps{})
	if err != nil {
		t.Fatalf("rewriteCargoConfig: %v", err)
	}
	got := string(rewritten)

	if !strings.Contains(got, `"dl":"http://kurra.example/cargo/api/v1/crates"`) {
		t.Fatalf("dl not rewritten as expected: %s", got)
	}
	if !strings.Contains(got, `"api":"https://crates.io"`) {
		t.Fatalf("api should be left pointing at the real crates.io when publish isn't configured: %s", got)
	}
	if !strings.Contains(got, `"auth-required":true`) {
		t.Fatalf("auth-required not forced to true: %s", got)
	}
}

func TestRewriteCargoConfig_ApiRewrittenWhenPublishConfigured(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/cargo/config.json", nil)
	req.Host = "kurra.example"
	c := newTestContext(httptest.NewRecorder(), req)

	body := []byte(`{"dl":"https://static.crates.io/crates","api":"https://crates.io"}`)

	// A fake CargoPublish extension is enough here — rewriteCargoConfig
	// only ever checks deps.CargoPublish != nil, never calls it.
	rewritten, err := rewriteCargoConfig(body, c, Deps{CargoPublish: fakeCargoPublishExtension{}})
	if err != nil {
		t.Fatalf("rewriteCargoConfig: %v", err)
	}
	got := string(rewritten)
	if !strings.Contains(got, `"api":"http://kurra.example/cargo"`) {
		t.Fatalf("api should be rewritten to kurra's own base when publish is configured: %s", got)
	}
}

// fakeCargoPublishExtension is a nil-method stub — only used to give
// Deps.CargoPublish a non-nil value in TestRewriteCargoConfig_
// ApiRewrittenWhenPublishConfigured above, which never actually calls
// any of these.
type fakeCargoPublishExtension struct{}

func (fakeCargoPublishExtension) ServeIndex(c *gin.Context, principal auth.Principal, name string) bool {
	return false
}
func (fakeCargoPublishExtension) ServeDownload(c *gin.Context, principal auth.Principal, name, version string) bool {
	return false
}
func (fakeCargoPublishExtension) HandlePublish(c *gin.Context)                       {}
func (fakeCargoPublishExtension) HandleYank(c *gin.Context, crate, version string)   {}
func (fakeCargoPublishExtension) HandleUnyank(c *gin.Context, crate, version string) {}
func (fakeCargoPublishExtension) HandleOwnersGet(c *gin.Context, crate string)       {}
func (fakeCargoPublishExtension) HandleOwnersMutate(c *gin.Context, crate string)    {}

func TestRewriteCargoConfig_InvalidJSON(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/cargo/config.json", nil)
	c := newTestContext(httptest.NewRecorder(), req)
	if _, err := rewriteCargoConfig([]byte("not json"), c, Deps{}); err == nil {
		t.Fatal("expected an error for invalid upstream JSON")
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
