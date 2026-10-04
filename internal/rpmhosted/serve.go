package rpmhosted

import (
	"crypto/sha256"
	"encoding/hex"
	"io"
	"log/slog"
	"net/http"
	"os"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/rpmpackage"
)

// snapshotTime is when a snapshot began to be served: its activation, or its
// creation while it has none.
func snapshotTime(s rpmpackage.Snapshot) time.Time {
	if s.ActivatedAt != nil {
		return *s.ActivatedAt
	}
	return s.CreatedAt
}

// bodyETag is the strong entity tag of a small document: the sha256 of its
// bytes.
func bodyETag(body []byte) string {
	sum := sha256.Sum256(body)
	return `"` + hex.EncodeToString(sum[:]) + `"`
}

// serveSpooled answers a HEAD or Range request for an object the storage layer
// can only stream: the object is copied to a temporary file, which
// http.ServeContent can seek, and the answer is made from it. It returns the
// bytes written to the client, or -1 when nothing could be answered. want is
// the object's expected size, or negative when unknown; a copy of another size
// is a storage failure.
func serveSpooled(c *gin.Context, rc io.Reader, want int64, modTime time.Time) int64 {
	ctx := c.Request.Context()
	tmp, err := os.CreateTemp("", "kurra-rpm-range-*")
	if err != nil {
		slog.WarnContext(ctx, "rpm hosted range spool failed", "err", err)
		c.String(http.StatusBadGateway, "storage unavailable")
		return -1
	}
	defer func() {
		_ = tmp.Close()
		_ = os.Remove(tmp.Name())
	}()
	src := rc
	if want >= 0 {
		src = io.LimitReader(rc, want+1)
	}
	n, err := io.Copy(tmp, src)
	if err != nil || (want >= 0 && n != want) {
		slog.WarnContext(ctx, "rpm hosted range spool incomplete", "got", n, "want", want, "err", err)
		c.String(http.StatusBadGateway, "storage unavailable")
		return -1
	}
	http.ServeContent(c.Writer, c.Request, "", modTime, tmp)
	return int64(max(c.Writer.Size(), 0))
}
