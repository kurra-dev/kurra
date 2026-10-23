package mavenhosted

import (
	"context"
	"crypto/md5"  //nolint:gosec // Maven's long-established checksum sidecar, not a security boundary
	"crypto/sha1" //nolint:gosec // ditto
	"crypto/sha256"
	"crypto/sha512"
	"encoding/base64"
	"encoding/hex"
	"encoding/xml"
	"errors"
	"fmt"
	"hash"
	"io"
	"log/slog"
	"net/http"
	"os"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/mavenpackage"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/tombstones"
)

// spooled is a request body streamed to a temporary file while it was hashed.
type spooled struct {
	file *os.File
	size int64

	sha1, md5, sha256, sha512 string // hex
}

// close removes the temporary file.
func (s *spooled) close() {
	if s.file != nil {
		_ = s.file.Close()
		_ = os.Remove(s.file.Name())
	}
}

// fill copies r into a temporary file, hashing as it goes. The caller closes
// the spooled body, also after an error.
func (s *spooled) fill(r io.Reader) error {
	tmp, err := os.CreateTemp("", "kurra-maven-deploy-*")
	if err != nil {
		return fmt.Errorf("create temp file: %w", err)
	}
	s.file = tmp

	h1, hm, h256, h512 := sha1.New(), md5.New(), sha256.New(), sha512.New() //nolint:gosec // see the crypto/sha1 import comment // nosemgrep: go.lang.security.audit.crypto.use_of_weak_crypto.use-of-sha1, go.lang.security.audit.crypto.use_of_weak_crypto.use-of-md5
	sinks := []io.Writer{tmp}
	for _, h := range []hash.Hash{h1, hm, h256, h512} {
		sinks = append(sinks, h)
	}
	n, err := io.Copy(io.MultiWriter(sinks...), r)
	if err != nil {
		return err
	}
	s.size = n
	s.sha1, s.md5 = hex.EncodeToString(h1.Sum(nil)), hex.EncodeToString(hm.Sum(nil))
	s.sha256, s.sha512 = hex.EncodeToString(h256.Sum(nil)), hex.EncodeToString(h512.Sum(nil))
	return nil
}

// reader reads the spooled bytes from the start.
func (s *spooled) reader() (io.Reader, error) {
	if _, err := s.file.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}
	return io.LimitReader(s.file, s.size), nil
}

// bytes returns the spooled bytes, which must be at most limit.
func (s *spooled) bytes(limit int64) ([]byte, error) {
	r, err := s.reader()
	if err != nil {
		return nil, err
	}
	return io.ReadAll(io.LimitReader(r, limit))
}

// spoolBody streams the request body to a temporary file, bounded by limit
// against Content-Length and as bytes arrive. It writes 413 or 400 and returns
// false when it cannot.
func spoolBody(c *gin.Context, limit int64) (*spooled, bool) {
	tooLarge := func() (*spooled, bool) {
		c.String(http.StatusRequestEntityTooLarge, fmt.Sprintf("file too large: the limit is %d bytes", limit))
		return nil, false
	}
	if c.Request.ContentLength > limit {
		return tooLarge()
	}
	sp := &spooled{}
	if err := sp.fill(registry.NewBoundedReader(c.Request.Body, limit)); err != nil {
		sp.close()
		if errors.Is(err, registry.ErrTooLarge) {
			return tooLarge()
		}
		c.String(http.StatusBadRequest, "read body: "+err.Error())
		return nil, false
	}
	return sp, true
}

