package apkhosted

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/apkfile"
	"github.com/kurra-dev/kurra/internal/apkpackage"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/signingkeys"
)

// maxSignatureBytes bounds an uploaded signature: an RSA signature is the size
// of its key, so this allows keys far beyond any in use.
const maxSignatureBytes = 8 << 10

// revisionHeader carries the revision of a pending index.
const revisionHeader = "X-Kurra-Snapshot-Revision"

// signingRegistry loads the hosted apk registry of the request and requires it
// to use tenant signing.
func signingRegistry(c *gin.Context, regs RegistryLookup) (registries.Registry, apkpackage.RepoRef, bool) {
	reg, ok := hostedApkRegistry(c, regs, false)
	if !ok {
		return reg, apkpackage.RepoRef{}, false
	}
	ref, ok := repoParam(c)
	if !ok {
		return reg, ref, false
	}
	if registries.ApkSigning(reg.Settings) != registries.SigningTenant {
		api.WriteError(c, http.StatusConflict, api.CodeConflict, "registry does not use tenant signing; set its signing setting to \"tenant\" first")
		return reg, ref, false
	}
	return reg, ref, true
}

// @Summary		Fetch the index a repository of a hosted apk registry is waiting to have signed
// @Description	Requires the `admin` role on `tenant_id`. With tenant signing, every change to a
// @Description	repository generates an index that is not served until its signature is uploaded.
// @Description	The body is the content segment of that index, exactly the bytes to sign (an RSA
// @Description	PKCS#1 v1.5 signature with SHA-256 or SHA-1, as `openssl dgst -sha256 -sign` makes
// @Description	it); the X-Kurra-Snapshot-Revision header names its revision. A newer change replaces
// @Description	the pending index, so sign the latest one. kurra never signs.
// @Tags			publish
// @Produce		application/gzip
// @Security		BearerAuth
// @Param			tenant_id		path	string	true	"Tenant ID"
// @Param			registry_id		path	string	true	"Hosted apk registry ID"
// @Param			branch			path	string	true	"Branch"
// @Param			repo			path	string	true	"Repository"
// @Param			arch			path	string	true	"Architecture"
// @Success		200	{file}	binary	"the index content segment"
// @Failure		404	{object}	api.ErrorEnvelope	"not_found: unknown registry or repository, or nothing is waiting for a signature"
// @Failure		409	{object}	api.ErrorEnvelope	"conflict: the registry does not use tenant signing"
// @Router			/api/v1/tenants/{tenant_id}/registries/{registry_id}/apk/repositories/{branch}/{repo}/{arch}/pending-index [get]
func (h *Handler) pendingIndexHandler(regs RegistryLookup) gin.HandlerFunc {
	return func(c *gin.Context) {
		reg, ref, ok := signingRegistry(c, regs)
		if !ok {
			return
		}
		ctx := c.Request.Context()
		if err := h.regenerate(ctx, reg, ref); err != nil {
			if api.IsBucketNotConfigured(err) {
				api.WriteError(c, api.BucketNotConfiguredStatus, api.CodeBucketNotConfigured, api.BucketNotConfiguredMessage)
				return
			}
			api.WriteInternalError(c, err, "regenerate apk index")
			return
		}
		snap, err := h.Store.PendingSnapshot(ctx, reg.TenantID, reg.ID, ref)
		if errors.Is(err, apkpackage.ErrNotFound) {
			api.WriteError(c, http.StatusNotFound, api.CodeNotFound, "no index is waiting for a signature")
			return
		}
		if err != nil {
			api.WriteInternalError(c, err, "pending snapshot lookup")
			return
		}
		content, err := h.readObject(ctx, reg, snap.ContentKey)
		if err != nil {
			api.WriteInternalError(c, err, "read pending index")
			return
		}
		c.Header(revisionHeader, strconv.FormatInt(snap.Revision, 10))
		c.Data(http.StatusOK, "application/gzip", content)
	}
}

// parseHash maps the hash a signature was made with to the apk algorithm.
func parseHash(s string) (apkfile.HashAlgo, bool) {
	switch strings.ToLower(s) {
	case "", "sha256":
		return apkfile.AlgoSHA256, true
	case "sha1":
		return apkfile.AlgoSHA1, true
	}
	return "", false
}

