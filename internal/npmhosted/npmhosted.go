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
	"log/slog"
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/catalog"
	"github.com/kurra-dev/kurra/internal/config"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/entitlement"
	"github.com/kurra-dev/kurra/internal/fileversion"
	"github.com/kurra-dev/kurra/internal/hosted"
	"github.com/kurra-dev/kurra/internal/npmpackage"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/reservations"
	"github.com/kurra-dev/kurra/internal/storage"
	"github.com/kurra-dev/kurra/internal/usage"
)

// npmPublishedEcosystem is the ecosystem name published tarballs carry in
// the catalog and provenance records, distinct from the mirror's "npm". Reads
// are metered under the registry's own ecosystem.
const npmPublishedEcosystem = "npm-published"

// ProvenanceIngester verifies and records a build-provenance bundle for a
// published artifact. digest is "<algorithm>:<hex>" of the stored bytes, and
// subjectName the name the bundle must give them ("pkg:npm/<name>@<version>"),
// so a bundle for one release cannot be replayed for another. verified is
// false when the bundle is malformed or its signature,
// certificate chain or subject do not check out, or when publishers is not
// empty and the signer matches none of its patterns, and the outcome is
// recorded either way; an error means the verification could not be carried
// out. Without publishers only the bundle itself is checked, not who signed it.
type ProvenanceIngester interface {
	IngestProvenance(ctx context.Context, tenantID, ecosystem, name, digest, subjectName string, evidence []byte, publishers []string) (verified bool, err error)
}

// requireVerifierMessage is the refusal of every publish to a registry that
// requires verified provenance when this build cannot verify it.
const requireVerifierMessage = "This registry requires verified provenance, but this kurra build has no provenance verifier, so it cannot accept publishes."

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
	// Reservations holds each registry's reserved names, which strict mode
	// checks a publish against. Required: publishing is refused without it,
	// because a missing store must not read as "nothing is reserved".
	Reservations reservations.Store
	// EverHosted records every name published, which feeds the tenant's
	// mirror deny list (the reservations.Denier also drops its cached
	// decisions). Required.
	EverHosted EverHostedRecorder
	// Guardrail refuses publishing a name a mirror of the tenant already
	// serves. nil skips it.
	Guardrail *reservations.Guardrail
	// Provenance verifies and records a real `npm publish --provenance`
	// bundle when one arrives inline in the publish payload's
	// `_attachments` map. nil means this build has no verifier: bundles are
	// not looked at, and a registry whose attestations setting is
	// require-valid refuses every publish.
	Provenance ProvenanceIngester
	// MaxPublishBytes caps a published tarball's decoded size; 0 means
	// config.DefaultNpmMaxPublishBytes.
	MaxPublishBytes int64
	// BaseURL is the instance's public base URL (KURRA_BASE_URL); the
	// tarball URLs in a packument are built on it.
	BaseURL string

	// docs holds rendered packuments by revision; see servePackument.
	docs docCache
}

const (
	// npmMetadataAllowance is the publish body's room for the packument
	// and provenance bundle on top of the base64 tarball. UNVERIFIED.
	npmMetadataAllowance int64 = 16 << 20
	// npmDistTagMaxBytes bounds `npm dist-tag add`'s bare JSON version string.
	npmDistTagMaxBytes int64 = 4 << 10
)

// Governed reports whether the handler was built with a Governance.
func (e *Handler) Governed() bool { return e.Governance != nil }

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

// EverHostedRecorder is the ever-hosted record's write side
// (*reservations.Denier).
type EverHostedRecorder interface {
	RecordPublish(ctx context.Context, tenantID string, ecosystem ecosystem.Ecosystem, name, registryID string) (reservations.EverHosted, error)
}

var _ api.NpmHosted = (*Handler)(nil)

// AllVersionsPurged implements reservations.PurgeChecker for npm: true when
// every version of the name, in every hosted npm registry of the tenant, is
// purged.
func (e *Handler) AllVersionsPurged(ctx context.Context, tenantID string, ecosystem ecosystem.Ecosystem, name string) (bool, error) {
	if ecosystem != registries.NPM {
		return false, nil
	}
	return e.Store.AllVersionsPurged(ctx, tenantID, name)
}

// FindHostedName implements reservations.HostedNameFinder for npm.
func (e *Handler) FindHostedName(ctx context.Context, scope reservations.NameScope, tenantID string, globs []string, excludeRegistryID string) (reservations.HostedName, bool, error) {
	return e.Store.FindHostedName(ctx, scope, tenantID, globs, excludeRegistryID)
}

var (
	_ reservations.PurgeChecker     = (*Handler)(nil)
	_ reservations.HostedNameFinder = (*Handler)(nil)
)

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

