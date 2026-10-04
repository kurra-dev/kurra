// Package rpmhosted serves the RPM registries of kind hosted: kurra is the
// origin for the packages uploaded to them, and a miss is a 404, never a fetch
// from another repository. Handler satisfies api.RPMHosted. yum and dnf have
// no push protocol (a repository is the repodata a tool such as createrepo
// generates beside a directory of .rpm files), so the write side is an
// /api/v1 admin endpoint (RegisterRoutes) and kurra generates the repodata
// itself. See docs/rpm/README.md.
//
// Signing: kurra never signs and holds no private key. A registry with the
// "tenant" signing mode generates every repomd.xml as a pending snapshot that
// is not served; the tenant signs it elsewhere and uploads the detached
// signature, which kurra verifies against the public keys registered on the
// registry and then serves verbatim next to the repomd.xml it signs.
package rpmhosted

import (
	"errors"
	"io"
	"log/slog"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/config"
	"github.com/kurra-dev/kurra/internal/entitlement"
	"github.com/kurra-dev/kurra/internal/hosted"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/reservations"
	"github.com/kurra-dev/kurra/internal/rpmpackage"
	"github.com/kurra-dev/kurra/internal/signingkeys"
	"github.com/kurra-dev/kurra/internal/storage"
	"github.com/kurra-dev/kurra/internal/usage"
)

// rpmPublishedEcosystem is the ecosystem name uploaded packages carry in the
// catalog and usage records, distinct from the mirror's "rpm".
const rpmPublishedEcosystem = "rpm-published"

var metadataFileName = regexp.MustCompile(metadataFileRE)

// Handler serves hosted RPM registries from a Store, a Gateway (for package
// and metadata storage) and Usage (for metering).
type Handler struct {
	Store   rpmpackage.Store
	Gateway *cache.Gateway
	Usage   usage.Store
	// Keys holds the public keys registered on each registry: packages that
	// carry a signature must verify against them, and so must the signature
	// of a repomd.xml.
	Keys signingkeys.Store
	// Entitlement gates uploads and the activation of a signed snapshot
	// behind entitlement.FeatureHostedRegistry. Reads, removal, restore and
	// purge never check it, so a lapsed organization keeps serving what it
	// uploaded and can still take it down. Required: a nil Entitlement is a
	// caller bug, not "unlicensed."
	Entitlement entitlement.Checker
	// Governance audits uploads, removals, restores and purges. Nil skips
	// auditing.
	Governance hosted.Governance
	// Reservations holds each registry's reserved name patterns, which strict
	// mode checks an upload against. Required: uploading is refused without
	// it, because a missing store must not read as "nothing is reserved".
	Reservations reservations.Store
	// EverHosted records every package name uploaded, which feeds the tenant's
	// mirror deny list (the reservations.Denier also drops its cached
	// decisions). nil skips recording.
	EverHosted EverHostedRecorder
	// Guardrail refuses uploading a name a mirror of the tenant already
	// lists. nil skips it.
	Guardrail *reservations.Guardrail
	// MaxUploadBytes caps one .rpm; 0 means config.DefaultRPMMaxUploadBytes.
	MaxUploadBytes int64
}

var _ api.RPMHosted = (*Handler)(nil)

func (h *Handler) maxUploadBytes() int64 {
	if h.MaxUploadBytes > 0 {
		return h.MaxUploadBytes
	}
	return config.DefaultRPMMaxUploadBytes
}

// ServePath dispatches repoRelativePath across the registry's repodata/
// documents and Packages/ files. It reports false for any other path, which
// the caller answers with a 404.
func (h *Handler) ServePath(c *gin.Context, reg registries.Registry, repoRelativePath string) bool {
	switch repoRelativePath {
	case "repodata/repomd.xml":
		h.serveRepomd(c, reg)
		return true
	case "repodata/repomd.xml.asc":
		h.serveSignature(c, reg)
		return true
	case "repodata/repomd.xml.key":
		h.serveKey(c, reg)
		return true
	}
	if name, ok := strings.CutPrefix(repoRelativePath, "repodata/"); ok && metadataFileName.MatchString(name) {
		h.serveMetadata(c, reg, name)
		return true
	}
	if name, ok := strings.CutPrefix(repoRelativePath, "Packages/"); ok {
		h.servePackage(c, reg, name)
		return true
	}
	return false
}

// lookupFailed answers a store error with a 502 and never falls back to
// another repository.
func lookupFailed(c *gin.Context, what string, err error) {
	slog.WarnContext(c.Request.Context(), "rpm hosted lookup failed", "what", what, "err", err)
	c.String(http.StatusBadGateway, "lookup failed")
}

// notModified answers an If-None-Match that names etag.
func notModified(c *gin.Context, etag string) bool {
	c.Header("ETag", etag)
	for _, candidate := range strings.Split(c.GetHeader("If-None-Match"), ",") {
		if strings.TrimPrefix(strings.TrimSpace(candidate), "W/") == etag {
			c.Status(http.StatusNotModified)
			return true
		}
	}
	return false
}

