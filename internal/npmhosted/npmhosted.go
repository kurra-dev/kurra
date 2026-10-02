// Package npmhosted serves the npm registries of kind hosted: kurra is the
// origin for what is published to them, and a miss is a 404, never a fetch
// from a public registry. See kurra's docs/npm/README.md. Handler satisfies
// api.NpmHosted.
package npmhosted

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/config"
	"github.com/kurra-dev/kurra/internal/entitlement"
	"github.com/kurra-dev/kurra/internal/hosted"
	"github.com/kurra-dev/kurra/internal/npmpackage"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/usage"
)

// npmPublishedEcosystem is the ecosystem name published tarballs carry in
// the catalog, usage and provenance records, distinct from the mirror's
// "npm".
const npmPublishedEcosystem = "npm-published"

// ProvenanceIngester verifies and records a build-provenance bundle for a
// published artifact. digest is "<algorithm>:<hex>" of the stored bytes.
type ProvenanceIngester interface {
	IngestProvenance(ctx context.Context, tenantID, ecosystem, name, digest string, evidence []byte) error
}

// Handler serves hosted npm registries from a Store, a
// Gateway (for tarball storage) and Usage (for metering).
type Handler struct {
	Store   npmpackage.Store
	Gateway *cache.Gateway
	Usage   usage.Store
	// Entitlement gates publish, deprecate and dist-tag writes behind
	// entitlement.FeatureHostedRegistry — see requireHostedLicensed.
	// Required: a nil Entitlement is a caller bug, not "unlicensed."
	Entitlement entitlement.Checker
	// Governance records the audit event of every write, refused attempts
	// included. nil skips auditing.
	Governance hosted.Governance
	// Provenance recognizes and verifies a real `npm publish --provenance`
	// bundle when one arrives inline in the publish payload's
	// `_attachments` map. nil just means bundle recognition is skipped;
	// publish succeeds either way.
	Provenance ProvenanceIngester
	// MaxPublishBytes caps a published tarball's decoded size; 0 means
	// config.DefaultNpmMaxPublishBytes.
	MaxPublishBytes int64
	// BaseURL is the instance's public base URL (KURRA_BASE_URL); the
	// tarball URLs in a packument are built on it.
	BaseURL string
}

const (
	// npmMetadataAllowance is the publish body's room for the packument
	// and provenance bundle on top of the base64 tarball. UNVERIFIED.
	npmMetadataAllowance int64 = 16 << 20
	// npmDistTagMaxBytes bounds `npm dist-tag add`'s bare JSON version string.
	npmDistTagMaxBytes int64 = 4 << 10
)

func (e *Handler) maxTarballBytes() int64 {
	if e.MaxPublishBytes > 0 {
		return e.MaxPublishBytes
	}
	return config.DefaultNpmMaxPublishBytes
}

// maxBodyBytes is the base64-encoded tarball limit plus npmMetadataAllowance.
func (e *Handler) maxBodyBytes() int64 {
	return int64(base64.StdEncoding.EncodedLen(int(e.maxTarballBytes()))) + npmMetadataAllowance
}

// readBoundedBody reads the request body up to limit, writing 413 (or 400)
// and returning false when it can't.
func readBoundedBody(c *gin.Context, limit int64) ([]byte, bool) {
	body, err := registry.ReadAllBounded(c.Request.Body, c.Request.ContentLength, limit)
	if errors.Is(err, registry.ErrTooLarge) {
		npmTooLarge(c, fmt.Sprintf("request body exceeds %d bytes", limit))
		return nil, false
	}
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": fmt.Sprintf("read body: %v", err)})
		return nil, false
	}
	return body, true
}

// npmTooLarge writes 413 in the registry's {"error": ...} shape, which the
// npm CLI appends to its error message.
func npmTooLarge(c *gin.Context, msg string) {
	c.JSON(http.StatusRequestEntityTooLarge, gin.H{"error": msg})
}

var _ api.NpmHosted = (*Handler)(nil)

// HostedNames implements api.NpmHosted.
func (e *Handler) HostedNames(ctx context.Context, tenantID string, names []string) (map[string]bool, error) {
	return e.Store.HostedNames(ctx, tenantID, names)
}

// licensed reports whether the calling principal's organization is licensed
// for entitlement.FeatureHostedRegistry. Called only for publish, deprecate
// and dist-tag writes. Reads and unpublish stay ungated so a lapsed
// organization's packages keep serving and can still be removed.
func (e *Handler) licensed(c *gin.Context) (bool, error) {
	return e.Entitlement.HasFeature(c.Request.Context(), api.PrincipalFrom(c).OrganizationID, entitlement.FeatureHostedRegistry)
}

// notFound writes a 404 in the registry's {"error": ...} shape.
func notFound(c *gin.Context, message string) {
	c.JSON(http.StatusNotFound, gin.H{"error": message})
}

// lookupFailed writes a 500 for a store error; it never falls back to a
// mirror.
func lookupFailed(c *gin.Context, name string, err error) {
	slog.WarnContext(c.Request.Context(), "npm hosted package lookup failed", "name", name, "err", err)
	c.JSON(http.StatusInternalServerError, gin.H{"error": "lookup failed"})
}

// objectKey is where a tarball lives in the tenant's bucket: under the
// registry's storage prefix, so purging the registry deletes it.
func objectKey(reg registries.Registry, name, file string) string {
	return registries.StoragePrefix(reg.ID) + "npm/" + name + "/" + file
}

