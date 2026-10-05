package rpmhosted

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/rpmpackage"
	"github.com/kurra-dev/kurra/internal/signingkeys"
)

// maxSignatureBytes bounds an uploaded repomd.xml signature; a detached
// signature is a few hundred bytes.
const maxSignatureBytes = 64 << 10

// revisionHeader carries the revision of a pending repomd.xml.
const revisionHeader = "X-Kurra-Snapshot-Revision"

// signingRegistry loads the hosted RPM registry of the request and requires
// it to use tenant signing.
func signingRegistry(c *gin.Context, regs RegistryLookup) (registries.Registry, bool) {
	reg, ok := hostedRPMRegistry(c, regs, false)
	if !ok {
		return reg, false
	}
	if registries.RPMSigning(reg.Settings) != registries.SigningTenant {
		api.WriteError(c, http.StatusConflict, api.CodeConflict, "registry does not use tenant signing; set its signing setting to \"tenant\" first")
		return reg, false
	}
	return reg, true
}

// @Summary		Fetch the repomd.xml a hosted RPM registry is waiting to have signed
// @Description	Requires the `admin` role on `tenant_id`. With tenant signing, every upload
// @Description	generates a repomd.xml that is not served until its detached signature is
// @Description	uploaded. The body is that repomd.xml, exactly the bytes to sign; the
// @Description	X-Kurra-Snapshot-Revision header names its revision. A newer upload replaces
// @Description	the pending repomd.xml, so sign the latest one. kurra never signs.
// @Tags			publish
// @Produce		xml
// @Security		BearerAuth
// @Param			tenant_id		path	string	true	"Tenant ID"
// @Param			registry_id		path	string	true	"Hosted RPM registry ID"
// @Success		200	{string}	string	"repomd.xml"
// @Failure		404	{object}	api.ErrorEnvelope	"not_found: unknown registry, or nothing is waiting for a signature"
// @Failure		409	{object}	api.ErrorEnvelope	"conflict: the registry does not use tenant signing"
// @Router			/api/v1/tenants/{tenant_id}/registries/{registry_id}/rpm/pending-repomd [get]
func (h *Handler) pendingRepomdHandler(regs RegistryLookup) gin.HandlerFunc {
	return func(c *gin.Context) {
		reg, ok := signingRegistry(c, regs)
		if !ok {
			return
		}
		ctx := c.Request.Context()
		if err := h.regenerate(ctx, reg); err != nil {
			if api.IsBucketNotConfigured(err) {
				api.WriteError(c, api.BucketNotConfiguredStatus, api.CodeBucketNotConfigured, api.BucketNotConfiguredMessage)
				return
			}
			api.WriteInternalError(c, err, "regenerate rpm repodata")
			return
		}
		snap, err := h.Store.PendingSnapshot(ctx, reg.TenantID, reg.ID)
		if errors.Is(err, rpmpackage.ErrNotFound) {
			api.WriteError(c, http.StatusNotFound, api.CodeNotFound, "no repomd.xml is waiting for a signature")
			return
		}
		if err != nil {
			api.WriteInternalError(c, err, "pending snapshot lookup")
			return
		}
		c.Header(revisionHeader, strconv.FormatInt(snap.Revision, 10))
		c.Data(http.StatusOK, "application/xml", snap.Repomd)
	}
}

