package api

import (
	"context"
	"log/slog"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/registry"
)

var (
	signatureBlocks   = newRepeatWindow(ageBlockAuditWindow, ageBlockAuditMax)
	attestationBlocks = newRepeatWindow(ageBlockAuditWindow, ageBlockAuditMax)
)

// auditAttestationBlocked records a pull the build attestation policy refused,
// like auditSignatureBlocked.
func auditAttestationBlocked(c *gin.Context, deps Deps, principal auth.Principal, art registry.Artifact, v cache.SignatureVerdict) {
	if deps.Audit == nil {
		return
	}
	if !attestationBlocks.first(principal.TenantID + "\x00" + principal.Actor() + "\x00" + art.CacheKey()) {
		return
	}
	event := newAuditEvent(c, audit.ActionArtifactAttestationBlocked)
	event.TenantID = principal.TenantID
	event.OrganizationID = principal.OrganizationID
	event.Artifact = art.CacheKey()
	event.Metadata["reason"] = v.Reason
	event.Metadata["ecosystem"] = art.Ecosystem
	event.Metadata["name"] = art.Name
	event.Metadata["version"] = art.Version
	if err := deps.Audit.Record(c.Request.Context(), event); err != nil {
		slog.WarnContext(context.WithoutCancel(c.Request.Context()), "audit record failed", "err", err)
	}
}

// auditSignatureBlocked records a pull the registry signature policy
// refused. It never fails the request: an audit write that errors is logged
// and dropped.
func auditSignatureBlocked(c *gin.Context, deps Deps, principal auth.Principal, art registry.Artifact, v cache.SignatureVerdict) {
	if deps.Audit == nil {
		return
	}
	if !signatureBlocks.first(principal.TenantID + "\x00" + principal.Actor() + "\x00" + art.CacheKey()) {
		return
	}
	event := newAuditEvent(c, audit.ActionArtifactSignatureBlocked)
	event.TenantID = principal.TenantID
	event.OrganizationID = principal.OrganizationID
	event.Artifact = art.CacheKey()
	event.Metadata["reason"] = v.Reason
	event.Metadata["ecosystem"] = art.Ecosystem
	event.Metadata["name"] = art.Name
	event.Metadata["version"] = art.Version
	if err := deps.Audit.Record(c.Request.Context(), event); err != nil {
		slog.WarnContext(context.WithoutCancel(c.Request.Context()), "audit record failed", "err", err)
	}
}
