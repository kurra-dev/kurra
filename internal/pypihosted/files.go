package pypihosted

import (
	"errors"
	"io"
	"log/slog"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/hosted"
	"github.com/kurra-dev/kurra/internal/pypipackage"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/storage"
	"github.com/kurra-dev/kurra/internal/tombstones"
)

// integrityContentType is the media type of a PEP 740 provenance object.
const integrityContentType = "application/vnd.pypi.integrity.v1+json"

// maxAttestationsBytes bounds the stored attestations read back to serve.
const maxAttestationsBytes = 16 << 20

// strongETag is the entity tag of content with the given hex sha256. The
// bytes behind a key never change, so it is strong.
func strongETag(sha256Hex string) string { return `"` + sha256Hex + `"` }

// ServeFile serves path, a filename or a filename plus ".metadata", of the
// hosted registry reg. Only a ready file is served: a removed one is a 404
// whatever is still in storage, and a miss never reaches pypi.org. A yanked
// file is served like any other.
//
// Responses carry Content-Length, a strong ETag (the content's sha256) and
// Accept-Ranges. HEAD and conditional requests are answered from the file
// row without reading the content. A Range request is answered from a
// temporary copy of the object, because the storage layer streams whole
// objects only; a plain GET streams straight through.
func (e *Handler) ServeFile(c *gin.Context, reg registries.Registry, normalizedName, path string) {
	ctx := c.Request.Context()

	filename, wantMetadata := path, false
	if trimmed, ok := strings.CutSuffix(path, ".metadata"); ok {
		filename, wantMetadata = trimmed, true
	}
	f, err := e.Store.GetFile(ctx, reg.TenantID, reg.ID, normalizedName, filename)
	switch {
	case errors.Is(err, pypipackage.ErrNotFound):
		c.String(http.StatusNotFound, "file not found")
		return
	case err != nil:
		slog.WarnContext(ctx, "pypi hosted file lookup failed", "name", normalizedName, "path", path, "err", err)
		c.String(http.StatusBadGateway, "hosted file unavailable")
		return
	}

	if wantMetadata {
		e.serveMetadata(c, reg, normalizedName, f)
		return
	}
	art := e.artifact(normalizedName, f, filename, f.BlobKey(reg.ID))
	etag := strongETag(f.SHA256)
	if api.WriteNotModified(c, etag, f.UploadTime) {
		return
	}
	c.Header("Content-Type", "application/octet-stream")
	c.Header("Accept-Ranges", "bytes")

	principal := api.PrincipalFrom(c)
	if c.Request.Method == http.MethodHead {
		present, err := e.Gateway.ExistsDirect(ctx, principal, art)
		if err != nil || !present {
			c.String(http.StatusNotFound, "file not found")
			return
		}
		c.Header("Content-Length", strconv.FormatInt(f.SizeBytes, 10))
		c.Status(http.StatusOK)
		c.Writer.WriteHeaderNow()
		return
	}

	rc, err := e.Gateway.GetDirect(ctx, principal, art)
	if err != nil {
		c.String(http.StatusNotFound, "file not found")
		return
	}
	defer func() { _ = rc.Close() }()

	if c.GetHeader("Range") != "" {
		e.serveRange(c, reg, normalizedName, f, rc)
		return
	}
	c.Header("Content-Length", strconv.FormatInt(f.SizeBytes, 10))
	n, copyErr := io.Copy(c.Writer, rc)
	if copyErr != nil {
		slog.WarnContext(ctx, "pypi hosted file copy interrupted", "name", normalizedName, "path", path, "err", copyErr)
	}
	e.meterRead(c, reg, normalizedName, f.Version, n)
}

// serveRange answers a Range or If-Range request: the object is copied to a
// temporary file, which http.ServeContent can seek, and the ranges are served
// from it.
func (e *Handler) serveRange(c *gin.Context, reg registries.Registry, normalizedName string, f pypipackage.File, rc io.Reader) {
	ctx := c.Request.Context()
	tmp, err := os.CreateTemp("", "kurra-pypi-range-*")
	if err != nil {
		slog.WarnContext(ctx, "pypi hosted range spool failed", "name", normalizedName, "err", err)
		c.String(http.StatusBadGateway, "hosted file unavailable")
		return
	}
	defer func() {
		_ = tmp.Close()
		_ = os.Remove(tmp.Name())
	}()
	n, err := io.Copy(tmp, io.LimitReader(rc, f.SizeBytes+1))
	if err != nil || n != f.SizeBytes {
		slog.WarnContext(ctx, "pypi hosted range spool incomplete", "name", normalizedName, "got", n, "want", f.SizeBytes, "err", err)
		c.String(http.StatusBadGateway, "hosted file unavailable")
		return
	}
	http.ServeContent(c.Writer, c.Request, "", f.UploadTime, tmp)
	e.meterRead(c, reg, normalizedName, f.Version, int64(max(c.Writer.Size(), 0)))
}

