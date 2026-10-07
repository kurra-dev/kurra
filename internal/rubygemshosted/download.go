package rubygemshosted

import (
	"errors"
	"log/slog"
	"net/http"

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
// requests are answered from the version row without reading the content.
// Delivery (stream, Range, or a 307 to storage in redirect delivery mode) and
// governance are api.ServeHostedFile's.
func (e *Handler) ServeGemFile(c *gin.Context, reg registries.Registry, filename string) {
	ctx := c.Request.Context()

	nv, err := e.Store.GetByFilename(ctx, reg.TenantID, reg.ID, filename)
	switch {
	case errors.Is(err, rubygemspackage.ErrNotFound):
		c.String(http.StatusNotFound, "gem not found")
		return
	case err != nil:
		lookupFailed(c, "download "+filename, err)
		return
	}
	c.Header("Cache-Control", "private")
	api.ServeHostedFile(c, e.Gateway, api.HostedFile{
		Registry: reg, Artifact: gemArtifact(reg, nv.Name, nv.Version), Name: nv.Name, Version: versionToken(nv.Version),
		Size: nv.SizeBytes, ETag: `"` + nv.ContentDigest + `"`, ModTime: nv.CreatedAt,
		ContentType: "application/octet-stream", Class: registries.RouteArtifact,
	}, api.HostedHooks{
		Failed: func(err error) { e.storageFailed(c, filename, err) },
		Meter:  func(n int64, redirected bool) { e.meterRead(c, reg, nv.Name, versionToken(nv.Version), n, redirected) },
	})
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