// @Summary		Upload the signature of a hosted RPM registry's pending repomd.xml
// @Description	Requires the `admin` role on `tenant_id`, and a license that includes hosted
// @Description	registries for the organization. The body is the detached OpenPGP signature
// @Description	(armored or binary) of the pending repomd.xml. kurra verifies it against the
// @Description	public keys registered on the registry, never signs, and on success serves the
// @Description	repomd.xml with this signature, byte for byte, as repodata/repomd.xml.asc.
// @Description	The optional `revision` query parameter names the revision that was signed: a
// @Description	different pending revision, or a signature that verifies an older repomd.xml,
// @Description	is a 409 (a newer upload replaced the one that was signed). A signature that
// @Description	does not verify against any registered key is a 422.
// @Tags			publish
// @Accept			octet-stream
// @Produce		json
// @Security		BearerAuth
// @Param			tenant_id		path	string	true	"Tenant ID"
// @Param			registry_id		path	string	true	"Hosted RPM registry ID"
// @Param			revision		query	int		false	"Revision of the repomd.xml that was signed"
// @Success		200	{object}	object	"{ok, revision, state, signed_by}"
// @Failure		403	{object}	api.ErrorEnvelope	"forbidden: not licensed"
// @Failure		404	{object}	api.ErrorEnvelope	"not_found: unknown registry, or nothing is waiting for a signature"
// @Failure		409	{object}	api.ErrorEnvelope	"conflict: stale_pending, or the registry does not use tenant signing"
// @Failure		413	{object}	api.ErrorEnvelope	"signature too large"
// @Failure		422	{object}	api.ErrorEnvelope	"validation_error: the signature does not verify"
// @Router			/api/v1/tenants/{tenant_id}/registries/{registry_id}/rpm/pending-repomd/signature [put]
func (h *Handler) signatureHandler(regs RegistryLookup) gin.HandlerFunc {
	return func(c *gin.Context) {
		reg, ok := signingRegistry(c, regs)
		if !ok {
			return
		}
		if !h.licensed(c, "activating a signed RPM repository snapshot") {
			return
		}
		ctx := c.Request.Context()

		var revision int64 = -1
		if raw := c.Query("revision"); raw != "" {
			n, err := strconv.ParseInt(raw, 10, 64)
			if err != nil || n < 1 {
				api.WriteError(c, http.StatusBadRequest, api.CodeBadRequest, "revision must be a positive whole number")
				return
			}
			revision = n
		}
		sig, err := registry.ReadAllBounded(c.Request.Body, c.Request.ContentLength, maxSignatureBytes)
		if errors.Is(err, registry.ErrTooLarge) {
			api.WriteError(c, http.StatusRequestEntityTooLarge, api.CodeBadRequest, "signature too large")
			return
		}
		if err != nil && !errors.Is(err, io.EOF) {
			api.WriteError(c, http.StatusBadRequest, api.CodeBadRequest, "could not read the signature")
			return
		}
		if len(sig) == 0 {
			api.WriteError(c, http.StatusBadRequest, api.CodeBadRequest, "the request body must be the detached signature")
			return
		}

		if err := h.regenerate(ctx, reg); err != nil {
			api.WriteInternalError(c, err, "regenerate rpm repodata")
			return
		}
		pending, err := h.Store.PendingSnapshot(ctx, reg.TenantID, reg.ID)
		if errors.Is(err, rpmpackage.ErrNotFound) {
			api.WriteError(c, http.StatusNotFound, api.CodeNotFound, "no repomd.xml is waiting for a signature")
			return
		}
		if err != nil {
			api.WriteInternalError(c, err, "pending snapshot lookup")
			return
		}
		stale := func() {
			api.WriteError(c, http.StatusConflict, api.CodeConflict,
				fmt.Sprintf("stale_pending: the signature is not for the pending repomd.xml (revision %d); fetch it again and sign that one", pending.Revision))
		}
		if revision != -1 && revision != pending.Revision {
			stale()
			return
		}

		keys, err := h.Keys.List(ctx, reg.TenantID, reg.ID)
		if err != nil {
			api.WriteInternalError(c, err, "list signing keys")
			return
		}
		verified, err := signingkeys.VerifyDetached(keys, pending.Repomd, sig)
		if err != nil {
			// A signature of an older repomd.xml is a race with a newer
			// upload, not a bad signature.
			if h.signsOlderSnapshot(c, reg, pending.Revision, keys, sig) {
				stale()
				return
			}
			api.WriteError(c, http.StatusUnprocessableEntity, api.CodeValidationError,
				"the signature does not verify against the registry's signing keys: "+err.Error(),
				api.FieldError{Field: "signature", Message: err.Error()})
			return
		}

		activated, err := h.Store.ActivatePending(ctx, reg.TenantID, reg.ID, pending.Revision, sig, verified.SignerFingerprint)
		switch {
		case errors.Is(err, rpmpackage.ErrStalePending):
			stale()
			return
		case errors.Is(err, rpmpackage.ErrNoPending):
			api.WriteError(c, http.StatusNotFound, api.CodeNotFound, "no repomd.xml is waiting for a signature")
			return
		case err != nil:
			api.WriteInternalError(c, err, "activate rpm snapshot")
			return
		}
		c.JSON(http.StatusOK, gin.H{"ok": true, "revision": activated.Revision, "state": activated.State, "signed_by": activated.SignedBy})
	}
}

// signsOlderSnapshot reports whether sig verifies one of the registry's last
// snapshots other than the pending one.
func (h *Handler) signsOlderSnapshot(c *gin.Context, reg registries.Registry, pendingRevision int64, keys []signingkeys.Key, sig []byte) bool {
	recent, err := h.Store.RecentSnapshots(c.Request.Context(), reg.TenantID, reg.ID, 10)
	if err != nil {
		return false
	}
	for _, s := range recent {
		if s.Revision == pendingRevision {
			continue
		}
		if _, err := signingkeys.VerifyDetached(keys, s.Repomd, sig); err == nil {
			return true
		}
	}
	return false
}
