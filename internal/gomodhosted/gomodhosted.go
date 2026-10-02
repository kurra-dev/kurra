// Package gomodhosted serves the Go registries of kind hosted: kurra is the
// origin for the modules uploaded to them, and a miss is a 404, never a fetch
// from proxy.golang.org. Handler satisfies api.GoModuleHosted. GOPROXY is
// read-only by spec, so there is no public write protocol to implement: the
// write side (RegisterRoutes) is an /api/v1 admin endpoint, not an ecosystem
// route. See docs/go/README.md.
package gomodhosted

import (
	"bytes"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
	"golang.org/x/mod/module"
	"golang.org/x/mod/semver"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/config"
	"github.com/kurra-dev/kurra/internal/entitlement"
	"github.com/kurra-dev/kurra/internal/gomodpackage"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/storage"
	"github.com/kurra-dev/kurra/internal/usage"
)

// goModulePublishedEcosystem is the ecosystem name uploaded modules carry in
// the catalog and usage records, distinct from the mirror's "go".
const goModulePublishedEcosystem = "go-published"

// Handler serves hosted Go registries from a Store, a Gateway (for zip
// storage) and Usage (for metering).
type Handler struct {
	Store   gomodpackage.Store
	Gateway *cache.Gateway
	Usage   usage.Store
	// Entitlement gates the upload route behind
	// entitlement.FeatureHostedRegistry. Reads never check it, so a lapsed
	// organization keeps serving what it uploaded. Required: a nil
	// Entitlement is a caller bug, not "unlicensed."
	Entitlement entitlement.Checker
	// MaxUploadBytes caps the module zip; 0 means
	// config.DefaultGoMaxUploadBytes.
	MaxUploadBytes int64
}

var _ api.GoModuleHosted = (*Handler)(nil)

func (e *Handler) maxZipBytes() int64 {
	if e.MaxUploadBytes > 0 {
		return e.MaxUploadBytes
	}
	return config.DefaultGoMaxUploadBytes
}

// lookupFailed answers a store error with a 502 and never falls back to a
// mirror.
func lookupFailed(c *gin.Context, what string, err error) {
	slog.WarnContext(c.Request.Context(), "go hosted lookup failed", "what", what, "err", err)
	c.String(http.StatusBadGateway, "lookup failed")
}

// ServeMeta serves escapedModule's "@latest" or "@v/list" document from the
// hosted registry reg. A module the registry has no ready version of is a
// 404: it never reaches an upstream.
//
// @latest picks the highest non-prerelease version by semver precedence
// (golang.org/x/mod/semver), falling back to the highest version overall if
// every uploaded version is a prerelease, an approximation of
// proxy.golang.org's own selection; see docs/go/README.md.
func (e *Handler) ServeMeta(c *gin.Context, reg registries.Registry, escapedModule, metaPath string) {
	_, versions, err := e.Store.ListVersions(c.Request.Context(), reg.TenantID, reg.ID, escapedModule)
	switch {
	case errors.Is(err, gomodpackage.ErrNotFound):
		c.String(http.StatusNotFound, "module not found")
		return
	case err != nil:
		lookupFailed(c, "meta "+escapedModule, err)
		return
	}

	switch metaPath {
	case "@v/list":
		vs := make([]string, len(versions))
		for i, v := range versions {
			vs[i] = v.Version
		}
		semver.Sort(vs)
		c.Data(http.StatusOK, "text/plain; charset=utf-8", joinLines(vs))
	case "@latest":
		latest, ok := pickLatest(versions)
		if !ok {
			c.String(http.StatusNotFound, "no versions published")
			return
		}
		c.JSON(http.StatusOK, infoDoc(latest))
	default:
		c.String(http.StatusNotFound, "not found")
	}
}

func joinLines(lines []string) []byte {
	var buf bytes.Buffer
	for _, l := range lines {
		buf.WriteString(l)
		buf.WriteByte('\n')
	}
	return buf.Bytes()
}

