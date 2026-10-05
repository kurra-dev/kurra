package apthosted

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/aptpackage"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/signingkeys"
)

// maxSignatureBytes bounds each uploaded signature document. An InRelease holds
// the whole Release file, which lists three index files per component and
// architecture, so it is far larger than a detached signature.
const maxSignatureBytes = 1 << 20

// revisionHeader carries the revision of a pending Release file.
const revisionHeader = "X-Kurra-Snapshot-Revision"

const armoredSignatureHeader = "-----BEGIN PGP SIGNATURE-----"

// signingRegistry loads the hosted apt registry of the request and requires it
// to use tenant signing.
func signingRegistry(c *gin.Context, regs RegistryLookup) (registries.Registry, string, bool) {
	reg, ok := hostedAptRegistry(c, regs, false)
	if !ok {
		return reg, "", false
	}
	suite := c.Param("suite")
	if !suitePattern.MatchString(suite) {
		api.WriteError(c, http.StatusNotFound, api.CodeNotFound, "unknown suite")
		return reg, "", false
	}
	if registries.AptSigning(reg.Settings) != registries.SigningTenant {
		api.WriteError(c, http.StatusConflict, api.CodeConflict, "registry does not use tenant signing; set its signing setting to \"tenant\" first")
		return reg, "", false
	}
	return reg, suite, true
}

// @Summary		Fetch the Release file a suite of a hosted apt registry is waiting to have signed
// @Description	Requires the `admin` role on `tenant_id`. With tenant signing, every change to a
// @Description	suite generates a Release file that is not served until its signatures are
// @Description	uploaded. The body is that Release file, exactly the bytes to sign; the
// @Description	X-Kurra-Snapshot-Revision header names its revision. Sign it with
// @Description	`gpg --armor --detach-sign` (Release.gpg) and `gpg --clearsign` (InRelease). A
// @Description	newer change replaces the pending Release file, so sign the latest one. kurra
// @Description	never signs.
// @Tags			publish
// @Produce		plain
// @Security		BearerAuth
// @Param			tenant_id		path	string	true	"Tenant ID"
// @Param			registry_id		path	string	true	"Hosted apt registry ID"
// @Param			suite			path	string	true	"Suite"
// @Success		200	{string}	string	"the Release file"
// @Failure		404	{object}	api.ErrorEnvelope	"not_found: unknown registry or suite, or nothing is waiting for a signature"
// @Failure		409	{object}	api.ErrorEnvelope	"conflict: the registry does not use tenant signing"
// @Router			/api/v1/tenants/{tenant_id}/registries/{registry_id}/apt/suites/{suite}/pending-release [get]
func (h *Handler) pendingReleaseHandler(regs RegistryLookup) gin.HandlerFunc {
	return func(c *gin.Context) {
		reg, suite, ok := signingRegistry(c, regs)
		if !ok {
			return
		}
		ctx := c.Request.Context()
		if err := h.regenerate(ctx, reg, suite); err != nil {
			if api.IsBucketNotConfigured(err) {
				api.WriteError(c, api.BucketNotConfiguredStatus, api.CodeBucketNotConfigured, api.BucketNotConfiguredMessage)
				return
			}
			api.WriteInternalError(c, err, "regenerate apt indexes")
			return
		}
		snap, err := h.Store.PendingSnapshot(ctx, reg.TenantID, reg.ID, suite)
		if errors.Is(err, aptpackage.ErrNotFound) {
			api.WriteError(c, http.StatusNotFound, api.CodeNotFound, "no Release file is waiting for a signature")
			return
		}
		if err != nil {
			api.WriteInternalError(c, err, "pending snapshot lookup")
			return
		}
		c.Header(revisionHeader, strconv.FormatInt(snap.Revision, 10))
		c.Data(http.StatusOK, "text/plain; charset=utf-8", snap.Release)
	}
}

// signed is what verified for an uploaded pair of signatures.
type signed struct {
	releaseGPG []byte
	inRelease  []byte
	signedBy   string
}

// verifyError is a signature document that does not verify.
type verifyError struct {
	field   string
	message string
}

func (e *verifyError) Error() string { return e.field + ": " + e.message }

// normalizeText is the text of a Release file as a cleartext signature covers
// it: no carriage returns, no trailing whitespace on a line and no trailing
// blank lines.
func normalizeText(b []byte) string {
	lines := strings.Split(strings.ReplaceAll(string(b), "\r\n", "\n"), "\n")
	for i, l := range lines {
		lines[i] = strings.TrimRight(l, " \t\r")
	}
	return strings.TrimRight(strings.Join(lines, "\n"), "\n")
}

