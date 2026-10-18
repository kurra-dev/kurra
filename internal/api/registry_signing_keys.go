package api

import (
	"encoding/base64"
	"errors"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/signingkeys"
)

const maxSigningKeyLabelLen = 200

// mirrorKeyEcosystems are the ecosystems whose mirrors check what the upstream
// publishes against keys the tenant registers, because the upstream has no
// published list of its own (npm, NuGet and Go publish theirs).
var mirrorKeyEcosystems = map[string]bool{
	registries.Apt: true, registries.RPM: true, registries.Apk: true, registries.Maven: true, registries.Helm: true,
	registries.Docker: true,
}

// signingKeysApply reports whether reg can hold signing keys: a hosted
// registry, whose keys verify uploads, or a mirror of an ecosystem in
// mirrorKeyEcosystems, whose keys verify what its upstream publishes.
func signingKeysApply(reg registries.Registry) bool {
	return reg.Kind == registries.KindHosted || mirrorKeyEcosystems[reg.Ecosystem]
}

// imageKeysApply reports whether reg is a mirror whose images or charts are
// signed with cosign or Notation: a docker mirror, or a helm mirror addressed by
// hostname, which is an OCI registry.
func imageKeysApply(reg registries.Registry) bool {
	if reg.Kind != registries.KindMirror {
		return false
	}
	switch reg.Ecosystem {
	case registries.Docker:
		return true
	case registries.Helm:
		mode, _ := registries.AddressingFor(reg.Ecosystem, reg.Settings)
		return mode == registries.AddressingHostname
	}
	return false
}

// apkFirstKeyWarning is said when the key registered is a hosted apk
// registry's first: until then a package is accepted unchecked.
const apkFirstKeyWarning = "this is the registry's first RSA signing key, which turns signature checking on: from now on every package uploaded must carry a signature one of the registered keys verifies, and an upload that carries none is refused with 422"

const signingKeysScopeMessage = "signing keys apply to hosted registries and to apt, rpm, apk, maven, helm and docker mirrors; this registry's upstream publishes its own keys or signs nothing"

type addSigningKeyRequest struct {
	// Label is a free-form name for the key(s), for example "release".
	// For an rsa key it is the key name an apk signature refers to, for
	// example "alpine-devel@lists.alpinelinux.org-4a6a0840".
	Label string `json:"label,omitempty"`
	// KeyType is "openpgp" (the default), "rsa", "cosign" or "notation".
	KeyType string `json:"key_type,omitempty" enums:"openpgp,rsa,cosign,notation"`
	// PublicKey is an OpenPGP public keyring, ASCII-armored or the binary
	// form base64-encoded; for key_type rsa, one RSA public key as PEM
	// (PKIX or PKCS#1); for key_type cosign, one ECDSA P-256 or RSA public
	// key as PEM (PKIX), the cosign.pub of a key pair; for key_type notation,
	// one or more X.509 certificates as PEM. Private key material is refused.
	PublicKey string `json:"public_key"`
} //@name AddSigningKeyRequest

func writeSigningKeyError(c *gin.Context, err error, what string) {
	switch {
	case errors.Is(err, signingkeys.ErrNotFound):
		WriteError(c, http.StatusNotFound, CodeNotFound, "not found")
	case errors.Is(err, signingkeys.ErrRegistryInactive):
		WriteError(c, http.StatusConflict, CodeConflict, "registry is removed; restore it before adding signing keys")
	case errors.Is(err, signingkeys.ErrDuplicate):
		WriteError(c, http.StatusConflict, CodeConflict, "a key with this fingerprint is already registered on this registry",
			FieldError{Field: "public_key", Message: "already registered"})
	case errors.Is(err, signingkeys.ErrAlreadyRevoked):
		WriteError(c, http.StatusConflict, CodeConflict, "key is already revoked")
	case errors.Is(err, signingkeys.ErrPrivateKey):
		validationFailure(c, "public_key", "must be a public key; private key material is never accepted")
	case errors.Is(err, signingkeys.ErrInvalidKey), errors.Is(err, signingkeys.ErrKeyExpired),
		errors.Is(err, signingkeys.ErrKeyRevoked), errors.Is(err, signingkeys.ErrWeakKey),
		errors.Is(err, signingkeys.ErrWeakHash):
		validationFailure(c, "public_key", strings.TrimPrefix(err.Error(), "signingkeys: "))
	default:
		WriteInternalError(c, err, what)
	}
}