// serveMetadata serves a wheel's core metadata (PEP 658). It is small and
// capped, so it is read whole and served with the shared conditional, HEAD and
// Range handling.
func (e *Handler) serveMetadata(c *gin.Context, reg registries.Registry, normalizedName string, f pypipackage.File) {
	ctx := c.Request.Context()
	if !f.HasMetadata {
		c.String(http.StatusNotFound, "file not found")
		return
	}
	etag := strongETag(f.MetadataSHA256)
	if api.WriteNotModified(c, etag, f.UploadTime) {
		return
	}
	art := e.artifact(normalizedName, f, f.Filename+".metadata", f.MetadataKey(reg.ID))
	rc, err := e.Gateway.GetDirect(ctx, api.PrincipalFrom(c), art)
	if err != nil {
		c.String(http.StatusNotFound, "file not found")
		return
	}
	defer func() { _ = rc.Close() }()
	body, err := registry.ReadAllBounded(rc, -1, maxMetadataBytes)
	if err != nil {
		slog.WarnContext(ctx, "pypi hosted metadata read failed", "name", normalizedName, "file", f.Filename, "err", err)
		c.String(http.StatusBadGateway, "hosted file unavailable")
		return
	}
	c.Header("Accept-Ranges", "bytes")
	api.ServeBuffered(c, "text/plain; charset=utf-8", etag, f.UploadTime, body)
	e.meterRead(c, reg, normalizedName, f.Version, int64(max(c.Writer.Size(), 0)))
}

func (e *Handler) artifact(normalizedName string, f pypipackage.File, path, key string) registry.Artifact {
	return registry.Artifact{Ecosystem: pypiPublishedEcosystem, Name: normalizedName, Version: f.Version, Path: path, StorageKey: key}
}

// meterRead meters a download through the governance seam, or the usage
// recorder when there is none. A request that served no bytes (HEAD, 304) is
// not a download.
func (e *Handler) meterRead(c *gin.Context, reg registries.Registry, name, version string, bytes int64) {
	if bytes <= 0 {
		return
	}
	ctx := c.Request.Context()
	if e.Governance != nil {
		e.report(ctx, reg, api.PrincipalFrom(c), hosted.Event{Kind: hosted.EventRead, Name: name, Version: version, Bytes: bytes})
		return
	}
	if err := e.Usage.RecordRequest(ctx, reg.TenantID, pypiPublishedEcosystem, bytes, true); err != nil {
		slog.WarnContext(ctx, "usage record failed", "err", err)
	}
}

// ServeProvenance serves a file's PEP 740 provenance object: the attestations
// its upload carried. A file with none, a removed file and a version that is
// not the file's release are all 404.
func (e *Handler) ServeProvenance(c *gin.Context, reg registries.Registry, normalizedName, version, filename string) {
	ctx := c.Request.Context()
	f, err := e.Store.GetFile(ctx, reg.TenantID, reg.ID, normalizedName, filename)
	if errors.Is(err, pypipackage.ErrNotFound) {
		c.String(http.StatusNotFound, "not found")
		return
	}
	if err != nil {
		slog.WarnContext(ctx, "pypi hosted file lookup failed", "name", normalizedName, "file", filename, "err", err)
		c.String(http.StatusBadGateway, "hosted file unavailable")
		return
	}
	canonical, cerr := tombstones.CanonicalVersion(registries.PyPI, version)
	if f.ProvenanceSHA256 == "" || cerr != nil || canonical != f.CanonicalVersion {
		c.String(http.StatusNotFound, "not found")
		return
	}
	etag := strongETag(f.ProvenanceSHA256)
	if api.WriteNotModified(c, etag, time.Time{}) {
		return
	}
	art := e.artifact(normalizedName, f, filename+".provenance", f.ProvenanceKey(reg.ID))
	rc, err := e.Gateway.GetDirect(ctx, api.PrincipalFrom(c), art)
	if errors.Is(err, storage.ErrNotFound) {
		c.String(http.StatusNotFound, "not found")
		return
	}
	if err != nil {
		c.String(http.StatusBadGateway, "hosted file unavailable")
		return
	}
	defer func() { _ = rc.Close() }()
	attestations, err := registry.ReadAllBounded(rc, -1, maxAttestationsBytes)
	if err != nil {
		slog.WarnContext(ctx, "pypi hosted attestations read failed", "name", normalizedName, "file", filename, "err", err)
		c.String(http.StatusBadGateway, "hosted file unavailable")
		return
	}
	body, err := provenanceObject(attestations)
	if err != nil {
		c.String(http.StatusInternalServerError, "provenance encode failed")
		return
	}
	api.ServeBuffered(c, integrityContentType, etag, time.Time{}, body)
}
