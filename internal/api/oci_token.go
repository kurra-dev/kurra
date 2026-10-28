package api

import (
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
)

// ociTokenExpiresIn is informational only, per the distribution-spec
// response shape — the token doesn't actually expire on kurra's
// side (see OCITokenHandler's doc); this just bounds how long a real
// client caches it before re-requesting.
const ociTokenExpiresIn = 300

// OCITokenHandler serves the distribution-spec token endpoint
// (dispatched from ociMirrorHandler's OCIKindToken case — see its doc
// for why this isn't a separate gin route). Runs behind the same
// WithOCIAuth + TenantRateLimit chain as every other /v2/* route, so by
// the time this handler runs, the caller's Bearer or Basic-password
// credential is already verified. Rather than minting a new persisted
// auth.Token per exchange — auth.Token has no expiry, and a real client
// re-hits this endpoint roughly once per repo scope, which would leave
// an unbounded, unrevoked trail in api_tokens for ordinary pull/push
// traffic — this echoes the same already-verified plaintext back. A
// client that only ever talks to kurra can't tell the difference
// from a real short-lived bearer token: it caches it for expires_in
// seconds and replays it as `Authorization: Bearer <token>`, which
// WithOCIAuth already accepts. See the architecture doc.
func OCITokenHandler(c *gin.Context) {
	token, ok := bearerToken(c.Request)
	if !ok || token == "" {
		token, _ = basicPasswordToken(c.Request)
	}
	setNoStore(c)
	c.JSON(http.StatusOK, gin.H{
		"token":        token,
		"access_token": token,
		"token_type":   "bearer",
		"expires_in":   ociTokenExpiresIn,
		"issued_at":    time.Now().UTC().Format(time.RFC3339),
	})
}
