package api

import (
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/byterange"
	"github.com/kurra-dev/kurra/internal/registry"
)

// blobRange is the part of a cached blob a client asked for.
type blobRange struct {
	start, length, size int64
}

// cachedBlobRange reads a blob GET's Range header against the size of the
// cached blob, so a client whose download was cut can resume it. It returns
// nil to serve the whole blob: no Range header, one it ignores (malformed,
// several ranges), or a blob that is not cached, which has nothing to range
// over yet. done is true when it has already answered: a range past the end
// is a 416, given only after the controls a GET is held to.
func cachedBlobRange(c *gin.Context, deps Deps, principal auth.Principal, art registry.Artifact, adapter registry.Adapter) (br *blobRange, done bool) {
	ctx := c.Request.Context()
	size, found, err := deps.Gateway.CachedSize(ctx, principal, art)
	if err != nil || !found || size < 0 {
		return nil, false // Deliver reports a storage error, or fetches the miss
	}
	start, length, ok, satisfiable := byterange.Parse(c.GetHeader("Range"), size)
	switch {
	case !ok:
		return nil, false
	case !satisfiable:
		if _, _, err := deps.Gateway.StatHit(ctx, principal, art, adapter); err != nil {
			ociFetchError(c, deps, art, err)
			return nil, true
		}
		c.Header("Content-Range", "bytes */"+strconv.FormatInt(size, 10))
		ociError(c, http.StatusRequestedRangeNotSatisfiable, "RANGE_INVALID", "range not satisfiable")
		return nil, true
	}
	return &blobRange{start: start, length: length, size: size}, false
}

// writeHeaders sets the headers of the 206 that answers the range.
func (br *blobRange) writeHeaders(c *gin.Context) {
	c.Header("Content-Range", "bytes "+strconv.FormatInt(br.start, 10)+"-"+strconv.FormatInt(br.start+br.length-1, 10)+"/"+strconv.FormatInt(br.size, 10))
	c.Header("Content-Length", strconv.FormatInt(br.length, 10))
	c.Status(http.StatusPartialContent)
}