// decodePublicKey returns the keyring bytes from an armored string or a
// base64 binary keyring.
func decodePublicKey(s string) ([]byte, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil, false
	}
	if strings.HasPrefix(s, "-----BEGIN") {
		return []byte(s), true
	}
	b, err := base64.StdEncoding.DecodeString(s)
	return b, err == nil
}

func recordSigningKeyAudit(c *gin.Context, deps Deps, action string, reg registries.Registry, k signingkeys.Key) {
	recordRegistryAudit(c, deps, action, reg, " signing_key_id="+k.ID+" fingerprint="+k.Fingerprint)
}

// addSigningKeyHandler registers public keys on a hosted registry, or on a mirror of apt, rpm, apk, maven, helm or docker.
//
// @Summary		Register signing keys on a registry
// @Description	Requires the `registries:admin` permission on `tenant_id`. On a hosted registry the keys
// @Description	verify what is uploaded to it, and a license that includes hosted registries is required; on
// @Description	an apt, rpm, apk, maven, helm or docker mirror they verify what its upstream publishes, and no license is
// @Description	required. `public_key` is an OpenPGP public keyring, ASCII-armored or the binary
// @Description	form base64-encoded; every primary key in it is registered, all or none. kurra only verifies
// @Description	signatures against these keys and never holds private keys: a keyring containing private key
// @Description	material, an expired or revoked key, RSA below 2048 bits, DSA, or binding signatures made with
// @Description	SHA-1, MD5 or RIPEMD-160 is refused with 422. Only the public key is stored. A fingerprint already
// @Description	registered on the registry (revoked or not) is a 409. Other mirrors publish their own keys or sign nothing, and take none.
// @Description	With `key_type` `rsa`, `public_key` is one RSA public key as PEM (PKIX or PKCS#1), at least 2048
// @Description	bits, used for Alpine apk index signatures; it is stored as PKIX and `label` is its key name.
// @Description	With `key_type` `cosign`, `public_key` is one ECDSA P-256 or RSA (2048 bits or more) public key
// @Description	as PEM (PKIX), the cosign.pub of a key pair, used to check the key-based cosign signatures of
// @Description	images on a docker mirror or an OCI helm mirror; it is stored as PKIX.
// @Description	With `key_type` `notation`, `public_key` is one or more X.509 certificates as PEM, all registered or
// @Description	none, which a Notation signature of an image on a docker mirror or an OCI helm mirror must be trusted
// @Description	from: it is trusted when its certificate chain contains one of them. Each may be a CA, an intermediate
// @Description	or a signing certificate. A certificate that has expired, an RSA key below 2048 bits, a curve other than
// @Description	P-256, P-384 and P-521, or private key material is refused with 422. Revocation is not checked.
// @Description	On a hosted apk registry the first RSA key turns signature checking on: until then a package is accepted unchecked,
// @Description	and from then on every upload must carry a signature one of the keys verifies. The response then carries a
// @Description	`warnings` entry saying so.
// @Tags			registries
// @Accept			json
// @Produce		json
// @Security		BearerAuth
// @Param			tenant_id	path	string					true	"Tenant ID"
// @Param			registry_id	path	string					true	"Registry ID"
// @Param			body		body	addSigningKeyRequest	true	"Public key"
// @Success		201	{object}	object{data=[]signingkeys.Key,warnings=[]string}
// @Failure		400	{object}	ErrorEnvelope	"bad_request: malformed body"
// @Failure		403	{object}	ErrorEnvelope	"forbidden: tenant mismatch or insufficient permission; quota_exceeded: the license does not include hosted registries"
// @Failure		404	{object}	ErrorEnvelope	"not_found"
// @Failure		409	{object}	ErrorEnvelope	"conflict: fingerprint already registered, or the registry is removed"
// @Failure		422	{object}	ErrorEnvelope	"validation_error: unusable key, or the registry cannot hold signing keys"
// @Failure		500	{object}	ErrorEnvelope	"internal_error"
// @Router			/api/v1/tenants/{tenant_id}/registries/{registry_id}/signing-keys [post]
func addSigningKeyHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		tenantID := c.Param("tenant_id")
		if !SameAdminTenant(c, tenantID) {
			return
		}
		var req addSigningKeyRequest
		if err := c.ShouldBindJSON(&req); err != nil {
			WriteError(c, http.StatusBadRequest, CodeBadRequest, "invalid request body")
			return
		}
		ctx := c.Request.Context()
		reg, err := deps.Registries.GetAny(ctx, tenantID, c.Param("registry_id"))
		if err != nil {
			writeRegistryError(c, err, "get registry")
			return
		}
		if !signingKeysApply(reg) {
			validationFailure(c, "registry_id", signingKeysScopeMessage)
			return
		}
		if len(req.Label) > maxSigningKeyLabelLen {
			validationFailure(c, "label", "is too long")
			return
		}
		// An apk index is signed with RSA keys named by file, every other
		// ecosystem's with OpenPGP keys.
		isApk := reg.Ecosystem == registries.Apk
		if isApk && req.KeyType != signingkeys.KeyTypeRSA {
			validationFailure(c, "key_type", "apk registries take RSA keys only: set key_type to rsa")
			return
		}
		if !isApk && req.KeyType == signingkeys.KeyTypeRSA {
			validationFailure(c, "key_type", "rsa keys apply to apk registries only")
			return
		}
		// A container image is signed with a cosign key or a Notation certificate.
		// A docker mirror checks nothing else, and a helm mirror takes them only
		// for the charts of an OCI registry; a classic chart repository has no
		// image signature.
		isImageKey := req.KeyType == signingkeys.KeyTypeCosign || req.KeyType == signingkeys.KeyTypeNotation
		if isImageKey && !imageKeysApply(reg) {
			validationFailure(c, "key_type", "cosign keys and notation certificates apply to docker mirrors and to helm mirrors of an OCI registry only")
			return
		}
		if reg.Kind == registries.KindMirror && reg.Ecosystem == registries.Docker && !isImageKey {
			validationFailure(c, "key_type", "docker mirrors take cosign keys and notation certificates only: set key_type to cosign or notation")
			return
		}
		var parsed []signingkeys.ParsedKey
		switch req.KeyType {
		case "", signingkeys.KeyTypeOpenPGP:
			raw, ok := decodePublicKey(req.PublicKey)
			if !ok {
				validationFailure(c, "public_key", "is required: an armored public key or a base64 binary keyring")
				return
			}
			parsed, err = signingkeys.Parse(raw)
		case signingkeys.KeyTypeRSA:
			if strings.TrimSpace(req.PublicKey) == "" {
				validationFailure(c, "public_key", "is required: a PEM encoded RSA public key")
				return
			}
			var pk signingkeys.ParsedKey
			if pk, err = signingkeys.ParseRSA([]byte(strings.TrimSpace(req.PublicKey))); err == nil {
				parsed = []signingkeys.ParsedKey{pk}
			}
		case signingkeys.KeyTypeCosign:
			if strings.TrimSpace(req.PublicKey) == "" {
				validationFailure(c, "public_key", "is required: a PEM encoded ECDSA P-256 or RSA public key")
				return
			}
			var pk signingkeys.ParsedKey
			if pk, err = signingkeys.ParseCosign([]byte(strings.TrimSpace(req.PublicKey))); err == nil {
				parsed = []signingkeys.ParsedKey{pk}
			}
		case signingkeys.KeyTypeNotation:
			if strings.TrimSpace(req.PublicKey) == "" {
				validationFailure(c, "public_key", "is required: one or more PEM encoded X.509 certificates")
				return
			}
			parsed, err = signingkeys.ParseNotation([]byte(strings.TrimSpace(req.PublicKey)))
		default:
			validationFailure(c, "key_type", "must be openpgp, rsa, cosign or notation")
			return
		}
		if err != nil {
			writeSigningKeyError(c, err, "parse signing key")
			return
		}
		// Keys on a mirror are part of verifying what it caches, which every build
		// does; only hosting a registry is licensed.
		if reg.Kind == registries.KindHosted && !requireHostedLicense(c, deps) {
			return
		}
		turnsOnChecking := false
		if isApk && reg.Kind == registries.KindHosted {
			existing, err := deps.SigningKeys.List(ctx, tenantID, reg.ID)
			if err != nil {
				WriteInternalError(c, err, "list signing keys")
				return
			}
			turnsOnChecking = len(signingkeys.RSAKeys(existing)) == 0
		}
		keys, err := deps.SigningKeys.Add(ctx, tenantID, reg.ID, req.Label, PrincipalFrom(c).UserID, parsed)
		if err != nil {
			writeSigningKeyError(c, err, "add signing key")
			return
		}
		for _, k := range keys {
			recordSigningKeyAudit(c, deps, audit.ActionSigningKeyAdd, reg, k)
		}
		resp := gin.H{"data": keys}
		if turnsOnChecking {
			resp["warnings"] = []string{apkFirstKeyWarning}
		}
		c.JSON(http.StatusCreated, resp)
	}
}

