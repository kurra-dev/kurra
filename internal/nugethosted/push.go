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

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/nugetpackage"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/tombstones"
)

// pushRetryAfter is the Retry-After (seconds) of a push that found another
// push of the same version in flight.
const pushRetryAfter = "5"

// multipartAllowance covers the push body's multipart framing around the
// .nupkg.
const multipartAllowance int64 = 64 << 10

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
// claim on the id and version is held.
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
// @Description	version in flight answers 503 with Retry-After. The hosted-registry license
// @Description	is required; a mirror answers 405. The token is sent as X-NuGet-ApiKey, or
// @Description	as the Basic password after a challenge.
// @Tags			nuget
// @Security		BearerAuth
// @Accept			mpfd
// @Param			slug	path		string	true	"Registry slug"
// @Success		201		{string}	string	"pushed"
// @Failure		400		{string}	string	"invalid package"
// @Failure		403		{string}	string	"not licensed, or the version was removed earlier"
// @Failure		404		{string}	string	"unknown registry"
// @Failure		405		{string}	string	"the registry is a mirror"
// @Failure		409		{string}	string	"version already pushed"
// @Failure		413		{string}	string	"package too large"
// @Failure		422		{string}	string	"package id not supported"
// @Failure		503		{string}	string	"a push of this version is in progress"
// @Router			/nuget/{slug}/v3/push [put]
func (e *Handler) HandlePush(c *gin.Context) {
	if !e.requireHostedLicensed(c) {
		return
	}
	reg := api.RegistryFrom(c)
	principal := api.PrincipalFrom(c)

	var pkg spooledPackage
	defer pkg.close()
	if !e.spoolPush(c, &pkg) {
		return
	}

	parsed, err := readNuspec(pkg.file, pkg.size)
	if err != nil {
		c.String(http.StatusBadRequest, "invalid package: "+err.Error())
		return
	}
	if err := nugetpackage.ValidateID(parsed.ID); err != nil {
		status := http.StatusBadRequest
		if errors.Is(err, nugetpackage.ErrUnsupportedID) {
			status = http.StatusUnprocessableEntity
		}
		c.String(status, "invalid package: "+err.Error())
		return
	}
	versionKey, err := nugetpackage.ParseVersion(parsed.Version)
	if err != nil {
		c.String(http.StatusBadRequest, fmt.Sprintf("invalid package: version %q is not a NuGet version", parsed.Version))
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
		c.String(http.StatusConflict, fmt.Sprintf("The feed already contains '%s %s'.", parsed.ID, parsed.Version))
		return
	case errors.Is(err, nugetpackage.ErrVersionPending):
		c.Header("Retry-After", pushRetryAfter)
		c.String(http.StatusServiceUnavailable, fmt.Sprintf("another push of %s %s is in progress; retry shortly", parsed.ID, parsed.Version))
		return
	case errors.Is(err, nugetpackage.ErrVersionRemoved):
		c.String(http.StatusForbidden, fmt.Sprintf("%s %s was removed and cannot be pushed again; push a new version", parsed.ID, parsed.Version))
		return
	case errors.Is(err, nugetpackage.ErrClaimLost):
		c.Header("Retry-After", pushRetryAfter)
		c.String(http.StatusServiceUnavailable, "the push took too long and was abandoned; nothing was published, run it again")
		return
	case errors.Is(err, tombstones.ErrInvalidVersion):
		c.String(http.StatusBadRequest, "invalid package: "+err.Error())
		return
	case api.IsBucketNotConfigured(err):
		c.String(api.BucketNotConfiguredStatus, api.BucketNotConfiguredMessage)
		return
	default:
		slog.WarnContext(c.Request.Context(), "nuget push failed", "id", parsed.ID, "version", parsed.Version, "err", err)
		c.String(http.StatusBadGateway, "push failed")
		return
	}
	c.String(http.StatusCreated, "pushed")
}

