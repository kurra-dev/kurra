package api

import (
	"bytes"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

func TestRewriteOrFail(t *testing.T) {
	gin.SetMode(gin.TestMode)
	upstream := []byte(`{"tarball":"https://registry.npmjs.org/x.tgz"}`)

	t.Run("success returns rewritten body and writes nothing", func(t *testing.T) {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodGet, "/npm/x", nil)

		out, ok := rewriteOrFail(c, "npm", upstream, func(b []byte) ([]byte, error) {
			return bytes.ReplaceAll(b, []byte("registry.npmjs.org"), []byte("kurra.test")), nil
		})
		if !ok || !strings.Contains(string(out), "kurra.test") {
			t.Fatalf("got %q, %v; want rewritten body, true", out, ok)
		}
		if c.Writer.Written() {
			t.Fatal("success path must leave the response to the caller")
		}
	})

	t.Run("failure is a 502 without the upstream body", func(t *testing.T) {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodGet, "/npm/x", nil)

		out, ok := rewriteOrFail(c, "npm", upstream, func([]byte) ([]byte, error) {
			return nil, errors.New("bad json")
		})
		if ok || out != nil {
			t.Fatalf("got %q, %v; want nil, false", out, ok)
		}
		if w.Code != http.StatusBadGateway {
			t.Fatalf("status = %d, want 502", w.Code)
		}
		if strings.Contains(w.Body.String(), "registry.npmjs.org") {
			t.Fatalf("response leaked the unrewritten upstream body: %q", w.Body.String())
		}
		if !c.IsAborted() {
			t.Fatal("failure must abort the handler chain")
		}
	})
}
