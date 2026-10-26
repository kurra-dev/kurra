package api

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
)

// requestLine runs one request through RequestLogger and AbortConnection, in the order the routers use them, and
// returns the "http request" line it logged. A handler that aborts the connection ends the request with a panic,
// which the test absorbs like net/http does.
func requestLine(t *testing.T, handler gin.HandlerFunc, header http.Header) map[string]any {
	t.Helper()
	gin.SetMode(gin.TestMode)
	var buf bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&buf, nil)))
	t.Cleanup(func() { slog.SetDefault(prev) })

	r := gin.New()
	r.Use(RequestLogger(), AbortConnection(), gin.Recovery())
	r.GET("/blob", handler)

	req := httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/blob", nil)
	req.Header = header
	func() {
		defer func() {
			if v := recover(); v != nil && v != http.ErrAbortHandler {
				panic(v)
			}
		}()
		r.ServeHTTP(httptest.NewRecorder(), req)
	}()

	var line map[string]any
	if err := json.Unmarshal(buf.Bytes(), &line); err != nil {
		t.Fatalf("no single log line (%v): %q", err, buf.String())
	}
	return line
}

func TestRequestLogger_BytesAndRange(t *testing.T) {
	line := requestLine(t, func(c *gin.Context) { c.String(http.StatusPartialContent, "hello") },
		http.Header{"Range": {"bytes=10-"}, "Authorization": {"Bearer secret"}})

	if line["level"] != "INFO" || line["status"] != float64(http.StatusPartialContent) {
		t.Fatalf("line = %v", line)
	}
	if line["bytes"] != float64(5) {
		t.Fatalf("bytes = %v, want 5", line["bytes"])
	}
	if line["range"] != "bytes=10-" {
		t.Fatalf("range = %v", line["range"])
	}
	if _, ok := line["aborted"]; ok {
		t.Fatalf("a completed response is marked aborted: %v", line)
	}
	for k, v := range line {
		if s, _ := v.(string); s == "Bearer secret" {
			t.Fatalf("%s carries the Authorization header", k)
		}
	}
}

func TestRequestLogger_NoRangeNoBytes(t *testing.T) {
	line := requestLine(t, func(c *gin.Context) { c.Status(http.StatusNoContent) }, nil)

	if _, ok := line["range"]; ok {
		t.Fatalf("range logged without a Range header: %v", line)
	}
	if line["bytes"] != float64(0) {
		t.Fatalf("bytes = %v, want 0", line["bytes"])
	}
}

// An aborted connection is the request that must not go missing: it is logged at warn level with what was sent.
func TestRequestLogger_AbortedConnectionIsLogged(t *testing.T) {
	line := requestLine(t, func(c *gin.Context) {
		_, _ = c.Writer.WriteString("partial body")
		abortConnection(c)
	}, nil)

	if line["aborted"] != true || line["level"] != "WARN" {
		t.Fatalf("aborted request not logged as aborted: %v", line)
	}
	if line["bytes"] != float64(len("partial body")) {
		t.Fatalf("bytes = %v, want %d", line["bytes"], len("partial body"))
	}
	if line["msg"] != "http request" {
		t.Fatalf("msg = %v", line["msg"])
	}
}
