package nugethosted

import (
	"context"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/base64"
	"encoding/hex"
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
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/hosted"
	"github.com/kurra-dev/kurra/internal/nugetpackage"
	"github.com/kurra-dev/kurra/internal/rbac"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/tombstones"
)

// pushRetryAfter is the Retry-After (seconds) of a push that found another
// push of the same version in flight.
const pushRetryAfter = "5"

// multipartAllowance covers the push body's multipart framing around the
// .nupkg.
const multipartAllowance int64 = 64 << 10

// symbolsPackageType is the package type of a symbol package (.snupkg).
const symbolsPackageType = "SymbolsPackage"

// spooledPackage is the .nupkg of a push, streamed to a temporary file while
// it was hashed.
type spooledPackage struct {
	file *os.File
	size int64

	sha256 string // hex
	sri    string // sha512 as "sha512-<base64>"
	sha512 string // base64, what registration calls packageHash
}

// close removes the temporary file.
func (p *spooledPackage) close() {
	if p.file != nil {
		_ = p.file.Close()
		_ = os.Remove(p.file.Name())
	}
}

// spool copies r into a temporary file, hashing as it goes. The caller closes
// the spooledPackage, also after an error.
func (p *spooledPackage) spool(r io.Reader) error {
	tmp, err := os.CreateTemp("", "kurra-nuget-push-*")
	if err != nil {
		return fmt.Errorf("create temp file: %w", err)
	}
	p.file = tmp

	h256, h512 := sha256.New(), sha512.New()
	sinks := []io.Writer{tmp}
	for _, h := range []hash.Hash{h256, h512} {
		sinks = append(sinks, h)
	}
	n, err := io.Copy(io.MultiWriter(sinks...), r)
	if err != nil {
		return err
	}
	p.size = n
	p.sha256 = hex.EncodeToString(h256.Sum(nil))
	p.sha512 = base64.StdEncoding.EncodeToString(h512.Sum(nil))
	p.sri = "sha512-" + p.sha512
	return nil
}