// spoolPush streams the first part of the multipart body into pkg, bounded by
// the push limit against Content-Length and as bytes arrive. It writes 413 or
// 400 and returns false when it cannot.
func (e *Handler) spoolPush(c *gin.Context, pkg *spooledPackage) bool {
	limit := e.maxPushBytes()
	tooLarge := func() bool {
		c.String(http.StatusRequestEntityTooLarge, fmt.Sprintf("package too large: the limit is %d bytes", limit))
		return false
	}
	bodyLimit := limit + multipartAllowance
	if c.Request.ContentLength > bodyLimit {
		return tooLarge()
	}
	c.Request.Body = io.NopCloser(registry.NewBoundedReader(c.Request.Body, bodyLimit))
	mr, err := c.Request.MultipartReader()
	if err != nil {
		c.String(http.StatusBadRequest, "invalid multipart push: "+err.Error())
		return false
	}
	part, err := mr.NextPart()
	switch {
	case errors.Is(err, registry.ErrTooLarge):
		return tooLarge()
	case errors.Is(err, io.EOF):
		c.String(http.StatusBadRequest, "missing package part")
		return false
	case err != nil:
		c.String(http.StatusBadRequest, "invalid multipart push: "+err.Error())
		return false
	}
	if err := pkg.spool(registry.NewBoundedReader(part, limit)); err != nil {
		if errors.Is(err, registry.ErrTooLarge) {
			return tooLarge()
		}
		c.String(http.StatusBadRequest, "read package: "+err.Error())
		return false
	}
	if pkg.size == 0 {
		c.String(http.StatusBadRequest, "invalid package: the package part is empty")
		return false
	}
	return true
}

// HandleDelete serves `nuget delete`/`dotnet nuget delete` — DELETE
// /nuget/{slug}/v3/push/{id}/{version}. As on nuget.org it unlists the
// version: it stays in the flat container and downloadable by exact version,
// so restore and lock files keep working, but leaves search and is marked
// unlisted in registration. Not gated on the hosted-registry license.
//
// @Summary		nuget delete (unlist)
// @Description	Unlists the version: still downloadable by exact version and listed in the
// @Description	flat container, but marked unlisted in registration and left out of search
// @Description	and autocomplete. The id and version are matched as NuGet matches them, so
// @Description	the client's spelling does not matter. Not gated by the license; a mirror
// @Description	answers 405.
// @Tags			nuget
// @Security		BearerAuth
// @Param			slug	path	string	true	"Registry slug"
// @Param			id		path	string	true	"Package ID"
// @Param			version	path	string	true	"Version to unlist"
// @Success		204	{string}	string	"unlisted"
// @Failure		404	{string}	string	"unknown registry, package or version"
// @Failure		405	{string}	string	"the registry is a mirror"
// @Router			/nuget/{slug}/v3/push/{id}/{version} [delete]
func (e *Handler) HandleDelete(c *gin.Context) {
	e.setListed(c, false)
}

// HandleRelist serves the relist call — POST
// /nuget/{slug}/v3/push/{id}/{version}.
//
// @Summary		nuget relist
// @Description	Lists a version again. Succeeds when the version is already listed. Not
// @Description	gated by the license; a mirror answers 405.
// @Tags			nuget
// @Security		BearerAuth
// @Param			slug	path	string	true	"Registry slug"
// @Param			id		path	string	true	"Package ID"
// @Param			version	path	string	true	"Version to list"
// @Success		200	{string}	string	"listed"
// @Failure		404	{string}	string	"unknown registry, package or version"
// @Failure		405	{string}	string	"the registry is a mirror"
// @Router			/nuget/{slug}/v3/push/{id}/{version} [post]
func (e *Handler) HandleRelist(c *gin.Context) {
	e.setListed(c, true)
}

func (e *Handler) setListed(c *gin.Context, listed bool) {
	reg := api.RegistryFrom(c)
	_, err := e.Store.SetListed(c.Request.Context(), reg.TenantID, reg.ID, c.Param("id"), c.Param("version"), listed)
	switch {
	case errors.Is(err, nugetpackage.ErrNotFound):
		c.String(http.StatusNotFound, "no such package version")
	case err != nil:
		slog.WarnContext(c.Request.Context(), "nuget list change failed", "id", c.Param("id"), "version", c.Param("version"), "listed", listed, "err", err)
		c.String(http.StatusBadGateway, "request failed")
	case listed:
		c.String(http.StatusOK, "listed")
	default:
		c.Status(http.StatusNoContent)
		c.Writer.WriteHeaderNow()
	}
}