// listSigningKeysHandler lists a registry's signing keys.
//
// @Summary		List a registry's signing keys
// @Description	Requires the `registries:admin` permission on `tenant_id`. Revoked keys are included
// @Description	with `revoked_at` set. Works whatever the license state.
// @Tags			registries
// @Produce		json
// @Security		BearerAuth
// @Param			tenant_id	path	string	true	"Tenant ID"
// @Param			registry_id	path	string	true	"Registry ID"
// @Success		200	{object}	object{data=[]signingkeys.Key}
// @Failure		403	{object}	ErrorEnvelope	"forbidden: tenant mismatch or insufficient permission"
// @Failure		404	{object}	ErrorEnvelope	"not_found"
// @Failure		422	{object}	ErrorEnvelope	"validation_error: the registry cannot hold signing keys"
// @Failure		500	{object}	ErrorEnvelope	"internal_error"
// @Router			/api/v1/tenants/{tenant_id}/registries/{registry_id}/signing-keys [get]
func listSigningKeysHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		tenantID := c.Param("tenant_id")
		if !SameAdminTenant(c, tenantID) {
			return
		}
		ctx := c.Request.Context()
		reg, err := deps.Registries.GetAny(ctx, tenantID, c.Param("registry_id"))
		if err != nil {
			writeRegistryError(c, err, "get registry")
			return
		}
		if !signingKeysApply(reg) {
			validationFailure(c, "registry_id", signingKeysScopeMessage)
			return
		}
		keys, err := deps.SigningKeys.List(ctx, tenantID, reg.ID)
		if err != nil {
			writeSigningKeyError(c, err, "list signing keys")
			return
		}
		if keys == nil {
			keys = []signingkeys.Key{}
		}
		c.JSON(http.StatusOK, gin.H{"data": keys})
	}
}