// HandlePut serves `mvn deploy`'s and Gradle's PUT of one repository file:
// content, a checksum sidecar, a detached signature, a Sigstore bundle or
// maven-metadata.xml.
//
// Content is streamed to a temporary file while it is hashed and stored
// content-addressed under the registry's storage prefix, once a pending claim
// on its path is held. A new version is staged: none of its files is served and
// metadata does not list it until the client commits it by uploading
// maven-metadata.xml, which is what both clients do last. See
// docs/maven/README.md.
//
// @Summary		mvn deploy
// @Description	PUT of one Maven 2 layout path to a hosted registry. A new version starts
// @Description	staged, invisible to readers; the artifact-level maven-metadata.xml the client
// @Description	uploads last commits it, and it becomes available as soon as none of its files
// @Description	is still being written. Re-running an interrupted deploy is safe: an identical
// @Description	file answers 201 and changes nothing, and the principal that holds a staged
// @Description	version may replace its files. A file of a version that is already available
// @Description	never changes: different bytes answer 409. Another principal deploying a staged
// @Description	version answers 409 until the first one's lease (one hour after its last write)
// @Description	expires, so use a distinct token per pipeline. A removed release can never be
// @Description	deployed again (409). Checksum sidecars (.sha1, .md5, .sha256, .sha512) are
// @Description	checked against the deployed file (400 on a mismatch) and not stored: kurra
// @Description	serves the digests it computed. Signatures (.asc) and Sigstore bundles
// @Description	(.sigstore.json) are stored and served as deployed. The registry's version policy
// @Description	decides whether release or snapshot versions are accepted, and its signature
// @Description	policy whether a version needs verified signatures before it becomes available.
// @Description	A request without a valid token gets 401 with a Basic challenge. The token
// @Description	needs the maven:publish permission (403 otherwise) and the hosted-registry
// @Description	license is required; a mirror answers 405. Every attempt is audited: each file
// @Description	stored (and one found already stored), the version becoming available, and each
// @Description	refusal with the coordinates it named and the reason given. With strict mode on
// @Description	(the default) the groupId must be covered by one of the registry's reservations,
// @Description	or the first file is a 403. The first file of an artifact the registry does not
// @Description	hold yet is checked against the tenant's Maven mirrors: when one serves its
// @Description	maven-metadata.xml the deploy is a 409 naming the mirror, unless a
// @Description	`registries:admin` user recorded a shadow override for the groupId:artifactId.
// @Description	Once a version is available the artifact is recorded as hosted, and the
// @Description	tenant's mirrors stop serving it.
// @Tags			maven
// @Security		BasicAuth
// @Param			slug	path	string	true	"Registry slug"
// @Param			path	path	string	true	"Maven 2 repository layout path"
// @Success		201	{string}	string	"deployed"
// @Failure		400	{string}	string	"invalid path, checksum or metadata, a version the registry does not accept, or a signature that does not verify"
// @Failure		403	{string}	string	"missing the maven:publish permission, not licensed, or strict mode is on and no reservation covers the groupId"
// @Failure		404	{string}	string	"unknown registry"
// @Failure		405	{string}	string	"the registry is a mirror"
// @Failure		409	{string}	string	"different bytes at a published path, a removed version, a version deployed by another principal, or an artifact a mirror of the tenant already serves and that has no override"
// @Failure		413	{string}	string	"file too large"
// @Failure		503	{string}	string	"a deploy of this file is in progress"
// @Router			/maven/{slug}/{path} [put]
func (e *Handler) HandlePut(c *gin.Context) {
	reg := api.RegistryFrom(c)
	p, err := mavenpackage.ParsePath(strings.Trim(c.Param("path"), "/"))
	name, version := coordinates(p)
	defer e.auditWrites(c, reg, opDeploy, name, version)()
	if !requirePublishPermission(c) || !e.requireHostedLicensed(c) {
		return
	}
	if err != nil {
		c.String(http.StatusBadRequest, "invalid maven path")
		return
	}
	switch p.Kind {
	case mavenpackage.PathMetadata:
		e.putMetadata(c, reg, p)
	case mavenpackage.PathFile:
		e.putFile(c, reg, p)
	default:
		c.String(http.StatusBadRequest, "not a Maven 2 repository layout path")
	}
}

// versionPolicyAllows refuses a snapshot deploy to a release registry and the
// reverse.
func versionPolicyAllows(c *gin.Context, reg registries.Registry, p mavenpackage.Path) bool {
	switch policy := registries.MavenVersionPolicy(reg.Settings); {
	case policy == registries.VersionPolicyRelease && p.Snapshot:
		c.String(http.StatusBadRequest, "this registry accepts release versions only; "+p.Version+" is a snapshot")
		return false
	case policy == registries.VersionPolicySnapshot && !p.Snapshot:
		c.String(http.StatusBadRequest, "this registry accepts snapshot versions only; "+p.Version+" is a release")
		return false
	}
	return true
}

