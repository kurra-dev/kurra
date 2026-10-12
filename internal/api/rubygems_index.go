package api

import (
	"bytes"
	"crypto/md5" //nolint:gosec // the compact index's ETag is the quoted MD5 of the body; not a security use
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
)

// ServeCompactIndex writes a compact-index document (versions, names or one
// gem's info) the way Bundler needs it: an ETag that is the quoted MD5 of the
// whole body (Bundler 2.4 checks the file it assembled against it), a
// Repr-Digest of the whole body that newer Bundlers verify an appended range
// against, and Range support, since Bundler asks for only what it lacks and
// falls back to the whole document when the digest does not match. A
// conditional request is a 304 and HEAD answers the headers. Every validator
// belongs to the exact bytes served.
// https://guides.rubygems.org/rubygems-org-compact-index-api/
func ServeCompactIndex(c *gin.Context, contentType string, body []byte) {
	md5sum := md5.Sum(body) //nolint:gosec // see the import // nosemgrep: go.lang.security.audit.crypto.use_of_weak_crypto.use-of-md5
	sha := sha256.Sum256(body)
	h := c.Writer.Header()
	h.Set("ETag", `"`+hex.EncodeToString(md5sum[:])+`"`)
	h.Set("Repr-Digest", "sha-256=:"+base64.StdEncoding.EncodeToString(sha[:])+":")
	h.Set("Cache-Control", "private, no-cache")
	if contentType == "" {
		contentType = "text/plain; charset=utf-8"
	}
	h.Set("Content-Type", contentType)
	http.ServeContent(c.Writer, c.Request, "", time.Time{}, bytes.NewReader(body))
}