// activeSnapshot loads the snapshot the registry serves. A registry without
// tenant signing that has none yet (or whose snapshot is behind its packages,
// after a failed regeneration) generates one; with tenant signing nothing is
// served until the first signature is accepted.
func (h *Handler) activeSnapshot(c *gin.Context, reg registries.Registry) (rpmpackage.Snapshot, bool) {
	ctx := c.Request.Context()
	if registries.RPMSigning(reg.Settings) != registries.SigningTenant {
		if err := h.regenerate(ctx, reg); err != nil {
			if api.IsBucketNotConfigured(err) {
				c.String(api.BucketNotConfiguredStatus, api.BucketNotConfiguredMessage)
				return rpmpackage.Snapshot{}, false
			}
			lookupFailed(c, "regenerate", err)
			return rpmpackage.Snapshot{}, false
		}
	}
	snap, err := h.Store.ActiveSnapshot(ctx, reg.TenantID, reg.ID)
	switch {
	case errors.Is(err, rpmpackage.ErrNotFound):
		c.String(http.StatusNotFound, "this repository has no signed snapshot yet")
		return rpmpackage.Snapshot{}, false
	case err != nil:
		lookupFailed(c, "snapshot", err)
		return rpmpackage.Snapshot{}, false
	}
	return snap, true
}

func (h *Handler) serveRepomd(c *gin.Context, reg registries.Registry) {
	snap, ok := h.activeSnapshot(c, reg)
	if !ok {
		return
	}
	c.Header("Cache-Control", "private, no-cache")
	api.ServeBuffered(c, "application/xml", `"`+snap.RepomdSHA256+`"`, snapshotTime(snap), snap.Repomd)
}

// serveSignature serves the signature the tenant uploaded for the active
// repomd.xml, byte for byte.
func (h *Handler) serveSignature(c *gin.Context, reg registries.Registry) {
	snap, ok := h.activeSnapshot(c, reg)
	if !ok {
		return
	}
	if len(snap.Signature) == 0 {
		c.String(http.StatusNotFound, "this repository's metadata is not signed")
		return
	}
	c.Header("Cache-Control", "private, no-cache")
	api.ServeBuffered(c, "application/pgp-signature", bodyETag(snap.Signature), snapshotTime(snap), snap.Signature)
}

// serveKey serves the public keys registered on the registry, armored, for
// clients that import the repository key from gpgkey=.../repodata/repomd.xml.key.
func (h *Handler) serveKey(c *gin.Context, reg registries.Registry) {
	keys, err := h.Keys.List(c.Request.Context(), reg.TenantID, reg.ID)
	if err != nil {
		lookupFailed(c, "keys", err)
		return
	}
	var body strings.Builder
	for _, k := range keys {
		if k.RevokedAt != nil || k.KeyType == signingkeys.KeyTypeRSA {
			continue
		}
		body.WriteString(strings.TrimSpace(k.PublicKey))
		body.WriteString("\n")
	}
	if body.Len() == 0 {
		c.String(http.StatusNotFound, "no signing key is registered on this repository")
		return
	}
	c.Header("Cache-Control", "private, no-cache")
	api.ServeBuffered(c, "application/pgp-keys", bodyETag([]byte(body.String())), time.Time{}, []byte(body.String()))
}

// serveMetadata serves a generated primary, filelists or other document. Its
// name carries its checksum, so it never changes and may be cached for good.
func (h *Handler) serveMetadata(c *gin.Context, reg registries.Registry, name string) {
	ctx := c.Request.Context()
	if notModified(c, `"`+strings.SplitN(name, "-", 2)[0]+`"`) {
		return
	}
	store, err := h.Gateway.TenantStorage(ctx, reg.TenantID)
	if err != nil {
		h.storageFailed(c, "metadata", name, err)
		return
	}
	rc, err := store.Get(ctx, rpmpackage.MetadataKey(reg.ID, name))
	if errors.Is(err, storage.ErrNotFound) {
		c.String(http.StatusNotFound, "no such metadata file")
		return
	}
	if err != nil {
		h.storageFailed(c, "metadata", name, err)
		return
	}
	defer func() { _ = rc.Close() }()
	c.Header("Cache-Control", "private, max-age=31536000, immutable")
	c.Header("Content-Type", "application/gzip")
	c.Header("Accept-Ranges", "bytes")
	if c.Request.Method == http.MethodHead || c.GetHeader("Range") != "" {
		serveSpooled(c, rc, -1, time.Time{})
		return
	}
	c.Status(http.StatusOK)
	if _, err := io.Copy(c.Writer, rc); err != nil {
		slog.WarnContext(ctx, "rpm metadata copy interrupted", "file", name, "err", err)
	}
}

func (h *Handler) storageFailed(c *gin.Context, what, name string, err error) {
	if api.IsBucketNotConfigured(err) {
		c.String(api.BucketNotConfiguredStatus, api.BucketNotConfiguredMessage)
		return
	}
	slog.WarnContext(c.Request.Context(), "rpm hosted storage read failed", "what", what, "file", name, "err", err)
	c.String(http.StatusBadGateway, "storage unavailable")
}

