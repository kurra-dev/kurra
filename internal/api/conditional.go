package api

import (
	"bytes"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
)

// responseValidators are a response's cache validators; zero fields are omitted.
type responseValidators struct {
	ETag         string
	LastModified time.Time
}

// setHeaders writes v as ETag and Last-Modified, quoting a bare upstream ETag.
func (v responseValidators) setHeaders(h http.Header) {
	if etag := quoteETag(v.ETag); etag != "" {
		h.Set("ETag", etag)
	}
	if !v.LastModified.IsZero() {
		h.Set("Last-Modified", v.LastModified.UTC().Format(http.TimeFormat))
	}
}

// serveBuffered writes an in-memory body with v, answering conditional, HEAD and Range requests via http.ServeContent.
func serveBuffered(c *gin.Context, contentType string, v responseValidators, body []byte) {
	h := c.Writer.Header()
	v.setHeaders(h)
	if contentType != "" {
		h.Set("Content-Type", contentType)
	}
	if refuseUnsatisfiableRange(c, int64(len(body)), v.LastModified) {
		return
	}
	http.ServeContent(c.Writer, c.Request, "", v.LastModified, bytes.NewReader(body))
}

// ServeBuffered is serveBuffered for hosted-registry handlers in other packages.
func ServeBuffered(c *gin.Context, contentType, etag string, lastModified time.Time, body []byte) {
	serveBuffered(c, contentType, responseValidators{ETag: etag, LastModified: lastModified}, body)
}

// WriteNotModified is writeNotModified for hosted-registry handlers in other packages.
func WriteNotModified(c *gin.Context, etag string, lastModified time.Time) bool {
	return writeNotModified(c, responseValidators{ETag: etag, LastModified: lastModified})
}

// writeNotModified sets v's headers and writes a 304 if the request's preconditions match, for bodies that stream and cannot seek.
func writeNotModified(c *gin.Context, v responseValidators) bool {
	v.setHeaders(c.Writer.Header())
	if c.Request.Method != http.MethodGet && c.Request.Method != http.MethodHead {
		return false
	}
	if inm := c.GetHeader("If-None-Match"); inm != "" {
		if !etagListMatches(inm, quoteETag(v.ETag)) {
			return false
		}
	} else if !notModifiedSince(c.GetHeader("If-Modified-Since"), v.LastModified) {
		return false
	}
	c.Status(http.StatusNotModified)
	c.Writer.WriteHeaderNow()
	return true
}

// quoteETag returns etag as a quoted entity tag, leaving already quoted or weak tags alone.
func quoteETag(etag string) string {
	if etag == "" || strings.HasPrefix(etag, `"`) || strings.HasPrefix(etag, `W/"`) {
		return etag
	}
	return `"` + etag + `"`
}

// etagListMatches applies If-None-Match's weak comparison of an ETag list (or "*") against etag.
func etagListMatches(list, etag string) bool {
	if strings.TrimSpace(list) == "*" {
		return etag != ""
	}
	if etag == "" {
		return false
	}
	want := strings.TrimPrefix(etag, "W/")
	for _, candidate := range strings.Split(list, ",") {
		if strings.TrimPrefix(strings.TrimSpace(candidate), "W/") == want {
			return true
		}
	}
	return false
}

// notModifiedSince reports whether lastModified is at or before an If-Modified-Since header value.
func notModifiedSince(header string, lastModified time.Time) bool {
	if header == "" || lastModified.IsZero() {
		return false
	}
	since, err := http.ParseTime(header)
	if err != nil {
		return false
	}
	return !lastModified.Truncate(time.Second).After(since)
}