// verifyUploaded checks the signature documents against release and the
// registered keys. Release.gpg must be armored, the cleartext signed InRelease
// must contain exactly release, and any document that is given must verify.
func verifyUploaded(keys []signingkeys.Key, release, releaseGPG, inRelease []byte) (signed, *verifyError) {
	var ids []string
	add := func(id string) {
		for _, have := range ids {
			if have == id {
				return
			}
		}
		ids = append(ids, id)
	}
	if len(releaseGPG) > 0 {
		if !bytes.HasPrefix(bytes.TrimSpace(releaseGPG), []byte(armoredSignatureHeader)) {
			return signed{}, &verifyError{"release_gpg", "Release.gpg must be an armored signature (gpg --armor --detach-sign); a binary signature is not accepted"}
		}
		v, err := signingkeys.VerifyDetached(keys, release, releaseGPG)
		if err != nil {
			return signed{}, &verifyError{"release_gpg", "the signature does not verify against the registry's signing keys: " + err.Error()}
		}
		add(v.SignerFingerprint)
	}
	if len(inRelease) > 0 {
		text, v, err := signingkeys.VerifyClearSigned(keys, inRelease)
		if err != nil {
			return signed{}, &verifyError{"in_release", "InRelease does not verify against the registry's signing keys: " + err.Error()}
		}
		if normalizeText(text) != normalizeText(release) {
			return signed{}, &verifyError{"in_release", "InRelease does not contain the pending Release file"}
		}
		add(v.SignerFingerprint)
	}
	return signed{releaseGPG: releaseGPG, inRelease: inRelease, signedBy: strings.Join(ids, ",")}, nil
}

// readSignatures reads the "release_gpg" and "in_release" fields of the
// multipart body, either of which may be missing but not both.
func readSignatures(c *gin.Context) (releaseGPG, inRelease []byte, ok bool) {
	badRequest := func(message string) {
		api.WriteError(c, http.StatusBadRequest, api.CodeBadRequest, message)
	}
	limit := 2*maxSignatureBytes + formAllowance
	if c.Request.ContentLength > limit {
		api.WriteError(c, http.StatusRequestEntityTooLarge, api.CodeBadRequest, "signatures too large")
		return nil, nil, false
	}
	c.Request.Body = io.NopCloser(registry.NewBoundedReader(c.Request.Body, limit))
	mr, err := c.Request.MultipartReader()
	if err != nil {
		badRequest("the body must be a multipart form with release_gpg and/or in_release: " + err.Error())
		return nil, nil, false
	}
	for {
		part, err := mr.NextPart()
		if errors.Is(err, io.EOF) {
			break
		}
		if errors.Is(err, registry.ErrTooLarge) {
			api.WriteError(c, http.StatusRequestEntityTooLarge, api.CodeBadRequest, "signatures too large")
			return nil, nil, false
		}
		if err != nil {
			badRequest(fmt.Sprintf("invalid multipart upload: %v", err))
			return nil, nil, false
		}
		data, err := registry.ReadAllBounded(part, -1, maxSignatureBytes)
		if errors.Is(err, registry.ErrTooLarge) {
			api.WriteError(c, http.StatusRequestEntityTooLarge, api.CodeBadRequest, "signature too large")
			return nil, nil, false
		}
		if err != nil {
			badRequest(fmt.Sprintf("invalid multipart upload: %v", err))
			return nil, nil, false
		}
		switch part.FormName() {
		case "release_gpg":
			releaseGPG = data
		case "in_release":
			inRelease = data
		}
	}
	if len(releaseGPG) == 0 && len(inRelease) == 0 {
		badRequest("send the signature as the \"release_gpg\" field (armored Release.gpg), the \"in_release\" field (InRelease), or both")
		return nil, nil, false
	}
	return releaseGPG, inRelease, true
}