// tarballArtifact is the gateway artifact for a published tarball.
func tarballArtifact(reg registries.Registry, name, version string) registry.Artifact {
	return registry.Artifact{
		Ecosystem:  npmPublishedEcosystem,
		Name:       name,
		Path:       npmpackage.TarballFilename(name, version),
		StorageKey: npmpackage.TarballKey(reg.ID, name, version),
	}
}

// ServeTarball serves name's tarball from the hosted registry reg. The file
// name is mapped to a version row and only a ready version is served: a
// removed or purged one is a 404 whatever is still in storage. A miss is a
// 404; it never reaches an upstream.
//
// Responses carry Content-Length, a strong ETag (the tarball's sha256),
// Last-Modified and Accept-Ranges. HEAD and conditional requests are answered
// from the version row without reading the content. Delivery (stream, Range,
// or a 307 to storage in redirect delivery mode) and governance are
// api.ServeHostedFile's.
func (e *Handler) ServeTarball(c *gin.Context, reg registries.Registry, name, tarball string) {
	version, ok := fileversion.NPM(name, tarball)
	// The wildcard route can carry a path; only the bare file name is a tarball.
	if !ok || npmpackage.TarballFilename(name, version) != tarball {
		notFound(c, "tarball not found")
		return
	}
	v, err := e.Store.GetVersion(c.Request.Context(), reg.TenantID, reg.ID, name, version)
	switch {
	case errors.Is(err, npmpackage.ErrNotFound):
		notFound(c, "Not found")
		return
	case err != nil:
		lookupFailed(c, name, err)
		return
	}
	c.Header("Cache-Control", "private")
	api.ServeHostedFile(c, e.Gateway, api.HostedFile{
		Registry: reg, Artifact: tarballArtifact(reg, name, version), Name: name, Version: v.Version,
		Size: v.SizeBytes, ETag: `"` + v.ContentDigest + `"`, ModTime: v.CreatedAt,
		ContentType: "application/octet-stream", Class: registries.RouteArtifact,
	}, api.HostedHooks{
		Failed: func(err error) { e.tarballFailed(c, name, version, err) },
		Meter:  func(n int64, redirected bool) { e.meterRead(c, reg, name, v.Version, n, redirected) },
	})
}

// HostedFileServed reports whether reg serves the tarball rec names: only a
// ready version's, as ServeTarball serves it.
func (e *Handler) HostedFileServed(ctx context.Context, reg registries.Registry, rec catalog.Record) (bool, error) {
	version, ok := fileversion.NPM(rec.Name, rec.Path)
	if !ok || npmpackage.TarballFilename(rec.Name, version) != rec.Path || rec.StorageKey != npmpackage.TarballKey(reg.ID, rec.Name, version) {
		return false, nil
	}
	_, err := e.Store.GetVersion(ctx, reg.TenantID, reg.ID, rec.Name, version)
	if errors.Is(err, npmpackage.ErrNotFound) {
		return false, nil
	}
	return err == nil, err
}

// tarballFailed answers a failed read of a tarball's object: a missing object
// is a 404, a tenant without a bucket its own error, anything else a 502.
func (e *Handler) tarballFailed(c *gin.Context, name, version string, err error) {
	switch {
	case errors.Is(err, storage.ErrNotFound):
		notFound(c, "tarball not found")
	case api.IsBucketNotConfigured(err):
		c.JSON(api.BucketNotConfiguredStatus, gin.H{"error": api.BucketNotConfiguredMessage})
	default:
		slog.WarnContext(c.Request.Context(), "npm hosted tarball read failed", "name", name, "version", version, "err", err)
		c.JSON(http.StatusBadGateway, gin.H{"error": "tarball storage unavailable"})
	}
}

// meterRead meters a download through the governance seam, or the usage
// recorder when there is none, under the registry's ecosystem. bytes are the
// bytes streamed, or the tarball's size when the download was redirected to
// storage. A request that served no bytes (HEAD, 304) is not a download.
func (e *Handler) meterRead(c *gin.Context, reg registries.Registry, name, version string, bytes int64, redirected bool) {
	if bytes <= 0 {
		return
	}
	ctx := c.Request.Context()
	if e.Governance != nil {
		e.reportEvent(ctx, reg, api.PrincipalFrom(c), hosted.Event{Kind: hosted.EventRead, Name: name, Version: version, Bytes: bytes, Redirected: redirected}, "read")
		return
	}
	hosted.MeterRead(ctx, e.Usage, reg, bytes, redirected)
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

// npmDistObject builds a published version's "dist" object — always
// server-derived from the actual stored tarball bytes (see
// npmpackage.Version's doc comment), never the client-declared values a
// publish payload sent.
func npmDistObject(registryURL, name, version string, v npmpackage.Version) map[string]any {
	return map[string]any{
		"shasum":    v.Shasum,
		"integrity": v.Integrity,
		"tarball":   registryURL + "/" + name + "/-/" + npmpackage.TarballFilename(name, version),
	}
}
