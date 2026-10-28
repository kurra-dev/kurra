package api

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
)

var testLastModified = time.Date(2026, 10, 1, 12, 0, 0, 0, time.UTC)

func conditionalEngine(handler gin.HandlerFunc) *gin.Engine {
	gin.SetMode(gin.TestMode)
	e := gin.New()
	e.GET("/doc", handler)
	e.HEAD("/doc", handler)
	return e
}

func doConditional(e *gin.Engine, method string, headers map[string]string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, "/doc", nil)
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	e.ServeHTTP(w, req)
	return w
}

func TestServeBuffered(t *testing.T) {
	v := responseValidators{ETag: "abc123", LastModified: testLastModified}
	e := conditionalEngine(func(c *gin.Context) {
		serveBuffered(c, "application/json", v, []byte(`{"name":"left-pad"}`))
	})
	lm := testLastModified.Format(http.TimeFormat)

	tests := []struct {
		name     string
		method   string
		headers  map[string]string
		wantCode int
		wantBody string
	}{
		{"plain GET", http.MethodGet, nil, http.StatusOK, `{"name":"left-pad"}`},
		{"If-None-Match match", http.MethodGet, map[string]string{"If-None-Match": `"abc123"`}, http.StatusNotModified, ""},
		{"If-None-Match weak match", http.MethodGet, map[string]string{"If-None-Match": `W/"abc123"`}, http.StatusNotModified, ""},
		{"If-None-Match miss", http.MethodGet, map[string]string{"If-None-Match": `"other"`}, http.StatusOK, `{"name":"left-pad"}`},
		{"If-Modified-Since current", http.MethodGet, map[string]string{"If-Modified-Since": lm}, http.StatusNotModified, ""},
		{"If-Modified-Since older", http.MethodGet, map[string]string{"If-Modified-Since": testLastModified.Add(-time.Hour).Format(http.TimeFormat)}, http.StatusOK, `{"name":"left-pad"}`},
		{"HEAD", http.MethodHead, nil, http.StatusOK, ""},
		{"Range", http.MethodGet, map[string]string{"Range": "bytes=2-5"}, http.StatusPartialContent, `name`},
		{"Range unsatisfiable", http.MethodGet, map[string]string{"Range": "bytes=500-"}, http.StatusRequestedRangeNotSatisfiable, ""},
		{"zero suffix Range unsatisfiable", http.MethodGet, map[string]string{"Range": "bytes=-0"}, http.StatusRequestedRangeNotSatisfiable, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := doConditional(e, tt.method, tt.headers)
			if w.Code != tt.wantCode {
				t.Fatalf("status = %d, want %d", w.Code, tt.wantCode)
			}
			if tt.wantCode != http.StatusRequestedRangeNotSatisfiable && w.Body.String() != tt.wantBody {
				t.Fatalf("body = %q, want %q", w.Body.String(), tt.wantBody)
			}
			if tt.wantCode == http.StatusRequestedRangeNotSatisfiable {
				return
			}
			if got := w.Header().Get("ETag"); got != `"abc123"` {
				t.Errorf("ETag = %q, want quoted", got)
			}
			// net/http drops Last-Modified from a 304 that carries an ETag.
			if got := w.Header().Get("Last-Modified"); tt.wantCode != http.StatusNotModified && got != lm {
				t.Errorf("Last-Modified = %q, want %q", got, lm)
			}
		})
	}

	if got := doConditional(e, http.MethodHead, nil).Header().Get("Content-Length"); got != "19" {
		t.Errorf("HEAD Content-Length = %q, want 19", got)
	}
	if got := doConditional(e, http.MethodGet, nil).Header().Get("Content-Type"); got != "application/json" {
		t.Errorf("Content-Type = %q, want application/json", got)
	}
}

func TestWriteNotModified(t *testing.T) {
	lm := testLastModified.Format(http.TimeFormat)
	tests := []struct {
		name    string
		v       responseValidators
		method  string
		headers map[string]string
		want    bool
	}{
		{"no conditions", responseValidators{ETag: `"e1"`}, http.MethodGet, nil, false},
		{"etag match", responseValidators{ETag: `"e1"`}, http.MethodGet, map[string]string{"If-None-Match": `"e0", "e1"`}, true},
		{"bare etag match", responseValidators{ETag: "e1"}, http.MethodGet, map[string]string{"If-None-Match": `"e1"`}, true},
		{"weak etag match", responseValidators{ETag: `W/"e1"`}, http.MethodHead, map[string]string{"If-None-Match": `"e1"`}, true},
		{"star matches existing", responseValidators{ETag: `"e1"`}, http.MethodGet, map[string]string{"If-None-Match": "*"}, true},
		{"etag miss ignores If-Modified-Since", responseValidators{ETag: `"e1"`, LastModified: testLastModified}, http.MethodGet, map[string]string{"If-None-Match": `"e2"`, "If-Modified-Since": lm}, false},
		{"no etag never matches", responseValidators{}, http.MethodGet, map[string]string{"If-None-Match": `"e1"`}, false},
		{"modified since equal", responseValidators{LastModified: testLastModified.Add(500 * time.Millisecond)}, http.MethodGet, map[string]string{"If-Modified-Since": lm}, true},
		{"modified after", responseValidators{LastModified: testLastModified.Add(time.Hour)}, http.MethodGet, map[string]string{"If-Modified-Since": lm}, false},
		{"bad date", responseValidators{LastModified: testLastModified}, http.MethodGet, map[string]string{"If-Modified-Since": "yesterday"}, false},
		{"POST ignored", responseValidators{ETag: `"e1"`}, http.MethodPost, map[string]string{"If-None-Match": `"e1"`}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gin.SetMode(gin.TestMode)
			w := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(w)
			c.Request = httptest.NewRequest(tt.method, "/doc", nil)
			for k, v := range tt.headers {
				c.Request.Header.Set(k, v)
			}
			if got := writeNotModified(c, tt.v); got != tt.want {
				t.Fatalf("writeNotModified = %v, want %v", got, tt.want)
			}
			if tt.want && w.Code != http.StatusNotModified {
				t.Fatalf("status = %d, want 304", w.Code)
			}
			if !tt.want && c.Writer.Written() {
				t.Fatal("no match must leave the response to the caller")
			}
			if tt.v.ETag != "" && w.Header().Get("ETag") != quoteETag(tt.v.ETag) {
				t.Errorf("ETag header = %q", w.Header().Get("ETag"))
			}
		})
	}
}
