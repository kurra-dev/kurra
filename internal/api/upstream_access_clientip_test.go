package api

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

type ipRecorder struct{ got net.IP }

func (r *ipRecorder) Allowed(_ context.Context, _ string, _ auth.Principal, ip net.IP) (bool, error) {
	r.got = ip
	return true, nil
}

func TestUpstreamAccess_UsesClientIP(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, tc := range []struct {
		name       string
		proxies    []string
		remoteAddr string
		headers    map[string]string
		want       string
	}{
		{"no trusted proxies ignores a spoofed header", nil, "203.0.113.9:4000",
			map[string]string{"X-Forwarded-For": "198.51.100.7"}, "203.0.113.9"},
		{"a trusted proxy's forwarded address is believed", []string{"203.0.113.0/24"}, "203.0.113.9:4000",
			map[string]string{"X-Forwarded-For": "198.51.100.7"}, "198.51.100.7"},
		{"an entry the client prepended is not believed", []string{"203.0.113.0/24"}, "203.0.113.9:4000",
			map[string]string{"X-Forwarded-For": "6.6.6.6, 198.51.100.7"}, "198.51.100.7"},
		{"an untrusted peer cannot set X-Real-IP", []string{"10.0.0.0/8"}, "203.0.113.9:4000",
			map[string]string{"X-Real-IP": "198.51.100.7"}, "203.0.113.9"},
		{"a trusted proxy's X-Real-IP is ignored", []string{"203.0.113.0/24"}, "203.0.113.9:4000",
			map[string]string{"X-Real-IP": "198.51.100.7"}, "203.0.113.9"},
		{"X-Real-IP does not override a trusted proxy's X-Forwarded-For", []string{"203.0.113.0/24"}, "203.0.113.9:4000",
			map[string]string{"X-Forwarded-For": "198.51.100.7", "X-Real-IP": "6.6.6.6"}, "198.51.100.7"},
		{"an unparsable peer address yields no address", nil, "not-an-address", nil, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := &ipRecorder{}
			deps := Deps{TrustedProxies: tc.proxies, UpstreamAccess: rec}
			engine := newEngine(deps)
			engine.GET("/x", func(c *gin.Context) {
				c.Set(principalContextKey, auth.Principal{TenantID: "t1", Role: tenancy.RoleAdmin})
			}, RequireUpstreamAccess(deps, "u1"), func(c *gin.Context) { c.String(http.StatusOK, "ok") })

			req := httptest.NewRequest(http.MethodGet, "/x", nil)
			req.RemoteAddr = tc.remoteAddr
			for k, v := range tc.headers {
				req.Header.Set(k, v)
			}
			w := httptest.NewRecorder()
			engine.ServeHTTP(w, req)
			if w.Code != http.StatusOK {
				t.Fatalf("status = %d", w.Code)
			}
			got := ""
			if rec.got != nil {
				got = rec.got.String()
			}
			if got != tc.want {
				t.Fatalf("checker saw %q, want %q", got, tc.want)
			}
		})
	}
}