// packageArtifact is the gateway artifact of a package file: its key is
// derived from the content digest, under the registry's storage prefix.
func packageArtifact(reg registries.Registry, p rpmpackage.Package) registry.Artifact {
	return registry.Artifact{
		Ecosystem:  rpmPublishedEcosystem,
		Name:       p.Name,
		Version:    p.Version + "-" + p.Release + "." + p.Arch,
		Path:       "rpm",
		StorageKey: rpmpackage.BlobKey(reg.ID, p.ContentDigest),
	}
}

func (h *Handler) servePackage(c *gin.Context, reg registries.Registry, filename string) {
	name, version, release, arch, ok := parsePackageFilename(filename)
	if !ok {
		c.String(http.StatusNotFound, "unknown rpm package")
		return
	}
	ctx := c.Request.Context()
	pkg, err := h.Store.GetReady(ctx, reg.TenantID, reg.ID, name, version, release, arch)
	if errors.Is(err, rpmpackage.ErrNotFound) {
		c.String(http.StatusNotFound, "unknown rpm package")
		return
	}
	if err != nil {
		lookupFailed(c, "package "+filename, err)
		return
	}

	// The digest of the bytes is a strong validator: HEAD and conditional
	// requests are answered from the row without reading the object.
	if api.WriteNotModified(c, `"`+pkg.ContentDigest+`"`, pkg.CreatedAt) {
		return
	}
	c.Header("Content-Type", "application/x-rpm")
	c.Header("Accept-Ranges", "bytes")
	c.Header("Cache-Control", "private")
	art := packageArtifact(reg, pkg)
	if c.Request.Method == http.MethodHead {
		present, err := h.Gateway.ExistsDirect(ctx, api.PrincipalFrom(c), art)
		if err == nil && !present {
			err = storage.ErrNotFound
		}
		if err != nil {
			h.packageUnavailable(c, filename, err)
			return
		}
		c.Header("Content-Length", strconv.FormatInt(pkg.SizeBytes, 10))
		c.Status(http.StatusOK)
		c.Writer.WriteHeaderNow()
		return
	}

	rc, err := h.Gateway.GetDirect(ctx, api.PrincipalFrom(c), art)
	if err != nil {
		h.packageUnavailable(c, filename, err)
		return
	}
	defer func() { _ = rc.Close() }()

	var n int64
	if c.GetHeader("Range") != "" || c.GetHeader("If-Range") != "" {
		// The storage layer streams whole objects, so a range is cut from a
		// temporary copy.
		if n = serveSpooled(c, rc, pkg.SizeBytes, pkg.CreatedAt); n < 0 {
			return
		}
	} else {
		c.Header("Content-Length", strconv.FormatInt(pkg.SizeBytes, 10))
		var copyErr error
		n, copyErr = io.Copy(c.Writer, rc)
		if copyErr != nil {
			slog.WarnContext(ctx, "rpm hosted package copy interrupted", "package", filename, "err", copyErr)
		}
	}
	if err := h.Usage.RecordRequest(ctx, reg.TenantID, rpmPublishedEcosystem, n, true); err != nil {
		slog.WarnContext(ctx, "usage record failed", "err", err)
	}
}

// packageUnavailable answers a failed read of a ready package's object: a
// tenant without a bucket gets its own error, and a missing object is damage
// (a 502), never a 404 that looks like a removal.
func (h *Handler) packageUnavailable(c *gin.Context, filename string, err error) {
	c.Writer.Header().Del("ETag")
	c.Writer.Header().Del("Last-Modified")
	switch {
	case api.IsBucketNotConfigured(err):
		c.String(api.BucketNotConfiguredStatus, api.BucketNotConfiguredMessage)
	case errors.Is(err, storage.ErrNotFound):
		slog.ErrorContext(c.Request.Context(), "rpm hosted package missing for a ready row", "package", filename)
		c.String(http.StatusBadGateway, "package file unavailable")
	default:
		slog.WarnContext(c.Request.Context(), "rpm hosted package read failed", "package", filename, "err", err)
		c.String(http.StatusBadGateway, "package file unavailable")
	}
}

// parsePackageFilename splits name-version-release.arch.rpm. RPM packaging
// policy forbids "-" in the version and release, so only the name may contain
// one and splitting from the right on "-" twice is unambiguous.
func parsePackageFilename(filename string) (name, version, release, arch string, ok bool) {
	nvra, ok := strings.CutSuffix(filename, ".rpm")
	if !ok {
		return "", "", "", "", false
	}
	dot := strings.LastIndex(nvra, ".")
	if dot <= 0 {
		return "", "", "", "", false
	}
	arch, nvr := nvra[dot+1:], nvra[:dot]

	dash := strings.LastIndex(nvr, "-")
	if dash <= 0 {
		return "", "", "", "", false
	}
	release, nv := nvr[dash+1:], nvr[:dash]

	dash = strings.LastIndex(nv, "-")
	if dash <= 0 {
		return "", "", "", "", false
	}
	name, version = nv[:dash], nv[dash+1:]
	if name == "" || version == "" || release == "" || arch == "" {
		return "", "", "", "", false
	}
	return name, version, release, arch, true
}
