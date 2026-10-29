package api

import (
	"bytes"
	"compress/gzip"
	"crypto/md5" //nolint:gosec // the compact index's ETag is the quoted MD5 of the body; not a security use
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
)

// compactIndexGzipMin is the smallest document worth compressing: the `versions`
// document runs to tens of megabytes, a gem's info document to a few kilobytes.
const compactIndexGzipMin = 16 << 10

// compactIndexGzipKeep is how many compressed documents are remembered. A
// document is compressed once per change upstream, not once per request.
const compactIndexGzipKeep = 4

// gzipMemo remembers the gzip form of the last few compact-index documents,
// keyed by the SHA-256 of the document.
type gzipMemo struct {
	mu   sync.Mutex
	keys [][sha256.Size]byte // oldest first
	gz   map[[sha256.Size]byte][]byte
}

var compactIndexGzip = &gzipMemo{gz: map[[sha256.Size]byte][]byte{}}

// get returns the gzip form of body, whose SHA-256 is sum.
func (m *gzipMemo) get(sum [sha256.Size]byte, body []byte) []byte {
	m.mu.Lock()
	if gz, ok := m.gz[sum]; ok {
		m.mu.Unlock()
		return gz
	}
	m.mu.Unlock()

	gz := gzipCompactIndex(body)

	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.gz[sum]; !ok {
		if len(m.keys) >= compactIndexGzipKeep {
			delete(m.gz, m.keys[0])
			m.keys = m.keys[1:]
		}
		m.keys = append(m.keys, sum)
		m.gz[sum] = gz
	}
	return gz
}

func gzipCompactIndex(body []byte) []byte {
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	_, _ = zw.Write(body) // a bytes.Buffer does not fail
	_ = zw.Close()
	return buf.Bytes()
}

// acceptsGzip reports whether an Accept-Encoding header allows gzip.
func acceptsGzip(header string) bool {
	for _, part := range strings.Split(header, ",") {
		coding, params, _ := strings.Cut(strings.TrimSpace(part), ";")
		if !strings.EqualFold(strings.TrimSpace(coding), "gzip") {
			continue
		}
		q := strings.ReplaceAll(strings.ToLower(params), " ", "")
		return q != "q=0" && q != "q=0.0" && q != "q=0.00" && q != "q=0.000"
	}
	return false
}

// ServeCompactIndex writes a compact-index document (versions, names or one
// gem's info) the way Bundler needs it: an ETag that is the quoted MD5 of the
// whole body (Bundler 2.4 checks the file it assembled against it), a
// Repr-Digest of the whole body that newer Bundlers verify an appended range
// against, and Range support, since Bundler asks for only what it lacks and
// falls back to the whole document when the digest does not match. A
// conditional request is a 304 and HEAD answers the headers. The validators
// belong to the document, not to its coding.
//
// A document of at least compactIndexGzipMin is sent gzipped to a client that
// accepts it, a third of the size for the `versions` document, so the pod is
// done with it sooner and a pod's drain window is less likely to cut it. A cut
// body still fails Bundler, which cannot resume a full fetch. A Range request
// is answered in identity, as Bundler asks for it: the offsets are the
// document's.
// https://guides.rubygems.org/rubygems-org-compact-index-api/
func ServeCompactIndex(c *gin.Context, contentType string, body []byte) {
	md5sum := md5.Sum(body) //nolint:gosec // see the import // nosemgrep: go.lang.security.audit.crypto.use_of_weak_crypto.use-of-md5
	sha := sha256.Sum256(body)
	serveCompactIndex(c, contentType, body, md5sum, sha, func() []byte { return compactIndexGzip.get(sha, body) })
}

// CompactIndexDoc is a compact-index document that is served many times
// unchanged, with what serving it needs computed once: its digests when it
// is made, its gzip form when a client first accepts it.
type CompactIndexDoc struct {
	body   []byte
	md5sum [md5.Size]byte
	sha    [sha256.Size]byte
	gzOnce sync.Once
	gz     []byte
}

// NewCompactIndexDoc digests body, which must not change afterwards.
func NewCompactIndexDoc(body []byte) *CompactIndexDoc {
	return &CompactIndexDoc{
		body:   body,
		md5sum: md5.Sum(body), //nolint:gosec // see the import // nosemgrep: go.lang.security.audit.crypto.use_of_weak_crypto.use-of-md5
		sha:    sha256.Sum256(body),
	}
}

// Body returns the document.
func (d *CompactIndexDoc) Body() []byte { return d.body }

// ServeCompactIndexDoc is ServeCompactIndex for a document made once.
func ServeCompactIndexDoc(c *gin.Context, contentType string, d *CompactIndexDoc) {
	serveCompactIndex(c, contentType, d.body, d.md5sum, d.sha, func() []byte {
		d.gzOnce.Do(func() { d.gz = gzipCompactIndex(d.body) })
		return d.gz
	})
}

func serveCompactIndex(c *gin.Context, contentType string, body []byte, md5sum [md5.Size]byte, sha [sha256.Size]byte, gzipped func() []byte) {
	h := c.Writer.Header()
	h.Set("ETag", `"`+hex.EncodeToString(md5sum[:])+`"`)
	h.Set("Repr-Digest", "sha-256=:"+base64.StdEncoding.EncodeToString(sha[:])+":")
	h.Set("Cache-Control", "private, no-cache")
	if contentType == "" {
		contentType = "text/plain; charset=utf-8"
	}
	h.Set("Content-Type", contentType)
	h.Add("Vary", "Accept-Encoding")
	if len(body) >= compactIndexGzipMin && c.Request.Header.Get("Range") == "" && acceptsGzip(c.Request.Header.Get("Accept-Encoding")) {
		body = gzipped()
		h.Set("Content-Encoding", "gzip")
		// ServeContent states no length for a coded response; without one a
		// cut body could not be told from a whole one.
		h.Set("Content-Length", strconv.Itoa(len(body)))
	}
	if refuseUnsatisfiableRange(c, int64(len(body)), time.Time{}) {
		return
	}
	http.ServeContent(c.Writer, c.Request, "", time.Time{}, bytes.NewReader(body))
}