// HandlePush serves `nuget push`/`dotnet nuget push` — PUT
// /nuget/{slug}/v3/push (and the same path with a trailing slash, which
// NuGet.Client sends), a multipart body whose first part is the .nupkg. The
// part is streamed to a temporary file while it is hashed, the id, version
// and metadata are read from the package's own .nuspec, and the .nupkg is
// stored content-addressed under the registry's storage prefix once a pending
// claim on the id and version is held. Every attempt, refused ones included,
// is audited with the id and version it named when they could be read.
//
// @Summary		nuget push
// @Description	Multipart PUT whose first part, whatever its name, is the .nupkg. The
// @Description	package id, version and metadata are read from the .nupkg's own .nuspec
// @Description	(an XML file at the root of the package; id, version, authors and
// @Description	description are required), never from a client-declared value. Package ids
// @Description	must be ASCII (letters, digits and '_', separated by '.' or '-', at most 100
// @Description	characters): another id is refused with 422. Versions compare as NuGet
// @Description	compares them, so 1.0, 1.0.0 and 1.0.0+build are one version, and pushing a
// @Description	version that exists in any spelling answers 409 whatever its bytes. Only a
// @Description	true duplicate answers 409, because `--skip-duplicate` treats every 409 as
// @Description	success: a version that was removed earlier answers 403, a push of the same
// @Description	version in flight answers 503 with Retry-After. A symbol package (.snupkg) is
// @Description	refused with 501 and nothing is stored. Needs the nuget:publish permission
// @Description	and the hosted-registry license; a mirror answers 405. The token is sent as
// @Description	X-NuGet-ApiKey, as the Basic password after a challenge, or as a Bearer
// @Description	token. Every attempt is audited. With strict mode on (the default) the id
// @Description	must be covered by one of the registry's reservations, or the push is a 403.
// @Description	The first push of an id the tenant's hosted registries have not recorded is
// @Description	checked against the tenant's NuGet mirrors: when one serves the id the push is
// @Description	a 403, unless a `registries:admin` user recorded an override for it. Neither
// @Description	refusal is a 409, which `--skip-duplicate` would read as success. Once the
// @Description	version is stored the id is recorded as hosted, and the tenant's mirrors stop
// @Description	serving it.
// @Description	https://learn.microsoft.com/nuget/api/package-publish-resource#push-a-package
// @Tags			nuget
// @Security		BearerAuth
// @Accept			mpfd
// @Param			slug	path		string	true	"Registry slug"
// @Success		201		{string}	string	"pushed"
// @Failure		400		{string}	string	"invalid package"
// @Failure		403		{string}	string	"missing the nuget:publish permission, not licensed, the version was removed earlier, strict mode is on and no reservation covers the id, or the id is already served by a mirror of the tenant and has no override"
// @Failure		404		{string}	string	"unknown registry"
// @Failure		405		{string}	string	"the registry is a mirror"
// @Failure		409		{string}	string	"version already pushed"
// @Failure		413		{string}	string	"package too large"
// @Failure		422		{string}	string	"package id not supported"
// @Failure		501		{string}	string	"symbol packages are not supported"
// @Failure		503		{string}	string	"a push of this version is in progress"
// @Router			/nuget/{slug}/v3/push [put]
func (e *Handler) HandlePush(c *gin.Context) {
	w := e.newWrite(c, opPush, "", "")
	if !w.requirePermission(rbac.PermissionNuGetPublish) || !w.requireHostedLicensed() {
		return
	}
	reg, principal := w.reg, w.principal

	var pkg spooledPackage
	defer pkg.close()
	if !e.spoolPush(w, &pkg) {
		return
	}

	parsed, err := readNuspec(pkg.file, pkg.size)
	if err != nil {
		w.fail(http.StatusBadRequest, hosted.OutcomeRefused, "invalid package: "+err.Error())
		return
	}
	w.name, w.version = parsed.ID, parsed.Version
	for _, t := range parsed.Metadata.PackageTypes {
		if strings.EqualFold(t.Name, symbolsPackageType) {
			w.op = opSymbols
			w.fail(http.StatusNotImplemented, hosted.OutcomeUnsupported, "symbol packages (.snupkg) are not supported by this registry; push the .nupkg alone")
			return
		}
	}
	if err := nugetpackage.ValidateID(parsed.ID); err != nil {
		status := http.StatusBadRequest
		if errors.Is(err, nugetpackage.ErrUnsupportedID) {
			status = http.StatusUnprocessableEntity
		}
		w.fail(status, hosted.OutcomeRefused, "invalid package: "+err.Error())
		return
	}
	versionKey, err := nugetpackage.ParseVersion(parsed.Version)
	if err != nil {
		w.fail(http.StatusBadRequest, hosted.OutcomeRefused, fmt.Sprintf("invalid package: version %q is not a NuGet version", parsed.Version))
		return
	}

	// Checked once the whole package has been read, so the client is still
	// listening when the refusal arrives.
	if !w.checkReserved(parsed.ID) || !w.checkGuardrail(parsed.ID) || !w.checkGovernance(parsed.ID, parsed.Version, pkg.size, pkg.sha256) {
		return
	}

	idKey := nugetpackage.IDKey(parsed.ID)
	v := nugetpackage.Version{
		Version:       parsed.Version,
		VersionKey:    versionKey,
		IsSemVer2:     nugetpackage.IsSemVer2(parsed.Version, parsed.Metadata.DependencyGroups),
		Listed:        true,
		NuspecXML:     parsed.XML,
		Metadata:      parsed.Metadata,
		ContentDigest: pkg.sha256,
		PackageHash:   pkg.sha512,
		SizeBytes:     pkg.size,
		PublishedBy:   principal.UserID,
	}
	art := packageArtifact(reg, idKey, v)
	// The pending version row is the claim: the .nupkg is written only once
	// it is held, so a duplicate is refused before touching storage. The
	// write holds no transaction or lock. PutBlob leaves an existing object
	// at the content-addressed key alone and never deletes it on failure,
	// because another version with the same bytes may rely on it.
	storePackage := func(ctx context.Context) error {
		if _, err := pkg.file.Seek(0, io.SeekStart); err != nil {
			return err
		}
		info := cache.BlobInfo{Size: pkg.size, SHA256: pkg.sha256, SRI: pkg.sri}
		return e.Gateway.PutBlob(ctx, principal, art, pkg.file, info)
	}
	_, _, err = e.Store.PublishVersion(c.Request.Context(), reg.TenantID, reg.ID, parsed.ID, v, storePackage)
	switch {
	case err == nil:
	case errors.Is(err, nugetpackage.ErrVersionExists):
		// A re-run of a push heals an id whose recording failed.
		w.recordEverHosted(parsed.ID)
		w.fail(http.StatusConflict, hosted.OutcomeConflict, fmt.Sprintf("The feed already contains '%s %s'.", parsed.ID, parsed.Version))
		return
	case errors.Is(err, nugetpackage.ErrVersionPending):
		c.Header("Retry-After", pushRetryAfter)
		w.fail(http.StatusServiceUnavailable, hosted.OutcomeConflict, fmt.Sprintf("another push of %s %s is in progress; retry shortly", parsed.ID, parsed.Version))
		return
	case errors.Is(err, nugetpackage.ErrVersionRemoved):
		w.fail(http.StatusForbidden, hosted.OutcomeRefused, fmt.Sprintf("%s %s was removed and cannot be pushed again; push a new version", parsed.ID, parsed.Version))
		return
	case errors.Is(err, nugetpackage.ErrClaimLost):
		c.Header("Retry-After", pushRetryAfter)
		w.fail(http.StatusServiceUnavailable, hosted.OutcomeConflict, "the push took too long and was abandoned; nothing was published, run it again")
		return
	case errors.Is(err, tombstones.ErrInvalidVersion):
		w.fail(http.StatusBadRequest, hosted.OutcomeRefused, "invalid package: "+err.Error())
		return
	case api.IsBucketNotConfigured(err):
		w.fail(api.BucketNotConfiguredStatus, hosted.OutcomeRefused, api.BucketNotConfiguredMessage)
		return
	default:
		slog.WarnContext(c.Request.Context(), "nuget push failed", "id", parsed.ID, "version", parsed.Version, "err", err)
		w.fail(http.StatusBadGateway, hosted.OutcomeFailed, "push failed")
		return
	}
	w.recordEverHosted(parsed.ID)
	e.report(c.Request.Context(), reg, principal, hosted.Event{
		Kind: hosted.EventPublish, Name: parsed.ID, Version: parsed.Version, Outcome: hosted.OutcomeSuccess, Bytes: pkg.size,
		Detail: "canonical_version=" + strconv.Quote(versionKey) + " sha256=" + pkg.sha256 + " size=" + strconv.FormatInt(pkg.size, 10),
	})
	c.String(http.StatusCreated, "pushed")
}

