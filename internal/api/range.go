package api

import (
	"net/http"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/byterange"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/storage"
)

// cachedRange is the part of a cached artifact a client asked for.
type cachedRange struct {
	start, length, size int64
}

// ifRangeMatches reports whether an If-Range header lets the Range be honoured:
// it is absent, or it is the date the object was last modified, to the second
// (RFC 9110 takes nothing looser). An entity-tag never matches, as kurra sends
// none, and neither does a date for an object with no modification time; the
// client then gets the whole object, which is always a valid answer.
func ifRangeMatches(header string, lastModified time.Time) bool {
	if header == "" {
		return true
	}
	t, err := http.ParseTime(header)
	if err != nil || lastModified.IsZero() {
		return false
	}
	return lastModified.UTC().Truncate(time.Second).Equal(t.UTC())
}

// refuseUnsatisfiableRange writes the 416 for a Range that selects no byte of a
// size-byte body and returns true. http.ServeContent answers a zero-length
// suffix ("bytes=-0") with an empty 206, so a body it serves is checked first.
// A request with a precondition is left to ServeContent, which weighs it
// against the Range; an If-Range date that matches lastModified lets the Range
// apply, and one that does not (or an entity-tag) leaves the whole body to it.
func refuseUnsatisfiableRange(c *gin.Context, size int64, lastModified time.Time) bool {
	for _, h := range []string{"If-Match", "If-None-Match", "If-Modified-Since", "If-Unmodified-Since"} {
		if c.GetHeader(h) != "" {
			return false
		}
	}
	if ir := c.GetHeader("If-Range"); ir != "" {
		if _, err := http.ParseTime(ir); err != nil || !ifRangeMatches(ir, lastModified) {
			return false
		}
	}
	if _, _, ok, satisfiable := byterange.Parse(c.GetHeader("Range"), size); !ok || satisfiable {
		return false
	}
	c.Header("Content-Range", "bytes */"+strconv.FormatInt(size, 10))
	c.Status(http.StatusRequestedRangeNotSatisfiable)
	c.Writer.WriteHeaderNow()
	return true
}

// setContentLength states the size of a file served whole from storage. Without
// it the response is chunked, and a client cannot tell a download that was cut
// from one that finished: pip, which resumes a cut download on its own, gives up
// when it does not know the size. The store returns the size with the read; a
// body that comes with none (a direct-mode fetch still being stored) is sent
// without a length, as before. Call it only for a body streamed unchanged and
// whole; a ranged answer sets its own.
func setContentLength(c *gin.Context, d cache.Delivery) {
	if d.Offset == 0 && d.Info.Size > 0 {
		c.Header("Content-Length", strconv.FormatInt(d.Info.Size, 10))
	}
}

// setLastModified sends the object's modification time, the validator an
// If-Range on a resumed download is compared with.
func setLastModified(c *gin.Context, info storage.ObjectInfo) {
	if !info.LastModified.IsZero() {
		c.Header("Last-Modified", info.LastModified.UTC().Format(http.TimeFormat))
	}
}

// readCachedRange reads a GET's Range header against the size of the cached
// artifact, so a client whose download was cut can resume it. It returns nil
// to serve the whole artifact: no Range header, one it ignores (malformed,
// several ranges), an If-Range that does not match the object (see
// ifRangeMatches), or an artifact that is not cached, which has nothing to
// range over yet. done is true when it has already answered: a range past the
// end is a 416, given only after the controls a GET is held to. fail writes a
// storage or governance error; unsatisfiable writes the 416.
func readCachedRange(c *gin.Context, deps Deps, principal auth.Principal, art registry.Artifact, adapter registry.Adapter, fail func(error), unsatisfiable func(size int64)) (cr *cachedRange, done bool) {
	ctx := c.Request.Context()
	info, found, err := deps.Gateway.CachedInfo(ctx, principal, art)
	size := info.Size
	if err != nil || !found || size < 0 {
		return nil, false // Deliver reports a storage error, or fetches the miss
	}
	if !ifRangeMatches(c.GetHeader("If-Range"), info.LastModified) {
		return nil, false
	}
	start, length, ok, satisfiable := byterange.Parse(c.GetHeader("Range"), size)
	switch {
	case !ok:
		return nil, false
	case !satisfiable:
		if _, _, err := deps.Gateway.StatHit(ctx, principal, art, adapter); err != nil {
			fail(err)
			return nil, true
		}
		c.Header("Content-Range", "bytes */"+strconv.FormatInt(size, 10))
		unsatisfiable(size)
		return nil, true
	}
	return &cachedRange{start: start, length: length, size: size}, false
}

// cachedArtifactRange is readCachedRange for the generic artifact routes: an
// error is answered as a failed fetch would be and a range past the end is an
// empty 416.
func cachedArtifactRange(c *gin.Context, deps Deps, principal auth.Principal, art registry.Artifact, adapter registry.Adapter, relay ...int) (*cachedRange, bool) {
	return readCachedRange(c, deps, principal, art, adapter,
		func(err error) { handleFetchError(c, deps, art, err, relay...) },
		func(int64) {
			c.Status(http.StatusRequestedRangeNotSatisfiable)
			c.Writer.WriteHeaderNow()
		})
}

// writeHeaders sets the headers of the 206 that answers the range.
func (cr *cachedRange) writeHeaders(c *gin.Context) {
	c.Header("Content-Range", "bytes "+strconv.FormatInt(cr.start, 10)+"-"+strconv.FormatInt(cr.start+cr.length-1, 10)+"/"+strconv.FormatInt(cr.size, 10))
	c.Header("Content-Length", strconv.FormatInt(cr.length, 10))
	c.Status(http.StatusPartialContent)
}
