package api

import (
	"bytes"
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/storage"
)

func TestSetStaleHeaders_CacheStatus(t *testing.T) {
	gin.SetMode(gin.TestMode)
	tests := []struct {
		name string
		res  cache.MetadataResponse
		want string
	}{
		{"upstream", cache.MetadataResponse{}, "LIVE"},
		{"fresh copy", cache.MetadataResponse{Source: cache.MetadataFresh, Age: time.Second}, "HIT"},
		{"revalidating", cache.MetadataResponse{Source: cache.MetadataRevalidating, Age: time.Minute}, "REVALIDATING"},
		{"stale", cache.MetadataResponse{Stale: true, Age: 5 * time.Second}, "STALE"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(rec)
			setStaleHeaders(c, tt.res)
			if got := rec.Header().Get(cacheStatusHeader); got != tt.want {
				t.Fatalf("%s = %q, want %q", cacheStatusHeader, got, tt.want)
			}
			if got := c.GetString(cacheStatusKey); got != tt.want {
				t.Fatalf("context status = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestRequestLogger_CacheStatus(t *testing.T) {
	gin.SetMode(gin.TestMode)
	var buf bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&buf, nil)))
	t.Cleanup(func() { slog.SetDefault(prev) })

	r := gin.New()
	r.Use(RequestLogger())
	r.GET("/hit", func(c *gin.Context) {
		setCacheStatus(c, "HIT")
		c.String(http.StatusOK, "ok")
	})
	r.GET("/none", func(c *gin.Context) { c.String(http.StatusOK, "ok") })

	rec := httptest.NewRecorder()
	req := httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/hit", nil)
	r.ServeHTTP(rec, req)
	if got := rec.Header().Get(cacheStatusHeader); got != "HIT" {
		t.Fatalf("header = %q, want HIT", got)
	}
	if !strings.Contains(buf.String(), `"cache_status":"HIT"`) {
		t.Fatalf("log line lacks cache_status: %s", buf.String())
	}

	buf.Reset()
	r.ServeHTTP(httptest.NewRecorder(), httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/none", nil))
	if strings.Contains(buf.String(), "cache_status") {
		t.Fatalf("unexpected cache_status: %s", buf.String())
	}
}

func TestWriteRedirect_CacheStatus(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, hit := range []bool{true, false} {
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/npm/m/x/-/x-1.0.0.tgz", nil)

		writeRedirect(c, Deps{}, auth.Principal{}, registry.Artifact{Ecosystem: "npm"}, cache.Delivery{
			Hit: hit, Redirect: &cache.PresignedHit{Presigned: storage.Presigned{URL: "https://storage.example/x?sig=1"}},
		})

		want := "MISS"
		if hit {
			want = "HIT"
		}
		if rec.Code != http.StatusTemporaryRedirect || rec.Header().Get(cacheStatusHeader) != want {
			t.Errorf("hit=%v: status %d, %s = %q, want 307 and %q", hit, rec.Code, cacheStatusHeader, rec.Header().Get(cacheStatusHeader), want)
		}
		if got := c.GetString(cacheStatusKey); got != want {
			t.Errorf("hit=%v: logged status %q, want %q", hit, got, want)
		}
	}
}
