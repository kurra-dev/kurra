package cargohosted

import (
	"errors"
	"log/slog"
	"net/http"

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
// Delivery (stream, Range, or a 307 to storage in redirect delivery mode)
// and governance are api.ServeHostedFile's.
func (e *Handler) ServeDownload(c *gin.Context, reg registries.Registry, name, version string) {
	ctx := c.Request.Context()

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
	c.Header("Cache-Control", "private")
	api.ServeHostedFile(c, e.Gateway, api.HostedFile{
		Registry: reg, Artifact: crateArtifact(reg, name, v), Name: name, Version: version,
		Size: v.SizeBytes, ETag: `"` + v.ContentDigest + `"`, ModTime: v.PublishedAt,
		ContentType: "application/octet-stream", Class: registries.RouteArtifact,
	}, api.HostedHooks{
		Failed: func(err error) { e.storageFailed(c, name, version, err) },
		Meter:  func(n int64, redirected bool) { e.meterRead(c, reg, name, version, n, redirected) },
	})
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
