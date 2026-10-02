package rubygemshosted

import (
	"context"
	"crypto/sha1" //nolint:gosec // catalog checksum display parity, not a security boundary // nosemgrep: go.lang.security.audit.crypto.use_of_weak_crypto.use-of-sha1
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
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/rubygemspackage"
)

// pushRetryAfter is the Retry-After (seconds) of a push that found another
// push of the same version in flight.
const pushRetryAfter = "5"

// spooledGem is the .gem of a push, streamed to a temporary file while it was
// hashed.
type spooledGem struct {
	file *os.File
	size int64

	sha256, sha1 string // hex digests of the .gem
	sri          string // sha512 as "sha512-<base64>"
}

// close removes the temporary file.
func (g *spooledGem) close() {
	if g.file != nil {
		_ = g.file.Close()
		_ = os.Remove(g.file.Name())
	}
}

// spool copies r into a temporary file, hashing as it goes. The caller closes
// the spooledGem, also after an error.
func (g *spooledGem) spool(r io.Reader) error {
	tmp, err := os.CreateTemp("", "kurra-rubygems-push-*")
	if err != nil {
		return fmt.Errorf("create temp file: %w", err)
	}
	g.file = tmp

	h256, h1, h512 := sha256.New(), sha1.New(), sha512.New() //nolint:gosec // see the sha1 import
	sinks := []io.Writer{tmp}
	for _, h := range []hash.Hash{h256, h1, h512} {
		sinks = append(sinks, h)
	}
	n, err := io.Copy(io.MultiWriter(sinks...), r)
	if err != nil {
		return err
	}
	g.size = n
	g.sha256, g.sha1 = hex.EncodeToString(h256.Sum(nil)), hex.EncodeToString(h1.Sum(nil))
	g.sri = "sha512-" + base64.StdEncoding.EncodeToString(h512.Sum(nil))
	return nil
}

