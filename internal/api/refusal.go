package api

import (
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/policy"
	"github.com/kurra-dev/kurra/internal/registry"
)

// WriteBlockedRefusal answers a hosted read the blocklist refused with the same
// 451 and message a mirror gives, in the body shape the ecosystem's client
// prints. Hosted reads sit in packages of their own, so they call this rather
// than build the response themselves.
func WriteBlockedRefusal(c *gin.Context, art registry.Artifact, verdict policy.Verdict) {
	writeRefused(c, art, blockedMessage(c.Request.Context(), nil, art, verdict))
}

// WriteEcosystemDisabled answers a read of an ecosystem the tenant switched off
// with the same 403 and message the mirrors give.
func WriteEcosystemDisabled(c *gin.Context, art registry.Artifact) {
	writeRefusal(c, art, http.StatusForbidden, ecosystemDisabledMessage(art.Ecosystem))
}