// revokeSigningKeyHandler revokes a registered key.
//
// @Summary		Revoke a signing key
// @Description	Requires the `registries:admin` permission on `tenant_id`. The key stays listed with
// @Description	`revoked_at` set and is no longer used to verify signatures. Works whatever the license
// @Description	state and the registry's state. Revoking twice is a 409.
// @Tags			registries
// @Produce		json
// @Security		BearerAuth
// @Param			tenant_id	path	string	true	"Tenant ID"
// @Param			registry_id	path	string	true	"Registry ID"
// @Param			key_id		path	string	true	"Signing key ID"
// @Success		200	{object}	signingkeys.Key
// @Failure		403	{object}	ErrorEnvelope	"forbidden: tenant mismatch or insufficient permission"
// @Failure		404	{object}	ErrorEnvelope	"not_found"
// @Failure		409	{object}	ErrorEnvelope	"conflict: already revoked"
// @Failure		500	{object}	ErrorEnvelope	"internal_error"
// @Router			/api/v1/tenants/{tenant_id}/registries/{registry_id}/signing-keys/{key_id}/revoke [post]
func revokeSigningKeyHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		tenantID := c.Param("tenant_id")
		if !SameAdminTenant(c, tenantID) {
			return
		}
		ctx := c.Request.Context()
		reg, err := deps.Registries.GetAny(ctx, tenantID, c.Param("registry_id"))
		if err != nil {
			writeRegistryError(c, err, "get registry")
			return
		}
		k, err := deps.SigningKeys.Revoke(ctx, tenantID, reg.ID, c.Param("key_id"))
		if err != nil {
			writeSigningKeyError(c, err, "revoke signing key")
			return
		}
		recordSigningKeyAudit(c, deps, audit.ActionSigningKeyRevoke, reg, k)
		c.JSON(http.StatusOK, k)
	}
}
