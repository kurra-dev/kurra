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
	"github.com/kurra-dev/kurra/internal/hosted"
	"github.com/kurra-dev/kurra/internal/rbac"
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

	h256, h1, h512 := sha256.New(), sha1.New(), sha512.New() //nolint:gosec // see the sha1 import // nosemgrep: go.lang.security.audit.crypto.use_of_weak_crypto.use-of-sha1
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
// @Description	hosted-registry license is required; a mirror answers 405. With strict mode on
// @Description	(the default) the gem name must be covered by one of the registry's reservations,
// @Description	or the push is a 403. The first push of a name the tenant's hosted registries have
// @Description	not recorded is checked against the tenant's RubyGems mirrors: when one serves the
// @Description	gem the push is a 409, unless a `registries:admin` user recorded an override for the
// @Description	name. Once the version is stored the name is recorded as hosted, and the tenant's
// @Description	mirrors stop serving it.
// @Tags			rubygems
// @Security		ApiKeyAuth
// @Accept			octet-stream
// @Param			slug	path		string	true	"Registry slug"
// @Success		200		{string}	string	"Successfully registered gem"
// @Failure		400		{string}	string	"invalid gem"
// @Failure		403		{string}	string	"not licensed, missing the rubygems:publish permission, or strict mode is on and no reservation covers the name"
// @Failure		404		{string}	string	"unknown registry"
// @Failure		405		{string}	string	"the registry is a mirror"
// @Failure		409		{string}	string	"version already published, removed earlier, or being published, or the name is already served by a mirror of the tenant and has no override"
// @Failure		413		{string}	string	"gem too large"
// @Router			/rubygems/{slug}/api/v1/gems [post]
func (e *Handler) HandlePush(c *gin.Context) {
	w := e.newWrite(c, opPush, "", "")
	reg, principal := w.reg, w.principal
	if !w.requirePermission(rbac.PermissionRubyGemsPublish) || !e.requireHostedLicensed(w) {
		return
	}

	limit := e.maxGemBytes()
	tooLarge := func() {
		w.fail(http.StatusRequestEntityTooLarge, hosted.OutcomeRefused, fmt.Sprintf("gem too large: the limit is %d bytes", limit))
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
		w.fail(http.StatusBadRequest, hosted.OutcomeRefused, "read body: "+err.Error())
		return
	}
	if gem.size == 0 {
		w.fail(http.StatusBadRequest, hosted.OutcomeRefused, "invalid gem: the body is empty")
		return
	}
	if _, err := gem.file.Seek(0, io.SeekStart); err != nil {
		slog.WarnContext(c.Request.Context(), "rubygems push: rewind spool", "err", err)
		w.fail(http.StatusInternalServerError, hosted.OutcomeFailed, "push failed")
		return
	}

	parsed, err := readGem(gem.file)
	if err != nil {
		w.fail(http.StatusBadRequest, hosted.OutcomeRefused, "invalid gem: "+err.Error())
		return
	}
	name, v := parsed.name, parsed.version
	w.name, w.version = name, versionToken(v)
	if err := rubygemspackage.ValidateName(name); err != nil {
		w.fail(http.StatusBadRequest, hosted.OutcomeRefused, "invalid gem: "+err.Error())
		return
	}
	if registry.HasPathTraversalSegment(v.Version) || registry.HasPathTraversalSegment(v.Platform) {
		w.fail(http.StatusBadRequest, hosted.OutcomeRefused, "invalid gem: invalid version or platform")
		return
	}
	key, err := rubygemspackage.ParseVersion(v.Version, v.Platform)
	if err != nil {
		w.fail(http.StatusBadRequest, hosted.OutcomeRefused, fmt.Sprintf("invalid gem: %v", err))
		return
	}
	// Checked once the whole body has been read, so gem is still listening
	// when the refusal arrives.
	if !w.checkReserved(name) || !w.checkGuardrail(name) || !w.checkGovernance(name, versionToken(v), gem.size, gem.sha256) {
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
		// A re-run of a push heals a name whose recording failed.
		w.recordEverHosted(name)
		w.fail(http.StatusConflict, hosted.OutcomeConflict, "Repushing of gem versions is not allowed.\nPlease bump the version number and push again.")
		return
	case errors.Is(err, rubygemspackage.ErrVersionPending):
		c.Header("Retry-After", pushRetryAfter)
		w.fail(http.StatusConflict, hosted.OutcomeConflict, fmt.Sprintf("another push of %s (%s) is in progress; retry shortly", name, v.Version))
		return
	case errors.Is(err, rubygemspackage.ErrVersionRemoved):
		w.fail(http.StatusConflict, hosted.OutcomeConflict, fmt.Sprintf("%s (%s) was removed and cannot be pushed again; push a new version", name, v.Version))
		return
	case errors.Is(err, rubygemspackage.ErrClaimLost):
		c.Header("Retry-After", pushRetryAfter)
		w.fail(http.StatusConflict, hosted.OutcomeConflict, "the push took too long and was abandoned; nothing was published, run it again")
		return
	case errors.Is(err, rubygemspackage.ErrNameTaken):
		w.fail(http.StatusConflict, hosted.OutcomeConflict, fmt.Sprintf("a gem whose name differs from %q only in letter case already exists in this registry", name))
		return
	case errors.Is(err, rubygemspackage.ErrFilenameTaken):
		w.fail(http.StatusConflict, hosted.OutcomeConflict, fmt.Sprintf("%s (%s) would be downloaded as %s, a file name another gem version in this registry already uses; push a different version", name, v.Version, v.Filename(name)))
		return
	case api.IsBucketNotConfigured(err):
		w.fail(api.BucketNotConfiguredStatus, hosted.OutcomeFailed, api.BucketNotConfiguredMessage)
		return
	default:
		slog.WarnContext(c.Request.Context(), "rubygems push failed", "name", name, "version", v.Version, "err", err)
		w.fail(http.StatusBadGateway, hosted.OutcomeFailed, "push failed")
		return
	}
	w.recordEverHosted(name)
	e.report(c.Request.Context(), reg, principal, hosted.Event{
		Kind: hosted.EventPublish, Name: name, Version: versionToken(v), Outcome: hosted.OutcomeSuccess, Bytes: gem.size,
	})
	c.String(http.StatusOK, "Successfully registered gem: %s (%s)", name, v.Version)
}
