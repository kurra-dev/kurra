package api

import (
	"net/http"

	"github.com/gin-gonic/gin"
)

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