func (e *Handler) putFile(c *gin.Context, reg registries.Registry, p mavenpackage.Path) {
	if !versionPolicyAllows(c, reg, p) {
		return
	}
	attestations := registries.AttestationPolicy(reg.Settings)
	if attestations == registries.AttestationsRequireValid && e.Provenance == nil {
		c.String(http.StatusForbidden, requireVerifierMessage)
		return
	}
	limit := e.maxDeployBytes()
	switch {
	case p.Checksum != "":
		limit = maxChecksumBytes
	case p.FileKind != mavenpackage.KindContent:
		limit = maxSidecarBytes
	}
	sp, ok := spoolBody(c, limit)
	if !ok {
		return
	}
	defer sp.close()

	if p.Checksum != "" {
		e.putChecksum(c, reg, p, sp)
		return
	}

	ctx := c.Request.Context()
	principal := api.PrincipalFrom(c)
	versionKey, snapshot, err := mavenpackage.ParseVersion(p.Version)
	if err != nil {
		c.String(http.StatusBadRequest, "invalid maven path")
		return
	}

	// Checked once the whole body has been read, so the client is still
	// listening when the refusal arrives.
	if !e.checkReserved(c, reg, p.GroupID+":"+p.ArtifactID) || !e.checkGuardrail(c, reg, p.GroupID, p.ArtifactID) {
		return
	}
	// A signature or bundle only vouches for a content file, which is decided.
	if p.FileKind == mavenpackage.KindContent && !e.checkGovernance(c, reg, p, sp) {
		return
	}

	// A POM states the coordinate its bytes belong to; it must match the path
	// it is deployed under, so an attested artifact cannot be re-published under
	// another groupId. A parent-inherited (empty) field is tolerated.
	if p.FileKind == mavenpackage.KindContent && strings.HasSuffix(p.FilePath, ".pom") {
		raw, err := sp.bytes(e.maxDeployBytes())
		if err != nil {
			e.storageFailed(c, "read "+p.FilePath, err)
			return
		}
		var pom pomCoordinates
		if err := xml.Unmarshal(raw, &pom); err != nil {
			c.String(http.StatusBadRequest, "invalid POM: "+err.Error())
			return
		}
		if mismatch(pom.GroupID, p.GroupID) || mismatch(pom.ArtifactID, p.ArtifactID) || mismatch(pom.Version, p.Version) {
			c.String(http.StatusBadRequest, "the POM names "+pom.GroupID+":"+pom.ArtifactID+":"+pom.Version+" but its path is "+p.GroupID+":"+p.ArtifactID+":"+p.Version)
			return
		}
	}

	file := mavenpackage.File{
		Path: p.FilePath, Kind: p.FileKind, ContentDigest: sp.sha256, SHA1: sp.sha1, MD5: sp.md5, SHA512: sp.sha512, SizeBytes: sp.size,
	}
	var pair pairCheck
	if p.FileKind != mavenpackage.KindSigstore {
		pair, err = e.verifyAtPut(ctx, principal, reg, p, sp)
		if err != nil {
			e.storageFailed(c, "verify "+p.FilePath, err)
			return
		}
		if pair.failure != "" && pair.counterpartReady {
			c.String(http.StatusBadRequest, "signature check failed: "+pair.failure)
			return
		}
		file.SigState, file.SigVerifiedDigest = pair.state, pair.verifiedDigest
	} else {
		// A bundle is judged against its file when the version is committed.
		file.SigState = mavenpackage.SigUnverified
	}

	req := mavenpackage.ClaimRequest{
		GroupID: p.GroupID, ArtifactID: p.ArtifactID, Version: p.Version, VersionKey: versionKey, Snapshot: snapshot,
		Principal: principalKey(principal), File: file,
		BuildTimestamp: p.BuildTimestamp, BuildNumber: p.BuildNumber,
		LeaseTTL: e.leaseTTL(), ClaimGrace: e.claimGrace(),
	}
	if pair.sigPath != "" {
		// Recorded by the claim itself: written afterwards, the stored
		// signature would vouch for the old bytes while the new ones are
		// already served.
		req.Signature = &mavenpackage.SignatureVerdict{Path: pair.sigPath, SignatureDigest: pair.sigDigest, State: pair.sigState}
	}
	claim, err := e.Store.ClaimFile(ctx, reg.TenantID, reg.ID, req)
	switch {
	case err == nil:
		promoted, ok := e.writeClaimedFile(c, reg, p, claim, sp, promotionCheck(reg))
		if !ok {
			return
		}
		e.recordVerdict(ctx, reg, pair.verdict)
		e.reportFile(c, reg, p, file, true)
		if promoted {
			name, version := coordinates(p)
			e.reportAvailable(c, reg, name, version, "committed=true last_file="+strconv.Quote(auditText(p.FilePath)))
		}
	case errors.Is(err, mavenpackage.ErrUnchanged):
		// A re-run of an interrupted deploy: nothing to write. It heals an
		// artifact whose recording failed.
		e.reportFile(c, reg, p, file, false)
		e.healEverHosted(ctx, reg, principal, p)
	default:
		e.claimFailed(c, p, err)
		return
	}

	// Under accept a bundle is verified and recorded as soon as its file is
	// there; under require-valid that happens when the version is committed,
	// and under ignore the bundle is only stored.
	if attestations == registries.AttestationsAccept {
		e.ingestSigstore(ctx, principal, reg, p)
	}
	c.String(http.StatusCreated, "deployed")
}

