package ocihosted

import (
	"errors"
	"log/slog"
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/ociregistry"
	"github.com/kurra-dev/kurra/internal/ociwire"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/storage"
)

// redirectNote carries a redirected blob's size from the wire handler back to
// Serve, which meters the read.
type redirectNote struct{ size int64 }

type redirectNoteKey struct{}

// readAllowed applies the tenant's disabled ecosystems and the manual
// governance overrides to a manifest or blob read, answering a refusal in the
// distribution spec's error shape.
func (h *Handler) readAllowed(c *gin.Context, reg registries.Registry, principal auth.Principal, target ociwire.Target) bool {
	gw := h.Gateway
	if gw == nil {
		return true
	}
	ctx := c.Request.Context()
	if gw.Settings != nil {
		if settings, err := gw.Settings.EffectiveSettings(ctx, principal.TenantID); err == nil && cache.IsEcosystemDisabled(settings, reg.Ecosystem) {
			c.AbortWithStatusJSON(http.StatusForbidden, gin.H{"errors": []gin.H{{"code": ociregistry.CodeDenied, "message": reg.Ecosystem + " is disabled for this tenant"}}})
			return false
		}
	}
	art := registry.Artifact{Ecosystem: reg.Ecosystem, Name: h.nameOf(target.Name), Version: target.Ref}
	var blocked *cache.ErrArtifactBlocked
	if err := gw.CheckBlocklist(ctx, principal, art); errors.As(err, &blocked) {
		slog.WarnContext(ctx, "hosted artifact blocked by policy", "ecosystem", reg.Ecosystem, "name", art.Name, "decision", blocked.Verdict.Decision)
		c.AbortWithStatusJSON(http.StatusUnavailableForLegalReasons, gin.H{"errors": []gin.H{{"code": ociregistry.CodeDenied, "message": blocked.Error()}}})
		return false
	}
	return true
}

// redirect is the wire handler's delivery hook: a blob GET on a registry
// whose effective delivery mode is redirect, for a blob of at least the
// minimum redirect size, on storage that can presign, gets a presigned URL.
func (h *Handler) redirect(r *http.Request, b ociregistry.Blob) (string, bool) {
	gw := h.Gateway
	if gw == nil || b.Size <= 0 || b.Size < gw.Delivery.RedirectMinBytes {
		return "", false
	}
	ctx := r.Context()
	reg, ok := registries.FromContext(ctx)
	if !ok {
		return "", false
	}
	var settings map[string]any
	if gw.Settings != nil {
		settings, _ = gw.Settings.EffectiveSettings(ctx, reg.TenantID)
	}
	if registries.EffectiveDeliveryMode(reg, settings, true).Effective != registries.DeliveryRedirect {
		return "", false
	}
	store, err := h.Storage(ctx, reg.TenantID)
	if err != nil {
		return "", false
	}
	presigner, ok := store.(storage.Presigner)
	if !ok {
		return "", false
	}
	p, err := presigner.PresignGet(ctx, b.StorageKey, storage.PresignOptions{TTL: gw.Delivery.PresignTTL, ResponseContentType: "application/octet-stream"})
	if err != nil {
		slog.WarnContext(ctx, "hosted blob presign failed, streaming instead", "ecosystem", reg.Ecosystem, "err", err)
		return "", false
	}
	if note, ok := ctx.Value(redirectNoteKey{}).(*redirectNote); ok {
		note.size = b.Size
	}
	slog.InfoContext(ctx, "artifact redirected to storage", "ecosystem", reg.Ecosystem, "digest", b.Digest, "presign_host", p.Host, "size", b.Size)
	return p.URL, true
}
