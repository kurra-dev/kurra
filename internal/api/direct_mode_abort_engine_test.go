package api

import (
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/settings"
)

// The direct-mode abort must reach the client through the middleware the
// real router installs: gin.Recovery treats http.ErrAbortHandler as a broken
// pipe and returns normally, so net/http would complete the response.
func TestCargoDownload_DirectModeMismatchAbortsThroughTheEngine(t *testing.T) {
	sum := sha256.Sum256([]byte("genuine crate"))
	tampered := []byte("tampered crate")
	deps, _, mirror := cargoIntegrityFixture(t, hex.EncodeToString(sum[:]), tampered)
	deps.Gateway.Settings = fakeSettingsResolver{settings: map[string]any{settings.KeyFetchMode: "direct"}}

	gin.SetMode(gin.TestMode)
	engine := gin.New()
	engine.Use(AbortConnection(), gin.Recovery())
	engine.GET("/cargo/*path", func(c *gin.Context) {
		withTestPrincipal(c)
		c.Set(registryContextKey, mirror)
		c.Params = gin.Params{{Key: "path", Value: "/api/v1/crates/foo/1.0.0/download"}}
		cargoHandler(deps)(c)
	})
	srv := httptest.NewServer(engine)
	t.Cleanup(srv.Close)

	resp, err := http.Get(srv.URL + "/cargo/x")
	if err != nil {
		return
	}
	defer resp.Body.Close()
	body, readErr := io.ReadAll(resp.Body)
	if readErr == nil && resp.StatusCode == http.StatusOK && string(body) == string(tampered) {
		t.Fatalf("client received a complete 200 with bytes that failed the cksum check (body=%q)", body)
	}
}