// writeClaimedFile writes the spooled bytes to their content-addressed key
// with no transaction or lock held and completes the claim. It answers the
// request and returns ok false on failure; promoted says the completed file was
// the last one a committed version waited for, so it became available.
func (e *Handler) writeClaimedFile(c *gin.Context, reg registries.Registry, p mavenpackage.Path, claim mavenpackage.Claim, sp *spooled, check mavenpackage.PromotionCheck) (promoted, ok bool) {
	ctx := c.Request.Context()
	principal := api.PrincipalFrom(c)
	// PutBlob leaves an existing object at the content-addressed key alone and
	// never deletes it on failure, because another file with the same bytes
	// may rely on it.
	data, err := sp.reader()
	if err == nil {
		art := blobArtifact(reg, p.GroupID, p.ArtifactID, p.Version, p.FilePath, sp.sha256)
		err = e.Gateway.PutBlob(ctx, principal, art, data, cache.BlobInfo{
			Size: sp.size, SHA256: sp.sha256, SHA1: sp.sha1, SRI: "sha512-" + sha512SRI(sp.sha512),
		})
	}
	if err != nil {
		e.Store.AbandonFile(context.WithoutCancel(ctx), claim)
		e.storageFailed(c, "deploy "+p.FilePath, err)
		return false, false
	}
	done, err := e.Store.CompleteFile(ctx, claim, check)
	if err != nil {
		e.claimFailed(c, p, err)
		return false, false
	}
	return done.Promoted, true
}

// sha512SRI converts a hex sha512 to the base64 form of a subresource
// integrity string.
func sha512SRI(hexDigest string) string {
	raw, err := hex.DecodeString(hexDigest)
	if err != nil {
		return ""
	}
	return base64.StdEncoding.EncodeToString(raw)
}

// storageFailed answers a storage or lookup error during a deploy.
func (e *Handler) storageFailed(c *gin.Context, what string, err error) {
	if api.IsBucketNotConfigured(err) {
		c.String(api.BucketNotConfiguredStatus, api.BucketNotConfiguredMessage)
		return
	}
	slog.WarnContext(c.Request.Context(), "maven deploy failed", "what", what, "err", err)
	c.String(http.StatusBadGateway, "deploy failed")
}

// claimFailed maps a store error of a deploy to the status a Maven client
// should see.
func (e *Handler) claimFailed(c *gin.Context, p mavenpackage.Path, err error) {
	switch {
	case errors.Is(err, mavenpackage.ErrFileExists):
		c.String(http.StatusConflict, p.FilePath+" is already deployed with different content, or is not part of the released version; a published version never changes, deploy a new version")
	case errors.Is(err, mavenpackage.ErrLeaseHeld):
		c.String(http.StatusConflict, "version being deployed by another principal; use a distinct token per pipeline")
	case errors.Is(err, mavenpackage.ErrVersionRemoved):
		c.String(http.StatusConflict, p.GroupID+":"+p.ArtifactID+":"+p.Version+" was removed and cannot be deployed again; deploy a new version")
	case errors.Is(err, mavenpackage.ErrFilePending), errors.Is(err, mavenpackage.ErrClaimLost):
		c.Header("Retry-After", retryAfter)
		c.String(http.StatusServiceUnavailable, "another deploy of "+p.FilePath+" is in progress, or this one took too long; retry shortly")
	case errors.Is(err, tombstones.ErrInvalidVersion):
		c.String(http.StatusBadRequest, "invalid version: "+err.Error())
	default:
		e.storageFailed(c, "claim "+p.FilePath, err)
	}
}

