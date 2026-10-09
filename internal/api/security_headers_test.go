package api

import (
	"crypto/sha256"
	"crypto/tls"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/gin-gonic/gin"
)

func TestSecurityHeaders(t *testing.T) {
	gin.SetMode(gin.TestMode)
	engine := gin.New()
	engine.Use(SecurityHeaders(false))
	engine.GET("/x", func(c *gin.Context) { c.String(http.StatusOK, "ok") })
	engine.GET("/page", func(c *gin.Context) {
		c.Header("Content-Security-Policy", "default-src 'self'")
		c.String(http.StatusOK, "ok")
	})

	do := func(path string, mutate func(*http.Request)) http.Header {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		if mutate != nil {
			mutate(req)
		}
		rec := httptest.NewRecorder()
		engine.ServeHTTP(rec, req)
		return rec.Header()
	}

	h := do("/x", nil)
	for k, want := range map[string]string{
		"X-Content-Type-Options":  "nosniff",
		"X-Frame-Options":         "DENY",
		"Referrer-Policy":         "strict-origin-when-cross-origin",
		"Content-Security-Policy": apiCSP,
	} {
		if got := h.Get(k); got != want {
			t.Errorf("%s = %q, want %q", k, got, want)
		}
	}
	if got := h.Get("Strict-Transport-Security"); got != "" {
		t.Errorf("HSTS over plain HTTP = %q", got)
	}

	h = do("/x", func(r *http.Request) { r.Header.Set("X-Forwarded-Proto", "https") })
	if got := h.Get("Strict-Transport-Security"); got != "" {
		t.Errorf("HSTS trusted X-Forwarded-Proto: %q", got)
	}
	h = do("/x", func(r *http.Request) { r.TLS = &tls.ConnectionState{} })
	if got := h.Get("Strict-Transport-Security"); got == "" {
		t.Error("no HSTS over TLS")
	}

	h = do("/page", nil)
	if got := h.Values("Content-Security-Policy"); len(got) != 1 || got[0] != "default-src 'self'" {
		t.Errorf("handler CSP = %q, want only the handler's", got)
	}
}

// Behind a proxy that ends TLS the connection is plain HTTP; a base URL that
// says https is what tells kurra to send HSTS, not a request header.
func TestSecurityHeaders_HSTSFollowsAnHTTPSBaseURL(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for base, want := range map[string]bool{
		"https://kurra.example.com": true,
		"HTTPS://kurra.example.com": true,
		"http://kurra.example.com":  false,
		"":                          false,
	} {
		deps := Deps{BaseURL: base}
		engine := gin.New()
		engine.Use(SecurityHeaders(httpsBase(deps)))
		engine.GET("/x", func(c *gin.Context) { c.String(http.StatusOK, "ok") })
		rec := httptest.NewRecorder()
		engine.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/x", nil))
		if got := rec.Header().Get("Strict-Transport-Security") != ""; got != want {
			t.Errorf("base URL %q: HSTS sent = %v, want %v", base, got, want)
		}
	}
}

// Only the proxies named are believed about a client's address.
func TestNewEngine_TrustsOnlyNamedProxies(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for name, tc := range map[string]struct {
		trusted []string
		peer    string
		want    string
	}{
		"no proxies named: the forwarded address is ignored": {nil, "203.0.113.9:4000", "203.0.113.9"},
		"a named proxy is believed":                          {[]string{"10.0.0.0/8"}, "10.1.2.3:4000", "198.51.100.7"},
		"an unnamed peer is not":                             {[]string{"10.0.0.0/8"}, "203.0.113.9:4000", "203.0.113.9"},
	} {
		engine := newEngine(Deps{TrustedProxies: tc.trusted})
		var got string
		engine.GET("/x", func(c *gin.Context) { got = c.ClientIP(); c.Status(http.StatusNoContent) })
		req := httptest.NewRequest(http.MethodGet, "/x", nil)
		req.RemoteAddr = tc.peer
		req.Header.Set("X-Forwarded-For", "198.51.100.7")
		engine.ServeHTTP(httptest.NewRecorder(), req)
		if got != tc.want {
			t.Errorf("%s: ClientIP = %q, want %q", name, got, tc.want)
		}
	}
}

func TestSPAServesHashedCSP(t *testing.T) {
	gin.SetMode(gin.TestMode)
	script := "(function(){})();"
	index := `<html><head><script>` + script + `</script><script type="module" src="/dashboard/assets/a.js"></script></head></html>`
	engine := gin.New()
	engine.Use(SecurityHeaders(false))
	registerSPARoutes(engine, fstest.MapFS{"index.html": {Data: []byte(index)}})

	rec := httptest.NewRecorder()
	engine.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/dashboard/upstreams", nil))
	vals := rec.Header().Values("Content-Security-Policy")
	if len(vals) != 1 {
		t.Fatalf("CSP headers = %q", vals)
	}
	sum := sha256.Sum256([]byte(script))
	for _, want := range []string{
		"script-src 'self' 'sha256-" + base64.StdEncoding.EncodeToString(sum[:]) + "'",
		"connect-src 'self'", "frame-ancestors 'none'", "base-uri 'none'", "img-src 'self' data: https:",
	} {
		if !strings.Contains(vals[0], want) {
			t.Errorf("CSP %q lacks %q", vals[0], want)
		}
	}
	if strings.Contains(vals[0], "script-src 'self' 'unsafe-inline'") {
		t.Error("scripts allowed inline")
	}
}