// spoolPush streams the first part of the multipart body into pkg, bounded by
// the push limit against Content-Length and as bytes arrive. It answers 413 or
// 400 and returns false when it cannot.
func (e *Handler) spoolPush(w *writeCall, pkg *spooledPackage) bool {
	c := w.c
	limit := e.maxPushBytes()
	tooLarge := func() bool {
		w.fail(http.StatusRequestEntityTooLarge, hosted.OutcomeRefused, fmt.Sprintf("package too large: the limit is %d bytes", limit))
		return false
	}
	invalid := func(message string) bool {
		w.fail(http.StatusBadRequest, hosted.OutcomeRefused, message)
		return false
	}
	bodyLimit := limit + multipartAllowance
	if c.Request.ContentLength > bodyLimit {
		return tooLarge()
	}
	c.Request.Body = io.NopCloser(registry.NewBoundedReader(c.Request.Body, bodyLimit))
	mr, err := c.Request.MultipartReader()
	if err != nil {
		return invalid("invalid multipart push: " + err.Error())
	}
	part, err := mr.NextPart()
	switch {
	case errors.Is(err, registry.ErrTooLarge):
		return tooLarge()
	case errors.Is(err, io.EOF):
		return invalid("missing package part")
	case err != nil:
		return invalid("invalid multipart push: " + err.Error())
	}
	if err := pkg.spool(registry.NewBoundedReader(part, limit)); err != nil {
		if errors.Is(err, registry.ErrTooLarge) {
			return tooLarge()
		}
		return invalid("read package: " + err.Error())
	}
	if pkg.size == 0 {
		return invalid("invalid package: the package part is empty")
	}
	return true
}