// putChecksum checks a sidecar against the digest of the file it names. A
// sidecar is never stored: kurra serves the digests it computed from the
// bytes. One that arrives before its file cannot be checked and is accepted.
func (e *Handler) putChecksum(c *gin.Context, reg registries.Registry, p mavenpackage.Path, sp *spooled) {
	raw, err := sp.bytes(maxChecksumBytes)
	if err != nil {
		c.String(http.StatusBadRequest, "read body: "+err.Error())
		return
	}
	fields := strings.Fields(string(raw))
	want := map[string]int{"sha1": 40, "md5": 32, "sha256": 64, "sha512": 128}[p.Checksum]
	if len(fields) == 0 || len(fields[0]) != want || !isHex(fields[0]) {
		c.String(http.StatusBadRequest, "invalid "+p.Checksum+" checksum")
		return
	}

	v, f, err := e.Store.GetFile(c.Request.Context(), reg.TenantID, reg.ID, p.GroupID, p.ArtifactID, p.Version, p.FilePath)
	switch {
	case errors.Is(err, mavenpackage.ErrNotFound):
	case err != nil:
		e.storageFailed(c, "checksum "+p.FilePath, err)
		return
	case v.State == mavenpackage.StateRemoved || v.State == mavenpackage.StatePurged:
		e.claimFailed(c, p, mavenpackage.ErrVersionRemoved)
		return
	case f.State == mavenpackage.FileStateComplete && !strings.EqualFold(fields[0], checksumOf(f, p.Checksum)):
		c.String(http.StatusBadRequest, p.Checksum+" checksum does not match the deployed "+p.FilePath)
		return
	}
	c.String(http.StatusCreated, "checksum accepted (kurra serves its own, computed from the file)")
}

func isHex(s string) bool {
	for _, r := range s {
		isDigit := r >= '0' && r <= '9'
		isHexLetter := r >= 'a' && r <= 'f' || r >= 'A' && r <= 'F'
		if !isDigit && !isHexLetter {
			return false
		}
	}
	return true
}

// ingestSigstore hands a Sigstore bundle and the file it signs to the
// provenance ingester once both are deployed, whichever arrived last. Failures
// are logged, never surfaced: attestation trouble never blocks the deploy.
func (e *Handler) ingestSigstore(ctx context.Context, principal auth.Principal, reg registries.Registry, p mavenpackage.Path) {
	if e.Provenance == nil || p.FileKind == mavenpackage.KindSignature {
		return
	}
	contentPath, bundlePath := p.FilePath, p.FilePath+".sigstore.json"
	if p.FileKind == mavenpackage.KindSigstore {
		contentPath, bundlePath = strings.TrimSuffix(p.FilePath, ".sigstore.json"), p.FilePath
	}

	lookup := func(path string) (mavenpackage.File, bool) {
		_, f, err := e.Store.GetFile(ctx, reg.TenantID, reg.ID, p.GroupID, p.ArtifactID, p.Version, path)
		if err != nil || f.State != mavenpackage.FileStateComplete {
			if err != nil && !errors.Is(err, mavenpackage.ErrNotFound) {
				slog.WarnContext(ctx, "maven deploy: sigstore sibling lookup failed", "path", path, "err", err)
			}
			return mavenpackage.File{}, false
		}
		return f, true
	}
	content, ok := lookup(contentPath)
	if !ok {
		return
	}
	bundle, ok := lookup(bundlePath)
	if !ok {
		return
	}
	evidence, err := e.readSignature(ctx, principal, reg, p.GroupID, p.ArtifactID, p.Version, bundle)
	if err != nil {
		slog.WarnContext(ctx, "maven deploy: read sigstore bundle failed", "path", bundlePath, "err", err)
		return
	}
	name := p.GroupID + ":" + p.ArtifactID
	verified, err := e.Provenance.IngestProvenance(ctx, reg.TenantID, mavenPublishedEcosystem, name, "sha256:"+content.ContentDigest, attestedName(contentPath), evidence, registries.AttestationPublishers(reg.Settings))
	switch {
	case err != nil:
		slog.WarnContext(ctx, "maven deploy: provenance ingestion failed", "name", name, "err", err)
	case !verified:
		slog.WarnContext(ctx, "maven deploy: provenance did not verify", "name", name, "path", contentPath)
	}
}
