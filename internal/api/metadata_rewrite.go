package api

import (
	"log/slog"
	"net/http"

	"github.com/gin-gonic/gin"
)

// rewriteOrFail returns rewrite(body), or writes a 502 and returns false if it fails: never the unrewritten upstream body.
func rewriteOrFail(c *gin.Context, ecosystem string, body []byte, rewrite func([]byte) ([]byte, error)) ([]byte, bool) {
	out, err := rewrite(body)
	if err != nil {
		slog.ErrorContext(c.Request.Context(), "metadata rewrite failed", "ecosystem", ecosystem, "path", c.Request.URL.Path, "err", err)
		c.String(http.StatusBadGateway, "kurra: upstream metadata could not be rewritten\n")
		c.Abort()
		return nil, false
	}
	return out, true
}
