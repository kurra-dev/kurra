package cargohosted

import (
	"errors"
	"io"
	"log/slog"
	"net/http"
	"os"
	"strconv"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/cargopackage"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/storage"
)

// ServeDownload serves name's version .crate from the hosted registry reg.
// Only a ready version is served, whatever is still in storage; a miss, or a
// version an administrator removed, is a 404 and never reaches an upstream. A storage failure is not a miss: it is
// answered as the failure it is. A yanked version is served like any other.
//
// Responses carry Content-Length, a strong ETag (the crate's sha256, the
// index's cksum), Last-Modified and Accept-Ranges. HEAD and conditional
// requests are answered from the version row without reading the content.
// A Range request is answered from a temporary copy of the object, because
// the storage layer streams whole objects only; a plain GET streams straight
// through.
func (e *Handler) ServeDownload(c *gin.Context, reg registries.Registry, name, version string) {
	ctx := c.Request.Context()
	principal := api.PrincipalFrom(c)

	v, err := e.Store.GetVersion(ctx, reg.TenantID, reg.ID, name, version)
	switch {
	case errors.Is(err, cargopackage.ErrRemoved):
		cargoError(c, http.StatusNotFound, "crate version `"+version+"` was removed by an administrator")
		return
	case errors.Is(err, cargopackage.ErrNotFound):
		cargoError(c, http.StatusNotFound, "crate version not found")
		return
	case err != nil:
		lookupFailed(c, "download "+name+" "+version, err)
		return
	}
	if api.WriteNotModified(c, `"`+v.ContentDigest+`"`, v.PublishedAt) {
		return
	}
	c.Header("Content-Type", "application/octet-stream")
	c.Header("Accept-Ranges", "bytes")
	c.Header("Cache-Control", "private")
	art := crateArtifact(reg, name, v)

	if c.Request.Method == http.MethodHead {
		present, err := e.Gateway.ExistsDirect(ctx, principal, art)
		if err != nil {
			e.storageFailed(c, name, version, err)
			return
		}
		if !present {
			e.storageFailed(c, name, version, storage.ErrNotFound)
			return
		}
		c.Header("Content-Length", strconv.FormatInt(v.SizeBytes, 10))
		c.Status(http.StatusOK)
		c.Writer.WriteHeaderNow()
		return
	}

	rc, err := e.Gateway.GetDirect(ctx, principal, art)
	if err != nil {
		e.storageFailed(c, name, version, err)
		return
	}
	defer func() { _ = rc.Close() }()

	if c.GetHeader("Range") != "" {
		e.serveRange(c, reg, name, v, rc)
		return
	}
	c.Header("Content-Length", strconv.FormatInt(v.SizeBytes, 10))
	n, copyErr := io.Copy(c.Writer, rc)
	if copyErr != nil {
		slog.WarnContext(ctx, "cargo published crate copy interrupted", "name", name, "version", version, "err", copyErr)
	}
	e.meterRead(c, reg, name, version, n)
}

// storageFailed answers a failed read of a crate's object: a missing object is
// a 404, a tenant without a bucket its own error, anything else a 502, never a
// 404 that looks like a removal.
func (e *Handler) storageFailed(c *gin.Context, name, version string, err error) {
	c.Writer.Header().Del("ETag")
	c.Writer.Header().Del("Last-Modified")
	switch {
	case errors.Is(err, storage.ErrNotFound):
		cargoError(c, http.StatusNotFound, "crate version not found")
	case api.IsBucketNotConfigured(err):
		cargoError(c, api.BucketNotConfiguredStatus, api.BucketNotConfiguredMessage)
	default:
		slog.WarnContext(c.Request.Context(), "cargo hosted crate read failed", "name", name, "version", version, "err", err)
		cargoError(c, http.StatusBadGateway, "crate storage unavailable")
	}
}

// serveRange answers a Range or If-Range request: the object is copied to a
// temporary file, which http.ServeContent can seek, and the ranges are served
// from it.
func (e *Handler) serveRange(c *gin.Context, reg registries.Registry, name string, v cargopackage.Version, rc io.Reader) {
	ctx := c.Request.Context()
	tmp, err := os.CreateTemp("", "kurra-cargo-range-*")
	if err != nil {
		slog.WarnContext(ctx, "cargo hosted range spool failed", "name", name, "err", err)
		cargoError(c, http.StatusBadGateway, "crate storage unavailable")
		return
	}
	defer func() {
		_ = tmp.Close()
		_ = os.Remove(tmp.Name())
	}()
	n, err := io.Copy(tmp, io.LimitReader(rc, v.SizeBytes+1))
	if err != nil || n != v.SizeBytes {
		slog.WarnContext(ctx, "cargo hosted range spool incomplete", "name", name, "got", n, "want", v.SizeBytes, "err", err)
		cargoError(c, http.StatusBadGateway, "crate storage unavailable")
		return
	}
	http.ServeContent(c.Writer, c.Request, "", v.PublishedAt, tmp)
	e.meterRead(c, reg, name, v.Version, int64(max(c.Writer.Size(), 0)))
}

// crateArtifact is the gateway artifact for a published .crate: its key is
// derived from the content digest, under the registry's storage prefix.
func crateArtifact(reg registries.Registry, name string, v cargopackage.Version) registry.Artifact {
	return registry.Artifact{
		Ecosystem:  cargoPublishedEcosystem,
		Name:       name,
		Version:    v.Version,
		Path:       name + "-" + v.Version + ".crate",
		StorageKey: cargopackage.BlobKey(reg.ID, v.ContentDigest),
	}
}
