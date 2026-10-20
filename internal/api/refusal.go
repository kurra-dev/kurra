package api

import (
	"errors"
	"log/slog"
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/cache"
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

// WriteBlocklistRefusal answers a read that Gateway.CheckBlocklist refused: a
// block is the usual 451, a check that could not run for a tenant that refuses
// in that case is a 503 with Retry-After. It reports whether err was written
// as a refusal; a nil err writes nothing. The gateway returns only those two
// kinds, so any other error is refused like an unavailable check.
func WriteBlocklistRefusal(c *gin.Context, art registry.Artifact, err error) bool {
	if err == nil {
		return false
	}
	ctx := c.Request.Context()
	var blocked *cache.ErrArtifactBlocked
	if errors.As(err, &blocked) {
		slog.WarnContext(ctx, "hosted artifact blocked by policy",
			"ecosystem", art.Ecosystem, "name", art.Name, "version", art.Version, "decision", blocked.Verdict.Decision)
		WriteBlockedRefusal(c, art, blocked.Verdict)
		return true
	}
	var unavailable *cache.ErrBlocklistUnavailable
	if !errors.As(err, &unavailable) {
		slog.ErrorContext(ctx, "unexpected blocklist error, refusing", "ecosystem", art.Ecosystem, "name", art.Name, "err", err)
	}
	writeGovernanceUnavailable(c, art)
	return true
}

// writeGovernanceUnavailable answers a request the governance check could not
// run for, from a tenant that refuses in that case.
func writeGovernanceUnavailable(c *gin.Context, art registry.Artifact) {
	slog.ErrorContext(c.Request.Context(), "governance check unavailable, refusing as the tenant asked",
		"ecosystem", art.Ecosystem, "name", art.Name, "tenant_id", PrincipalFrom(c).TenantID)
	c.Header("Retry-After", "30")
	writeRefusal(c, art, http.StatusServiceUnavailable, governanceUnavailableMessage(art))
}

// WriteEcosystemDisabled answers a read of an ecosystem the tenant switched off
// with the same 403 and message the mirrors give.
func WriteEcosystemDisabled(c *gin.Context, art registry.Artifact) {
	writeRefusal(c, art, http.StatusForbidden, ecosystemDisabledMessage(art.Ecosystem))
}
