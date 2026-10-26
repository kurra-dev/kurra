package api

import (
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/registry"
)

// cachedBlobRange is readCachedRange for an OCI blob GET: errors and a range
// past the end are answered as distribution-spec error bodies.
func cachedBlobRange(c *gin.Context, deps Deps, principal auth.Principal, art registry.Artifact, adapter registry.Adapter) (*cachedRange, bool) {
	return readCachedRange(c, deps, principal, art, adapter,
		func(err error) { ociFetchError(c, deps, art, err) },
		func(int64) {
			ociError(c, http.StatusRequestedRangeNotSatisfiable, "RANGE_INVALID", "range not satisfiable")
		})
}