// verifyIndexSignature checks sig over content against the registry's RSA
// keys: the ones named keyName, or every RSA key when none carries the name.
func verifyIndexSignature(keys []signingkeys.Key, keyName string, algo apkfile.HashAlgo, content, sig []byte) (signingkeys.Verified, error) {
	cands := signingkeys.RSAKeysNamed(keys, keyName)
	if len(cands) == 0 {
		cands = signingkeys.RSAKeys(keys)
	}
	return signingkeys.VerifyRSA(cands, content, sig, algo.Hash())
}

// @Summary		Upload the signature of a repository's pending index
// @Description	Requires the `admin` role on `tenant_id`, and a license that includes hosted
// @Description	registries for the organization. The body is the raw signature of the pending index
// @Description	content segment (the bytes the pending-index call returns); `key_name` is the name
// @Description	clients know the key by, such as `corp@example.rsa.pub`, and `hash` is `sha256`
// @Description	(default) or `sha1`. kurra verifies the signature against the RSA public keys
// @Description	registered on the registry (the ones labelled `key_name`, else any), never signs, and
// @Description	on success serves the signature in front of the content segment as
// @Description	APKINDEX.tar.gz. The optional `revision` query parameter names the revision that was
// @Description	signed: a different pending revision, or a signature of an older index, is a 409
// @Description	`stale_pending` (a newer change replaced the one that was signed). A signature that
// @Description	does not verify against any registered key is a 422.
// @Tags			publish
// @Accept			application/octet-stream
// @Produce		json
// @Security		BearerAuth
// @Param			tenant_id		path	string	true	"Tenant ID"
// @Param			registry_id		path	string	true	"Hosted apk registry ID"
// @Param			branch			path	string	true	"Branch"
// @Param			repo			path	string	true	"Repository"
// @Param			arch			path	string	true	"Architecture"
// @Param			key_name		query	string	true	"Name of the signing key"
// @Param			hash			query	string	false	"sha256 (default) or sha1"
// @Param			revision		query	int		false	"Revision of the index that was signed"
// @Success		200	{object}	object	"{ok, repository, revision, state, signed_by}"
// @Failure		400	{object}	api.ErrorEnvelope	"bad_request: missing signature or key_name"
// @Failure		403	{object}	api.ErrorEnvelope	"forbidden: not licensed"
// @Failure		404	{object}	api.ErrorEnvelope	"not_found: unknown registry or repository, or nothing is waiting for a signature"
// @Failure		409	{object}	api.ErrorEnvelope	"conflict: stale_pending, or the registry does not use tenant signing"
// @Failure		413	{object}	api.ErrorEnvelope	"signature too large"
// @Failure		422	{object}	api.ErrorEnvelope	"validation_error: the signature does not verify"
// @Router			/api/v1/tenants/{tenant_id}/registries/{registry_id}/apk/repositories/{branch}/{repo}/{arch}/pending-index/signature [put]
func (h *Handler) signatureHandler(regs RegistryLookup) gin.HandlerFunc {
	return func(c *gin.Context) {
		reg, ref, ok := signingRegistry(c, regs)
		if !ok {
			return
		}
		if !h.licensed(c, "activating a signed apk index") {
			return
		}
		ctx := c.Request.Context()
		badRequest := func(message string) {
			api.WriteError(c, http.StatusBadRequest, api.CodeBadRequest, message)
		}

		var revision int64 = -1
		if raw := c.Query("revision"); raw != "" {
			n, err := strconv.ParseInt(raw, 10, 64)
			if err != nil || n < 1 {
				badRequest("revision must be a positive whole number")
				return
			}
			revision = n
		}
		keyName := strings.TrimSpace(c.Query("key_name"))
		if keyName == "" {
			badRequest("key_name is required")
			return
		}
		algo, ok := parseHash(c.Query("hash"))
		if !ok {
			badRequest("hash must be sha256 or sha1")
			return
		}
		sig, err := io.ReadAll(io.LimitReader(c.Request.Body, maxSignatureBytes+1))
		if err != nil {
			badRequest("could not read the signature: " + err.Error())
			return
		}
		if len(sig) > maxSignatureBytes {
			api.WriteError(c, http.StatusRequestEntityTooLarge, api.CodeBadRequest, "signature too large")
			return
		}
		if len(sig) == 0 {
			badRequest("send the raw signature as the request body")
			return
		}

		if err := h.regenerate(ctx, reg, ref); err != nil {
			api.WriteInternalError(c, err, "regenerate apk index")
			return
		}
		pending, err := h.Store.PendingSnapshot(ctx, reg.TenantID, reg.ID, ref)
		if errors.Is(err, apkpackage.ErrNotFound) {
			api.WriteError(c, http.StatusNotFound, api.CodeNotFound, "no index is waiting for a signature")
			return
		}
		if err != nil {
			api.WriteInternalError(c, err, "pending snapshot lookup")
			return
		}
		stale := func() {
			api.WriteError(c, http.StatusConflict, api.CodeConflict,
				fmt.Sprintf("stale_pending: the signature is not for the pending index (revision %d); fetch it again and sign that one", pending.Revision))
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
		if len(signingkeys.RSAKeys(keys)) == 0 {
			unprocessable(c, "signature", "no RSA signing key is registered on this registry; register the public key (key_type rsa) first")
			return
		}
		content, err := h.readObject(ctx, reg, pending.ContentKey)
		if err != nil {
			api.WriteInternalError(c, err, "read pending index")
			return
		}
		verified, err := verifyIndexSignature(keys, keyName, algo, content, sig)
		if err != nil {
			// A signature of an older index is a race with a newer change,
			// not a bad signature.
			if h.signsOlderSnapshot(c, reg, ref, pending.Revision, keys, keyName, algo, sig) {
				stale()
				return
			}
			unprocessable(c, "signature", "the signature does not verify against the registry's signing keys: "+err.Error())
			return
		}

		seg, err := apkfile.BuildSignatureSegment(keyName, algo, sig)
		if err != nil {
			unprocessable(c, "key_name", err.Error())
			return
		}
		signed := apkfile.AssembleSignedIndex(seg, content)
		sum := sha256.Sum256(signed)
		sha := hex.EncodeToString(sum[:])
		key := apkpackage.IndexKey(reg.ID, sha)
		if err := h.putObject(ctx, reg, key, signed); err != nil {
			if api.IsBucketNotConfigured(err) {
				api.WriteError(c, api.BucketNotConfiguredStatus, api.CodeBucketNotConfigured, api.BucketNotConfiguredMessage)
				return
			}
			api.WriteInternalError(c, err, "store signed apk index")
			return
		}
		activated, err := h.Store.ActivatePending(ctx, reg.TenantID, reg.ID, ref, pending.Revision, apkpackage.SignedIndex{
			SHA256: sha, Key: key, Size: int64(len(signed)), SignedBy: verified.SignerFingerprint,
		})
		switch {
		case errors.Is(err, apkpackage.ErrStalePending):
			stale()
			return
		case errors.Is(err, apkpackage.ErrNoPending):
			api.WriteError(c, http.StatusNotFound, api.CodeNotFound, "no index is waiting for a signature")
			return
		case err != nil:
			api.WriteInternalError(c, err, "activate apk snapshot")
			return
		}
		c.JSON(http.StatusOK, gin.H{
			"ok": true, "repository": ref.String(), "revision": activated.Revision, "state": activated.State, "signed_by": activated.SignedBy,
		})
	}
}

func unprocessable(c *gin.Context, field, message string) {
	api.WriteError(c, http.StatusUnprocessableEntity, api.CodeValidationError, message,
		api.FieldError{Field: field, Message: message})
}

// signsOlderSnapshot reports whether the signature verifies the content of one
// of the repository's last snapshots other than the pending one.
func (h *Handler) signsOlderSnapshot(c *gin.Context, reg registries.Registry, ref apkpackage.RepoRef, pendingRevision int64, keys []signingkeys.Key, keyName string, algo apkfile.HashAlgo, sig []byte) bool {
	ctx := c.Request.Context()
	recent, err := h.Store.RecentSnapshots(ctx, reg.TenantID, reg.ID, ref, 10)
	if err != nil {
		return false
	}
	for _, s := range recent {
		if s.Revision == pendingRevision {
			continue
		}
		content, err := h.readObject(ctx, reg, s.ContentKey)
		if err != nil {
			continue
		}
		if _, err := verifyIndexSignature(keys, keyName, algo, content, sig); err == nil {
			return true
		}
	}
	return false
}