// pickLatest selects @latest's target version — see ServeMeta's doc for the
// selection rule.
func pickLatest(versions []gomodpackage.Version) (gomodpackage.Version, bool) {
	if len(versions) == 0 {
		return gomodpackage.Version{}, false
	}
	best := versions[0]
	bestIsPrerelease := semver.Prerelease(best.Version) != ""
	for _, v := range versions[1:] {
		isPrerelease := semver.Prerelease(v.Version) != ""
		switch {
		case bestIsPrerelease && !isPrerelease:
			best, bestIsPrerelease = v, false
		case bestIsPrerelease == isPrerelease && semver.Compare(v.Version, best.Version) > 0:
			best = v
		}
	}
	return best, true
}

// infoDoc builds a version's .info JSON document: {"Version", "Time"} per the
// GOPROXY protocol. kurra has no commit time to report, so Time is the
// upload time, which the protocol allows; see docs/go/README.md.
func infoDoc(v gomodpackage.Version) gin.H {
	return gin.H{"Version": v.Version, "Time": v.CreatedAt.UTC().Format(time.RFC3339)}
}

// ServeContent serves the version's .info, .mod or .zip from the hosted
// registry reg. escapedVersion is the version as it appears in the URL. A
// version the registry has no ready copy of is a 404 and never reaches an
// upstream; a storage failure is not a miss and is answered as the failure it
// is.
func (e *Handler) ServeContent(c *gin.Context, reg registries.Registry, escapedModule, escapedVersion, ext string) {
	ctx := c.Request.Context()
	version, err := module.UnescapeVersion(escapedVersion)
	if err != nil {
		c.String(http.StatusNotFound, "version not found")
		return
	}
	v, err := e.Store.GetVersion(ctx, reg.TenantID, reg.ID, escapedModule, version)
	switch {
	case errors.Is(err, gomodpackage.ErrNotFound):
		c.String(http.StatusNotFound, "version not found")
		return
	case err != nil:
		lookupFailed(c, "content "+escapedModule+"@"+version, err)
		return
	}

	switch ext {
	case "info":
		c.JSON(http.StatusOK, infoDoc(v))
	case "mod":
		c.Data(http.StatusOK, "text/plain; charset=utf-8", []byte(v.GoModContent))
	case "zip":
		e.serveZip(c, reg, escapedModule, v)
	default:
		c.String(http.StatusNotFound, "not found")
	}
}

// zipArtifact is the gateway artifact for an uploaded module zip: its key is
// derived from the content digest, under the registry's storage prefix.
func zipArtifact(reg registries.Registry, escapedModule, version, digest string) registry.Artifact {
	return registry.Artifact{
		Ecosystem:  goModulePublishedEcosystem,
		Name:       escapedModule,
		Version:    version,
		Path:       "zip",
		StorageKey: gomodpackage.BlobKey(reg.ID, digest),
	}
}

func (e *Handler) serveZip(c *gin.Context, reg registries.Registry, escapedModule string, v gomodpackage.Version) {
	ctx := c.Request.Context()
	rc, err := e.Gateway.GetDirect(ctx, api.PrincipalFrom(c), zipArtifact(reg, escapedModule, v.Version, v.ContentDigest))
	switch {
	case api.IsBucketNotConfigured(err):
		c.String(api.BucketNotConfiguredStatus, api.BucketNotConfiguredMessage)
		return
	case errors.Is(err, storage.ErrNotFound):
		// A ready row whose zip is missing is damage, not an absent module: a
		// 404 would let the client fall through to the next proxy.
		slog.ErrorContext(ctx, "go hosted zip missing for a ready version", "module", escapedModule, "version", v.Version)
		c.String(http.StatusBadGateway, "module zip unavailable")
		return
	case err != nil:
		slog.WarnContext(ctx, "go hosted zip read failed", "module", escapedModule, "version", v.Version, "err", err)
		c.String(http.StatusBadGateway, "module zip unavailable")
		return
	}
	defer func() { _ = rc.Close() }()

	c.Header("Content-Type", "application/zip")
	c.Header("Content-Length", strconv.FormatInt(v.SizeBytes, 10))
	n, copyErr := io.Copy(c.Writer, rc)
	if copyErr != nil {
		slog.WarnContext(ctx, "go hosted module zip copy interrupted", "module", escapedModule, "version", v.Version, "err", copyErr)
	}
	if err := e.Usage.RecordRequest(ctx, reg.TenantID, goModulePublishedEcosystem, n, true); err != nil {
		slog.WarnContext(ctx, "usage record failed", "err", err)
	}
}
