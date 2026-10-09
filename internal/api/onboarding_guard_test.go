package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/session"
)

func TestOnboardingPostGuard(t *testing.T) {
	const base = "https://kurra.example.com"
	cases := []struct {
		name    string
		baseURL string
		headers map[string]string
		want    int
	}{
		{"console request", base, map[string]string{session.CSRFHeaderName: "1", "Content-Type": "application/json", "Origin": base}, http.StatusOK},
		{"no origin header", base, map[string]string{session.CSRFHeaderName: "1", "Content-Type": "application/json"}, http.StatusOK},
		{"json with charset", base, map[string]string{session.CSRFHeaderName: "1", "Content-Type": "application/json; charset=utf-8"}, http.StatusOK},
		{"no base url, same host", "", map[string]string{session.CSRFHeaderName: "1", "Content-Type": "application/json", "Origin": "http://example.com"}, http.StatusOK},
		{"cross-site text/plain form", base, map[string]string{"Content-Type": "text/plain", "Origin": "https://evil.example"}, http.StatusForbidden},
		{"missing csrf header", base, map[string]string{"Content-Type": "application/json", "Origin": base}, http.StatusForbidden},
		{"foreign origin", base, map[string]string{session.CSRFHeaderName: "1", "Content-Type": "application/json", "Origin": "https://evil.example"}, http.StatusForbidden},
		{"scheme downgrade", base, map[string]string{session.CSRFHeaderName: "1", "Content-Type": "application/json", "Origin": "http://kurra.example.com"}, http.StatusForbidden},
		{"no base url, foreign origin", "", map[string]string{session.CSRFHeaderName: "1", "Content-Type": "application/json", "Origin": "https://evil.example"}, http.StatusForbidden},
		{"not json", base, map[string]string{session.CSRFHeaderName: "1", "Content-Type": "text/plain"}, http.StatusUnsupportedMediaType},
		{"no content type", base, map[string]string{session.CSRFHeaderName: "1"}, http.StatusUnsupportedMediaType},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ran := false
			engine := gin.New()
			engine.POST("/p", onboardingPostGuard(Deps{BaseURL: tc.baseURL}), func(c *gin.Context) {
				ran = true
				c.Status(http.StatusOK)
			})
			req := httptest.NewRequest(http.MethodPost, "/p", strings.NewReader("{}"))
			req.Host = "example.com"
			for k, v := range tc.headers {
				req.Header.Set(k, v)
			}
			rec := httptest.NewRecorder()
			engine.ServeHTTP(rec, req)

			if rec.Code != tc.want {
				t.Fatalf("status = %d, want %d (body: %s)", rec.Code, tc.want, rec.Body.String())
			}
			if ran != (tc.want == http.StatusOK) {
				t.Fatalf("handler ran = %v for status %d", ran, tc.want)
			}
		})
	}
}
