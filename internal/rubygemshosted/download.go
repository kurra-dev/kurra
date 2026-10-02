package rubygemshosted

import (
	"errors"
	"io"
	"log/slog"
	"net/http"
	"os"
	"strconv"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/rubygemspackage"
	"github.com/kurra-dev/kurra/internal/storage"
)

// ServeGemFile serves a pushed .gem from the hosted registry reg, found by its
// filename. Only a ready version is served: a removed (yanked) version is a
// 404 immediately, as on rubygems.org, and so is anything the registry does
// not have; a miss never reaches an upstream. A storage failure is not a miss:
// it is answered as the failure it is.
//
// Responses carry Content-Length, a strong ETag (the gem's sha256, the
// index's checksum), Last-Modified and Accept-Ranges. HEAD and conditional
// requests are answered from the version row without reading the content. A
// Range request is answered from a temporary copy of the object, because the
// storage layer streams whole objects only; a plain GET streams straight
// through.
func (e *Handler) ServeGemFile(c *gin.Context, reg registries.Registry, filename string) {
	ctx := c.Request.Context()
	principal := api.PrincipalFrom(c)

	nv, err := e.Store.GetByFilename(ctx, reg.TenantID, reg.ID, filename)
	switch {
	case errors.Is(err, rubygemspackage.ErrNotFound):
		c.String(http.StatusNotFound, "gem not found")
		return
	case err != nil:
		lookupFailed(c, "download "+filename, err)
		return
	}
	if api.WriteNotModified(c, `"`+nv.ContentDigest+`"`, nv.CreatedAt) {
		return
	}
	c.Header("Content-Type", "application/octet-stream")
	c.Header("Accept-Ranges", "bytes")
	c.Header("Cache-Control", "private")
	art := gemArtifact(reg, nv.Name, nv.Version)

	if c.Request.Method == http.MethodHead {
		present, err := e.Gateway.ExistsDirect(ctx, principal, art)
		if err != nil {
			e.storageFailed(c, filename, err)
			return
		}
		if !present {
			e.storageFailed(c, filename, storage.ErrNotFound)
			return
		}
		c.Header("Content-Length", strconv.FormatInt(nv.SizeBytes, 10))
		c.Status(http.StatusOK)
		c.Writer.WriteHeaderNow()
		return
	}

	rc, err := e.Gateway.GetDirect(ctx, principal, art)
	if err != nil {
		e.storageFailed(c, filename, err)
		return
	}
	defer func() { _ = rc.Close() }()

	if c.GetHeader("Range") != "" {
		e.serveRange(c, reg, nv, rc)
		return
	}
	c.Header("Content-Length", strconv.FormatInt(nv.SizeBytes, 10))
	n, copyErr := io.Copy(c.Writer, rc)
	if copyErr != nil {
		slog.WarnContext(ctx, "rubygems pushed gem copy interrupted", "filename", filename, "err", copyErr)
	}
	e.meterRead(c, reg, nv.Name, versionToken(nv.Version), n)
}

// storageFailed answers a failed read of a gem's object: a missing object is
// a 404, a tenant without a bucket its own error, anything else a 502, never a
// 404 that looks like a removal.
func (e *Handler) storageFailed(c *gin.Context, filename string, err error) {
	c.Writer.Header().Del("ETag")
	c.Writer.Header().Del("Last-Modified")
	switch {
	case errors.Is(err, storage.ErrNotFound):
		c.String(http.StatusNotFound, "gem not found")
	case api.IsBucketNotConfigured(err):
		c.String(api.BucketNotConfiguredStatus, api.BucketNotConfiguredMessage)
	default:
		slog.WarnContext(c.Request.Context(), "rubygems hosted gem read failed", "filename", filename, "err", err)
		c.String(http.StatusBadGateway, "gem storage unavailable")
	}
}

// serveRange answers a Range or If-Range request: the object is copied to a
// temporary file, which http.ServeContent can seek, and the ranges are served
// from it.
func (e *Handler) serveRange(c *gin.Context, reg registries.Registry, nv rubygemspackage.NamedVersion, rc io.Reader) {
	ctx := c.Request.Context()
	tmp, err := os.CreateTemp("", "kurra-rubygems-range-*")
	if err != nil {
		slog.WarnContext(ctx, "rubygems hosted range spool failed", "name", nv.Name, "err", err)
		c.String(http.StatusBadGateway, "gem storage unavailable")
		return
	}
	defer func() {
		_ = tmp.Close()
		_ = os.Remove(tmp.Name())
	}()
	n, err := io.Copy(tmp, io.LimitReader(rc, nv.SizeBytes+1))
	if err != nil || n != nv.SizeBytes {
		slog.WarnContext(ctx, "rubygems hosted range spool incomplete", "name", nv.Name, "got", n, "want", nv.SizeBytes, "err", err)
		c.String(http.StatusBadGateway, "gem storage unavailable")
		return
	}
	http.ServeContent(c.Writer, c.Request, "", nv.CreatedAt, tmp)
	e.meterRead(c, reg, nv.Name, versionToken(nv.Version), int64(max(c.Writer.Size(), 0)))
}

// gemArtifact is the gateway artifact for a pushed .gem: its key is derived
// from the content digest, under the registry's storage prefix.
func gemArtifact(reg registries.Registry, name string, v rubygemspackage.Version) registry.Artifact {
	return registry.Artifact{
		Ecosystem:  rubygemsPublishedEcosystem,
		Name:       name,
		Version:    versionToken(v),
		Path:       v.Filename(name),
		StorageKey: rubygemspackage.BlobKey(reg.ID, v.ContentDigest),
	}
}
