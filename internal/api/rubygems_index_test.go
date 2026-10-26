package api

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/md5" //nolint:gosec // the compact index's ETag is the quoted MD5 of the body; not a security use
	"encoding/hex"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

// compactBody is a document large enough to be compressed, and compressible like the real one.
func compactBody() []byte {
	return []byte(strings.Repeat("rails 7.0.1,7.0.2,7.1.0 0123456789abcdef0123456789abcdef\n", 2000))
}

func serveIndex(t *testing.T, body []byte, header http.Header) *httptest.ResponseRecorder {
	t.Helper()
	gin.SetMode(gin.TestMode)
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/versions", nil)
	c.Request.Header = header
	ServeCompactIndex(c, "", body)
	c.Writer.WriteHeaderNow() // gin holds the status until the handler returns
	return rec
}

func gunzip(t *testing.T, b []byte) []byte {
	t.Helper()
	zr, err := gzip.NewReader(bytes.NewReader(b))
	if err != nil {
		t.Fatalf("not gzip: %v", err)
	}
	out, err := io.ReadAll(zr)
	if err != nil {
		t.Fatalf("gunzip: %v", err)
	}
	return out
}

// A client that accepts gzip gets the document compressed, with the validators of the document itself.
func TestServeCompactIndex_GzipWhenAccepted(t *testing.T) {
	body := compactBody()
	rec := serveIndex(t, body, http.Header{"Accept-Encoding": {"gzip, deflate"}})

	if rec.Code != http.StatusOK || rec.Header().Get("Content-Encoding") != "gzip" {
		t.Fatalf("status %d, Content-Encoding %q", rec.Code, rec.Header().Get("Content-Encoding"))
	}
	if !strings.Contains(rec.Header().Get("Vary"), "Accept-Encoding") {
		t.Fatalf("Vary = %q", rec.Header().Get("Vary"))
	}
	sum := md5.Sum(body) //nolint:gosec // see the import
	if want := `"` + hex.EncodeToString(sum[:]) + `"`; rec.Header().Get("ETag") != want {
		t.Fatalf("ETag = %q, want the MD5 of the document %q", rec.Header().Get("ETag"), want)
	}
	plain := serveIndex(t, body, nil)
	if rec.Header().Get("Repr-Digest") != plain.Header().Get("Repr-Digest") {
		t.Fatalf("Repr-Digest differs between codings: %q vs %q", rec.Header().Get("Repr-Digest"), plain.Header().Get("Repr-Digest"))
	}
	if got := gunzip(t, rec.Body.Bytes()); !bytes.Equal(got, body) {
		t.Fatalf("decoded document differs (%d bytes, want %d)", len(got), len(body))
	}
	if n, _ := strconv.Atoi(rec.Header().Get("Content-Length")); n != rec.Body.Len() || n >= len(body) {
		t.Fatalf("Content-Length %d, body %d, document %d", n, rec.Body.Len(), len(body))
	}
}

// Nothing is compressed for a client that does not ask, refuses gzip, asks for a range, or for a small document.
func TestServeCompactIndex_IdentityOtherwise(t *testing.T) {
	body := compactBody()
	for name, tc := range map[string]struct {
		body   []byte
		header http.Header
	}{
		"no Accept-Encoding": {body, nil},
		"identity only":      {body, http.Header{"Accept-Encoding": {"identity"}}},
		"gzip refused":       {body, http.Header{"Accept-Encoding": {"gzip;q=0"}}},
		"small document":     {[]byte("rails 7.0.1 abc\n"), http.Header{"Accept-Encoding": {"gzip"}}},
	} {
		rec := serveIndex(t, tc.body, tc.header)
		if rec.Header().Get("Content-Encoding") != "" || !bytes.Equal(rec.Body.Bytes(), tc.body) {
			t.Errorf("%s: Content-Encoding %q, %d bytes", name, rec.Header().Get("Content-Encoding"), rec.Body.Len())
		}
	}

	rec := serveIndex(t, body, http.Header{"Accept-Encoding": {"gzip"}, "Range": {"bytes=100-199"}})
	if rec.Code != http.StatusPartialContent || rec.Header().Get("Content-Encoding") != "" || !bytes.Equal(rec.Body.Bytes(), body[100:200]) {
		t.Fatalf("range: status %d, Content-Encoding %q, %d bytes", rec.Code, rec.Header().Get("Content-Encoding"), rec.Body.Len())
	}
}

// A conditional request for a document the client already has is a 304 whatever coding it would get.
func TestServeCompactIndex_NotModifiedUnderGzip(t *testing.T) {
	body := compactBody()
	etag := serveIndex(t, body, nil).Header().Get("ETag")
	rec := serveIndex(t, body, http.Header{"Accept-Encoding": {"gzip"}, "If-None-Match": {etag}})
	if rec.Code != http.StatusNotModified || rec.Body.Len() != 0 || rec.Header().Get("Content-Encoding") != "" {
		t.Fatalf("status %d, %d bytes, Content-Encoding %q", rec.Code, rec.Body.Len(), rec.Header().Get("Content-Encoding"))
	}
}

// A document is compressed once, not on every request, and the memory stays bounded.
func TestGzipMemo_CompressesOncePerDocumentAndStaysBounded(t *testing.T) {
	m := &gzipMemo{gz: map[[32]byte][]byte{}}
	body := compactBody()
	sum := [32]byte{1}
	first := m.get(sum, body)
	if again := m.get(sum, body); &again[0] != &first[0] {
		t.Fatal("the document was compressed again")
	}
	for i := range 2 * compactIndexGzipKeep {
		m.get([32]byte{2, byte(i)}, body)
	}
	if len(m.gz) > compactIndexGzipKeep || len(m.keys) > compactIndexGzipKeep {
		t.Fatalf("%d documents kept, limit %d", len(m.gz), compactIndexGzipKeep)
	}
}

func TestAcceptsGzip(t *testing.T) {
	for header, want := range map[string]bool{
		"":                                  false,
		"gzip":                              true,
		"GZIP":                              true,
		"deflate, gzip;q=0.5":               true,
		"gzip;q=1.0,deflate;q=0.6,identity": true,
		"gzip; q=0":                         false,
		"gzip;q=0.0":                        false,
		"identity":                          false,
		"br":                                false,
	} {
		if got := acceptsGzip(header); got != want {
			t.Errorf("acceptsGzip(%q) = %v, want %v", header, got, want)
		}
	}
}