// @Summary		Upload the signatures of a suite's pending Release file
// @Description	Requires the `admin` role on `tenant_id`, and a license that includes hosted
// @Description	registries for the organization. Multipart form: "release_gpg" (the armored
// @Description	detached signature of the pending Release file, which apt reads as
// @Description	Release.gpg) and/or "in_release" (the cleartext signed InRelease, which must
// @Description	contain exactly the pending Release file). kurra verifies every document it is
// @Description	given against the public keys registered on the registry, with the strict
// @Description	policy (no SHA-1, DSA or RSA below 2048 bits), never signs, and on success serves
// @Description	the Release file with the documents, byte for byte, as Release.gpg and
// @Description	InRelease. The optional `revision` query parameter names the revision that was
// @Description	signed: a different pending revision, or a signature that verifies an older
// @Description	Release file, is a 409 (a newer change replaced the one that was signed). A
// @Description	signature that does not verify against any registered key is a 422.
// @Tags			publish
// @Accept			mpfd
// @Produce		json
// @Security		BearerAuth
// @Param			tenant_id		path	string	true	"Tenant ID"
// @Param			registry_id		path	string	true	"Hosted apt registry ID"
// @Param			suite			path	string	true	"Suite"
// @Param			revision		query	int		false	"Revision of the Release file that was signed"
// @Param			release_gpg		formData	file	false	"Armored detached signature of the Release file"
// @Param			in_release		formData	file	false	"Cleartext signed Release file"
// @Success		200	{object}	object	"{ok, suite, revision, state, signed_by}"
// @Failure		400	{object}	api.ErrorEnvelope	"bad_request: no signature given"
// @Failure		403	{object}	api.ErrorEnvelope	"forbidden: not licensed"
// @Failure		404	{object}	api.ErrorEnvelope	"not_found: unknown registry or suite, or nothing is waiting for a signature"
// @Failure		409	{object}	api.ErrorEnvelope	"conflict: stale_pending, or the registry does not use tenant signing"
// @Failure		413	{object}	api.ErrorEnvelope	"signature too large"
// @Failure		422	{object}	api.ErrorEnvelope	"validation_error: a signature does not verify"
// @Router			/api/v1/tenants/{tenant_id}/registries/{registry_id}/apt/suites/{suite}/pending-release/signature [put]
func (h *Handler) signatureHandler(regs RegistryLookup) gin.HandlerFunc {
	return func(c *gin.Context) {
		reg, suite, ok := signingRegistry(c, regs)
		if !ok {
			return
		}
		if !h.licensed(c, "activating a signed apt Release file") {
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
		releaseGPG, inRelease, ok := readSignatures(c)
		if !ok {
			return
		}

		if err := h.regenerate(ctx, reg, suite); err != nil {
			api.WriteInternalError(c, err, "regenerate apt indexes")
			return
		}
		pending, err := h.Store.PendingSnapshot(ctx, reg.TenantID, reg.ID, suite)
		if errors.Is(err, aptpackage.ErrNotFound) {
			api.WriteError(c, http.StatusNotFound, api.CodeNotFound, "no Release file is waiting for a signature")
			return
		}
		if err != nil {
			api.WriteInternalError(c, err, "pending snapshot lookup")
			return
		}
		stale := func() {
			api.WriteError(c, http.StatusConflict, api.CodeConflict,
				fmt.Sprintf("stale_pending: the signature is not for the pending Release file (revision %d); fetch it again and sign that one", pending.Revision))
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
		verified, verr := verifyUploaded(keys, pending.Release, releaseGPG, inRelease)
		if verr != nil {
			// A signature of an older Release file is a race with a newer
			// change, not a bad signature.
			if h.signsOlderSnapshot(c, reg, suite, pending.Revision, keys, releaseGPG, inRelease) {
				stale()
				return
			}
			api.WriteError(c, http.StatusUnprocessableEntity, api.CodeValidationError, verr.message,
				api.FieldError{Field: verr.field, Message: verr.message})
			return
		}

		activated, err := h.Store.ActivatePending(ctx, reg.TenantID, reg.ID, suite, pending.Revision, verified.releaseGPG, verified.inRelease, verified.signedBy)
		switch {
		case errors.Is(err, aptpackage.ErrStalePending):
			stale()
			return
		case errors.Is(err, aptpackage.ErrNoPending):
			api.WriteError(c, http.StatusNotFound, api.CodeNotFound, "no Release file is waiting for a signature")
			return
		case err != nil:
			api.WriteInternalError(c, err, "activate apt snapshot")
			return
		}
		c.JSON(http.StatusOK, gin.H{"ok": true, "suite": suite, "revision": activated.Revision, "state": activated.State, "signed_by": activated.SignedBy})
	}
}

// signsOlderSnapshot reports whether the signatures verify one of the suite's
// last snapshots other than the pending one.
func (h *Handler) signsOlderSnapshot(c *gin.Context, reg registries.Registry, suite string, pendingRevision int64, keys []signingkeys.Key, releaseGPG, inRelease []byte) bool {
	recent, err := h.Store.RecentSnapshots(c.Request.Context(), reg.TenantID, reg.ID, suite, 10)
	if err != nil {
		return false
	}
	for _, s := range recent {
		if s.Revision == pendingRevision {
			continue
		}
		if _, verr := verifyUploaded(keys, s.Release, releaseGPG, inRelease); verr == nil {
			return true
		}
	}
	return false
}