// HandlePush serves `gem push` — POST /rubygems/{slug}/api/v1/gems, body is
// the raw .gem. The gem is streamed to a temporary file while it is hashed,
// its name, version, platform and runtime dependencies are read from its own
// metadata after the archive is validated, and the checksum in the index is
// always computed here from the actual bytes. The .gem is stored
// content-addressed under the registry's storage prefix, after a pending claim
// on the name, version and platform is held.
//
// @Summary		gem push
// @Description	The body is the .gem file (a tar of metadata.gz, data.tar.gz and optionally
// @Description	checksums.yaml.gz, which must match when present). The gem name must be one
// @Description	rubygems.org accepts (ASCII letters, digits, '-', '_' and '.', at least one
// @Description	letter, at most 255 characters) and the version a gem version; names compare
// @Description	case-insensitively. Pushing a version again, in any spelling that has the same
// @Description	canonical version for the platform (1.0 and 1.0.0), answers 409. The
// @Description	hosted-registry license is required; a mirror answers 405.
// @Tags			rubygems
// @Security		ApiKeyAuth
// @Accept			octet-stream
// @Param			slug	path		string	true	"Registry slug"
// @Success		200		{string}	string	"Successfully registered gem"
// @Failure		400		{string}	string	"invalid gem"
// @Failure		403		{string}	string	"not licensed"
// @Failure		404		{string}	string	"unknown registry"
// @Failure		405		{string}	string	"the registry is a mirror"
// @Failure		409		{string}	string	"version already published, removed earlier, or being published"
// @Failure		413		{string}	string	"gem too large"
// @Router			/rubygems/{slug}/api/v1/gems [post]
func (e *Handler) HandlePush(c *gin.Context) {
	if !e.requireHostedLicensed(c) {
		return
	}
	reg := api.RegistryFrom(c)
	principal := api.PrincipalFrom(c)

	limit := e.maxGemBytes()
	tooLarge := func() {
		c.String(http.StatusRequestEntityTooLarge, fmt.Sprintf("gem too large: the limit is %d bytes", limit))
	}
	if c.Request.ContentLength > limit {
		tooLarge()
		return
	}

	var gem spooledGem
	defer gem.close()
	if err := gem.spool(registry.NewBoundedReader(c.Request.Body, limit)); err != nil {
		if errors.Is(err, registry.ErrTooLarge) {
			tooLarge()
			return
		}
		c.String(http.StatusBadRequest, "read body: "+err.Error())
		return
	}
	if gem.size == 0 {
		c.String(http.StatusBadRequest, "invalid gem: the body is empty")
		return
	}
	if _, err := gem.file.Seek(0, io.SeekStart); err != nil {
		slog.WarnContext(c.Request.Context(), "rubygems push: rewind spool", "err", err)
		c.String(http.StatusInternalServerError, "push failed")
		return
	}

	parsed, err := readGem(gem.file)
	if err != nil {
		c.String(http.StatusBadRequest, "invalid gem: "+err.Error())
		return
	}
	name, v := parsed.name, parsed.version
	if err := rubygemspackage.ValidateName(name); err != nil {
		c.String(http.StatusBadRequest, "invalid gem: "+err.Error())
		return
	}
	if registry.HasPathTraversalSegment(v.Version) || registry.HasPathTraversalSegment(v.Platform) {
		c.String(http.StatusBadRequest, "invalid gem: invalid version or platform")
		return
	}
	key, err := rubygemspackage.ParseVersion(v.Version, v.Platform)
	if err != nil {
		c.String(http.StatusBadRequest, fmt.Sprintf("invalid gem: %v", err))
		return
	}
	v.VersionKey = key
	v.ContentDigest = gem.sha256
	v.SizeBytes = gem.size
	v.PublishedBy = principal.UserID

	art := gemArtifact(reg, name, v)
	// The pending version row is the claim: the .gem is written only once it
	// is held, so a duplicate is refused before touching storage. The write
	// holds no transaction or lock. PutBlob leaves an existing object at the
	// content-addressed key alone and never deletes it on failure, because
	// another version with the same bytes may rely on it.
	storeGem := func(ctx context.Context) error {
		if _, err := gem.file.Seek(0, io.SeekStart); err != nil {
			return err
		}
		info := cache.BlobInfo{Size: gem.size, SHA256: gem.sha256, SHA1: gem.sha1, SRI: gem.sri}
		return e.Gateway.PutBlob(ctx, principal, art, gem.file, info)
	}
	_, _, err = e.Store.PublishVersion(c.Request.Context(), reg.TenantID, reg.ID, name, v, storeGem)
	switch {
	case err == nil:
	case errors.Is(err, rubygemspackage.ErrVersionExists):
		c.String(http.StatusConflict, "Repushing of gem versions is not allowed.\nPlease bump the version number and push again.")
		return
	case errors.Is(err, rubygemspackage.ErrVersionPending):
		c.Header("Retry-After", pushRetryAfter)
		c.String(http.StatusConflict, fmt.Sprintf("another push of %s (%s) is in progress; retry shortly", name, v.Version))
		return
	case errors.Is(err, rubygemspackage.ErrVersionRemoved):
		c.String(http.StatusConflict, fmt.Sprintf("%s (%s) was removed and cannot be pushed again; push a new version", name, v.Version))
		return
	case errors.Is(err, rubygemspackage.ErrClaimLost):
		c.Header("Retry-After", pushRetryAfter)
		c.String(http.StatusConflict, "the push took too long and was abandoned; nothing was published, run it again")
		return
	case errors.Is(err, rubygemspackage.ErrNameTaken):
		c.String(http.StatusConflict, fmt.Sprintf("a gem whose name differs from %q only in letter case already exists in this registry", name))
		return
	case api.IsBucketNotConfigured(err):
		c.String(api.BucketNotConfiguredStatus, api.BucketNotConfiguredMessage)
		return
	default:
		slog.WarnContext(c.Request.Context(), "rubygems push failed", "name", name, "version", v.Version, "err", err)
		c.String(http.StatusBadGateway, "push failed")
		return
	}
	c.String(http.StatusOK, "Successfully registered gem: %s (%s)", name, v.Version)
}
