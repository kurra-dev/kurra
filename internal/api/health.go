package api

import (
	"context"
	"net/http"

	"github.com/gin-gonic/gin"
)

// ReadinessChecker reports whether this process should receive traffic. It
// is called on every readiness probe, so an implementation must be cheap and
// safe for concurrent use.
type ReadinessChecker interface {
	Ready(ctx context.Context) bool
}

// handleHealth is an unauthenticated liveness check.
//
// @Summary		Health check
// @Tags			health
// @Produce		json
// @Success		200	{object}	object	"{status: ok}"
// @Router			/healthz [get]
func handleHealth(c *gin.Context) {
	c.JSON(http.StatusOK, gin.H{"status": "ok"})
}

// handleReadyz is an unauthenticated readiness check. The body never carries
// error text: a failing dependency is logged, not reported to the caller. A
// nil checker answers 503 rather than claiming readiness.
//
// @Summary		Readiness check
// @Description	200 while the instance accepts traffic; 503 while it is shutting down or its database does not answer.
// @Tags			health
// @Produce		json
// @Success		200	{object}	object	"{status: ok}"
// @Failure		503	{object}	object	"{status: unavailable}"
// @Router			/readyz [get]
func handleReadyz(r ReadinessChecker) gin.HandlerFunc {
	return func(c *gin.Context) {
		if r != nil && r.Ready(c.Request.Context()) {
			c.JSON(http.StatusOK, gin.H{"status": "ok"})
			return
		}
		c.JSON(http.StatusServiceUnavailable, gin.H{"status": "unavailable"})
	}
}