// tarballArtifact is the gateway artifact for a published tarball.
func tarballArtifact(reg registries.Registry, name, file string) registry.Artifact {
	return registry.Artifact{Ecosystem: npmPublishedEcosystem, Name: name, Path: file, StorageKey: objectKey(reg, name, file)}
}

// ServeTarball serves name's tarball from the hosted registry reg. A miss
// is a 404; it never reaches an upstream.
func (e *Handler) ServeTarball(c *gin.Context, reg registries.Registry, name, tarball string) {
	ctx := c.Request.Context()
	principal := api.PrincipalFrom(c)

	_, err := e.Store.GetPackage(ctx, reg.TenantID, reg.ID, name)
	switch {
	case errors.Is(err, npmpackage.ErrNotFound):
		notFound(c, "Not found")
		return
	case err != nil:
		lookupFailed(c, name, err)
		return
	}
	rc, err := e.Gateway.GetDirect(ctx, principal, tarballArtifact(reg, name, tarball))
	if err != nil {
		notFound(c, "tarball not found")
		return
	}
	defer func() { _ = rc.Close() }()

	n, copyErr := io.Copy(c.Writer, rc)
	if copyErr != nil {
		slog.WarnContext(ctx, "npm published tarball copy interrupted", "name", name, "err", copyErr)
	}
	if err := e.Usage.RecordRequest(ctx, reg.TenantID, npmPublishedEcosystem, n, true); err != nil {
		slog.WarnContext(ctx, "usage record failed", "err", err)
	}
}

// ServeMetadata serves name's packument from the hosted registry reg.
func (e *Handler) ServeMetadata(c *gin.Context, reg registries.Registry, name string) {
	pkg, err := e.Store.GetPackage(c.Request.Context(), reg.TenantID, reg.ID, name)
	switch {
	case errors.Is(err, npmpackage.ErrNotFound):
		notFound(c, "Not found")
	case err != nil:
		lookupFailed(c, name, err)
	default:
		e.servePackument(c, reg, pkg)
	}
}

// ServeDistTagsList serves `npm dist-tag ls` (GET
// -/package/{pkg}/dist-tags) for a package of the hosted registry reg.
func (e *Handler) ServeDistTagsList(c *gin.Context, reg registries.Registry, name string) {
	pkg, err := e.Store.GetPackage(c.Request.Context(), reg.TenantID, reg.ID, name)
	switch {
	case errors.Is(err, npmpackage.ErrNotFound):
		notFound(c, "package not found")
		return
	case err != nil:
		lookupFailed(c, name, err)
		return
	}
	tags := pkg.DistTags
	if tags == nil {
		tags = map[string]string{}
	}
	c.JSON(http.StatusOK, tags)
}

// servePackument builds and serves the npm packument for a package of the
// hosted registry reg, from npmpackage rather than fetched from anywhere. It
// is always the full document, whatever the Accept header says: the "_rev"
// that `npm unpublish`, `npm deprecate` and `npm owner` read through
// `?write=true` (sent with the abbreviated Accept) lives in it.
func (e *Handler) servePackument(c *gin.Context, reg registries.Registry, pkg npmpackage.Package) {
	versions, err := e.Store.ListVersions(c.Request.Context(), reg.TenantID, reg.ID, pkg.Name)
	if err != nil {
		lookupFailed(c, pkg.Name, err)
		return
	}

	base := api.RegistryPublicURL(c, e.BaseURL, reg)
	versionsDoc := make(map[string]any, len(versions))
	for _, v := range versions {
		manifest := maps.Clone(v.Manifest)
		if manifest == nil {
			manifest = map[string]any{}
		}
		manifest["name"] = pkg.Name
		manifest["version"] = v.Version
		manifest["_id"] = pkg.Name + "@" + v.Version
		manifest["dist"] = npmDistObject(base, pkg.Name, v.Version, v)
		if v.Deprecated != "" {
			manifest["deprecated"] = v.Deprecated
		} else {
			delete(manifest, "deprecated")
		}
		versionsDoc[v.Version] = manifest
	}

	distTags := pkg.DistTags
	if distTags == nil {
		distTags = map[string]string{}
	}

	c.JSON(http.StatusOK, gin.H{
		"_id":       pkg.Name,
		"name":      pkg.Name,
		"dist-tags": distTags,
		"versions":  versionsDoc,
		"_rev":      npmpackage.RevString(pkg),
	})
}

// npmDistObject builds a published version's "dist" object — always
// server-derived from the actual stored tarball bytes (see
// npmpackage.Version's doc comment), never the client-declared values a
// publish payload sent.
func npmDistObject(registryURL, name, version string, v npmpackage.Version) map[string]any {
	return map[string]any{
		"shasum":    v.Shasum,
		"integrity": v.Integrity,
		"tarball":   registryURL + "/" + name + "/-/" + npmTarballFilename(name, version),
	}
}

// npmTarballFilename mirrors registry.npmjs.org's own convention: the
// scope, if any, is dropped from the filename itself (only the URL path
// carries it) — "@myorg/foo" version "1.0.0" is "foo-1.0.0.tgz".
func npmTarballFilename(name, version string) string {
	base := name
	if i := strings.LastIndex(name, "/"); i >= 0 {
		base = name[i+1:]
	}
	return base + "-" + version + ".tgz"
}
