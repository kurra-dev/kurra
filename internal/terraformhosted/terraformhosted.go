// Package terraformhosted serves the Terraform registries of kind hosted:
// kurra is the origin for the modules and providers published to them, and a
// miss is a 404, never a fetch from registry.terraform.io. Handler satisfies
// api.TerraformHosted. The module and provider registry protocols are
// read-only by spec, so the write side (RegisterRoutes) is a pair of
// /api/v1 admin endpoints, not an ecosystem route. See docs/terraform/README.md.
//
// Hosted registries are addressed by hostname; the host listener
// (internal/registries/hostlistener) resolves the Host to the registry and
// api.NewTerraformHostHandler calls into Handler.
package terraformhosted

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strconv"
	"time"

	"github.com/Masterminds/semver/v3"
	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/config"
	"github.com/kurra-dev/kurra/internal/entitlement"
	"github.com/kurra-dev/kurra/internal/hosted"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/registry"
	tfregistry "github.com/kurra-dev/kurra/internal/registry/terraform"
	"github.com/kurra-dev/kurra/internal/reservations"
	"github.com/kurra-dev/kurra/internal/signingkeys"
	"github.com/kurra-dev/kurra/internal/storage"
	"github.com/kurra-dev/kurra/internal/terraformpackage"
	"github.com/kurra-dev/kurra/internal/usage"
)

// The ecosystem names uploaded modules and providers carry in the catalog and
// usage records, distinct from the mirror's "terraform".
const (
	moduleEcosystem   = "terraform-modules-published"
	providerEcosystem = "terraform-providers-published"
)

// Handler serves hosted Terraform registries from a Store, a ProviderStore,
// the registry's registered signing keys, a Gateway (for blob storage) and
// Usage (for metering).
type Handler struct {
	Store     terraformpackage.Store
	Providers terraformpackage.ProviderStore
	// SigningKeys holds the public keys provider uploads are verified against
	// and that download metadata serves to clients.
	SigningKeys signingkeys.Store
	Gateway     *cache.Gateway
	// Usage meters downloads when Governance is nil.
	Usage usage.Store
	// Governance audits every write, including refused attempts, and meters
	// downloads. Nil skips auditing.
	Governance hosted.Governance
	// Entitlement gates the upload routes behind
	// entitlement.FeatureHostedRegistry. Reads never check it, so a lapsed
	// organization keeps serving what it published. Required: a nil
	// Entitlement is a caller bug, not "unlicensed."
	Entitlement entitlement.Checker
	// Reservations holds each registry's reserved namespaces, which strict
	// mode checks an upload against. Required: uploading is refused without
	// it, because a missing store must not read as "nothing is reserved".
	Reservations reservations.Store
	// EverHosted records every module and provider uploaded (the
	// reservations.Denier also drops its cached decisions). The record does
	// not feed the mirror deny list of this ecosystem. nil skips recording.
	EverHosted EverHostedRecorder
	// MaxUploadBytes caps a module archive; 0 means
	// config.DefaultTerraformModuleMaxUploadBytes.
	MaxUploadBytes int64
	// MaxProviderPackageBytes caps one platform zip of a provider; 0 means
	// config.DefaultTerraformProviderMaxUploadBytes.
	MaxProviderPackageBytes int64
}

var _ api.TerraformHosted = (*Handler)(nil)

func (e *Handler) maxModuleBytes() int64 {
	if e.MaxUploadBytes > 0 {
		return e.MaxUploadBytes
	}
	return config.DefaultTerraformModuleMaxUploadBytes
}

func (e *Handler) maxProviderPackageBytes() int64 {
	if e.MaxProviderPackageBytes > 0 {
		return e.MaxProviderPackageBytes
	}
	return config.DefaultTerraformProviderMaxUploadBytes
}

// notFound answers a miss in the shape the Terraform registry protocols use.
func notFound(c *gin.Context, what string) {
	c.AbortWithStatusJSON(http.StatusNotFound, gin.H{"errors": []string{what + " not found"}})
}

// lookupFailed answers a store error with a 503: it is not a miss, and a
// client must not read it as one.
func lookupFailed(c *gin.Context, what string, err error) {
	slog.WarnContext(c.Request.Context(), "terraform hosted lookup failed", "what", what, "err", err)
	c.AbortWithStatusJSON(http.StatusServiceUnavailable, gin.H{"errors": []string{"the registry is temporarily unavailable"}})
}

// sortVersions sorts versions oldest to newest by semantic version
// precedence, keeping the published order of versions that tie.
func sortVersions[T any](items []T, version func(T) string) {
	sort.SliceStable(items, func(i, j int) bool {
		a, errA := semver.NewVersion(version(items[i]))
		b, errB := semver.NewVersion(version(items[j]))
		if errA != nil || errB != nil {
			return false
		}
		return a.LessThan(b)
	})
}

// ModuleVersions serves the module's version list. A module with no ready
// version is a 404 and never reaches an upstream.
func (e *Handler) ModuleVersions(c *gin.Context, reg registries.Registry, namespace, name, system string) {
	_, versions, err := e.Store.ListVersions(c.Request.Context(), reg.TenantID, reg.ID, namespace, name, system)
	switch {
	case errors.Is(err, terraformpackage.ErrNotFound):
		notFound(c, "module")
		return
	case err != nil:
		lookupFailed(c, "module versions "+terraformpackage.ModuleName(namespace, name, system), err)
		return
	}
	sortVersions(versions, func(v terraformpackage.Version) string { return v.Version })
	entries := make([]gin.H, len(versions))
	for i, v := range versions {
		entries[i] = gin.H{"version": v.Version}
	}
	serveJSON(c, gin.H{"modules": []gin.H{{
		"source":   terraformpackage.ModuleName(namespace, name, system),
		"versions": entries,
	}}})
}

// cacheControl is what a version list answers: a client may keep a copy but
// must revalidate it, which a matching ETag makes a 304.
const cacheControl = "private, no-cache"

// bytesETag is a strong entity tag for a body: equal tags mean equal bytes.
func bytesETag(body []byte) string {
	sum := sha256.Sum256(body)
	return `"` + hex.EncodeToString(sum[:16]) + `"`
}

// serveJSON writes v as a JSON document with a strong ETag of its bytes,
// answering HEAD and conditional requests. The registry protocols define no
// validators, but clients and proxies that send them get a 304. Without a
// Last-Modified, the tag alone decides: a version list changes when a version
// is published or removed, which no single timestamp tracks.
func serveJSON(c *gin.Context, v any) {
	body, err := json.Marshal(v)
	if err != nil {
		slog.WarnContext(c.Request.Context(), "terraform hosted document encode failed", "err", err)
		c.AbortWithStatusJSON(http.StatusInternalServerError, gin.H{"errors": []string{"the document could not be encoded"}})
		return
	}
	c.Header("Cache-Control", cacheControl)
	api.ServeBuffered(c, "application/json", bytesETag(body), time.Time{}, body)
}

// ModuleDownload answers the module download request with 204 and the
// archive's location in X-Terraform-Get. The location is root-relative, so it
// is resolved against the host the client asked and never depends on the Host
// header kurra saw. ?archive=tar.gz tells go-getter the type of a URL that has
// no file extension (without it neither Terraform nor OpenTofu can install the
// module), and checksum= makes both clients verify the archive against the
// digest recorded at upload.
func (e *Handler) ModuleDownload(c *gin.Context, reg registries.Registry, namespace, name, system, version string) {
	key, err := terraformpackage.VersionKey(version)
	if err != nil {
		notFound(c, "module version")
		return
	}
	v, err := e.Store.GetVersion(c.Request.Context(), reg.TenantID, reg.ID, namespace, name, system, key)
	switch {
	case errors.Is(err, terraformpackage.ErrNotFound):
		notFound(c, "module version")
		return
	case err != nil:
		lookupFailed(c, "module version "+terraformpackage.ModuleName(namespace, name, system)+"@"+version, err)
		return
	}
	tok := tfregistry.EncodeHostedToken(tfregistry.HostedToken{
		Kind: tfregistry.HostedModule, RegistryID: reg.ID,
		Namespace: namespace, Name: name, System: system, VersionKey: key,
	}, reg.TenantID)
	// The location carries a token that expires, so a copy must not be kept.
	c.Header("Cache-Control", "no-store")
	c.Header("X-Terraform-Get", fmt.Sprintf("/terraform/modules/v1/archive/%s/%s/%s/%s/%s?archive=tar.gz&checksum=sha256:%s",
		namespace, name, system, url.PathEscape(v.Version), tok, v.ContentDigest))
	c.AbortWithStatus(http.StatusNoContent)
}

// moduleArtifact is the gateway artifact for an uploaded module archive: its
// key is derived from the content digest, under the registry's storage prefix.
func moduleArtifact(reg registries.Registry, namespace, name, system, version, digest string) registry.Artifact {
	return registry.Artifact{
		Ecosystem:  moduleEcosystem,
		Name:       terraformpackage.ModuleName(namespace, name, system),
		Version:    version,
		Path:       "archive.tar.gz",
		StorageKey: terraformpackage.BlobKey(reg.ID, digest),
	}
}

// ModuleArchive serves the archive tok names.
func (e *Handler) ModuleArchive(c *gin.Context, reg registries.Registry, tok tfregistry.HostedToken) {
	ctx := c.Request.Context()
	v, err := e.Store.GetVersion(ctx, reg.TenantID, reg.ID, tok.Namespace, tok.Name, tok.System, tok.VersionKey)
	switch {
	case errors.Is(err, terraformpackage.ErrNotFound):
		notFound(c, "module version")
		return
	case err != nil:
		lookupFailed(c, "module archive "+terraformpackage.ModuleName(tok.Namespace, tok.Name, tok.System), err)
		return
	}
	e.serveBlob(c, reg, blob{
		art: moduleArtifact(reg, tok.Namespace, tok.Name, tok.System, v.Version, v.ContentDigest), ecosystem: moduleEcosystem,
		contentType: "application/gzip", digest: v.ContentDigest, size: v.SizeBytes, publishedAt: v.PublishedAt,
		name: terraformpackage.ModuleName(tok.Namespace, tok.Name, tok.System), version: v.Version,
	})
}

// blob is a stored object a download route serves.
type blob struct {
	art                 registry.Artifact
	ecosystem           string
	contentType, digest string
	size                int64
	publishedAt         time.Time
	// name and version are what the read is metered and audited under.
	name, version string
}

// errMissingObject is the failure of a HEAD that found no object for a ready
// version.
var errMissingObject = errors.New("terraformhosted: object missing")

// serveBlob serves an object the registry holds. Responses carry a strong
// ETag (the object's sha256, which never changes for a version),
// Last-Modified, Accept-Ranges and Content-Length. HEAD and conditional
// requests are answered from the version row, HEAD after checking the object
// is in storage. A Range request is answered from a temporary copy, because
// the storage layer streams whole objects only; a plain GET streams straight
// through. A ready row whose object is missing is damage, not an absent item:
// it is a 502, because a 404 would read as "this release does not exist".
func (e *Handler) serveBlob(c *gin.Context, reg registries.Registry, b blob) {
	ctx := c.Request.Context()
	principal := auth.Principal{TenantID: reg.TenantID}

	if api.WriteNotModified(c, `"`+b.digest+`"`, b.publishedAt) {
		return
	}
	c.Header("Content-Type", b.contentType)
	c.Header("Accept-Ranges", "bytes")
	c.Header("Cache-Control", "private")

	if c.Request.Method == http.MethodHead {
		present, err := e.Gateway.ExistsDirect(ctx, principal, b.art)
		if err == nil && !present {
			err = errMissingObject
		}
		if err != nil {
			e.storageFailed(c, b, err)
			return
		}
		c.Header("Content-Length", strconv.FormatInt(b.size, 10))
		c.Status(http.StatusOK)
		c.Writer.WriteHeaderNow()
		return
	}

	rc, err := e.Gateway.GetDirect(ctx, principal, b.art)
	if err != nil {
		e.storageFailed(c, b, err)
		return
	}
	defer func() { _ = rc.Close() }()

	if c.GetHeader("Range") != "" {
		e.serveRange(c, reg, b, rc)
		return
	}
	c.Header("Content-Length", strconv.FormatInt(b.size, 10))
	n, copyErr := io.Copy(c.Writer, rc)
	if copyErr != nil {
		slog.WarnContext(ctx, "terraform hosted download interrupted", "name", b.name, "version", b.version, "err", copyErr)
	}
	e.meterRead(c, reg, b.ecosystem, b.name, b.version, n)
}

// storageFailed answers a failed read of an object: a tenant without a bucket
// gets its own error and anything else, a missing object included, a 502.
func (e *Handler) storageFailed(c *gin.Context, b blob, err error) {
	dropValidators(c)
	c.Writer.Header().Del("Accept-Ranges")
	c.Writer.Header().Del("Content-Type")
	if api.IsBucketNotConfigured(err) {
		c.AbortWithStatusJSON(api.BucketNotConfiguredStatus, gin.H{"errors": []string{api.BucketNotConfiguredMessage}})
		return
	}
	if errors.Is(err, storage.ErrNotFound) || errors.Is(err, errMissingObject) {
		slog.ErrorContext(c.Request.Context(), "terraform hosted object missing for a ready version", "name", b.name, "version", b.version)
	} else {
		slog.WarnContext(c.Request.Context(), "terraform hosted object read failed", "name", b.name, "version", b.version, "err", err)
	}
	c.AbortWithStatusJSON(http.StatusBadGateway, gin.H{"errors": []string{"the file is temporarily unavailable"}})
}

// dropValidators removes the validators set before a 502 that followed them.
func dropValidators(c *gin.Context) {
	c.Writer.Header().Del("ETag")
	c.Writer.Header().Del("Last-Modified")
}

// serveRange answers a Range or If-Range request: the object is copied to a
// temporary file, which http.ServeContent can seek, and the ranges are served
// from it.
func (e *Handler) serveRange(c *gin.Context, reg registries.Registry, b blob, rc io.Reader) {
	tmp, err := os.CreateTemp("", "kurra-terraform-range-*")
	if err != nil {
		e.storageFailed(c, b, err)
		return
	}
	defer func() {
		_ = tmp.Close()
		_ = os.Remove(tmp.Name())
	}()
	n, err := io.Copy(tmp, io.LimitReader(rc, b.size+1))
	if err != nil || n != b.size {
		e.storageFailed(c, b, fmt.Errorf("range spool: copied %d of %d bytes: %v", n, b.size, err))
		return
	}
	http.ServeContent(c.Writer, c.Request, "", b.publishedAt, tmp)
	e.meterRead(c, reg, b.ecosystem, b.name, b.version, int64(max(c.Writer.Size(), 0)))
}

// serveSmall serves a small stored file (SHA256SUMS or its signature) through
// the buffered path: validators, HEAD, conditional requests and ranges all
// follow from the bytes. The file is read from storage in full, bounded by
// limit.
func (e *Handler) serveSmall(c *gin.Context, reg registries.Registry, b blob, limit int64) {
	if api.WriteNotModified(c, `"`+b.digest+`"`, b.publishedAt) {
		return
	}
	rc, err := e.Gateway.GetDirect(c.Request.Context(), auth.Principal{TenantID: reg.TenantID}, b.art)
	if err != nil {
		e.storageFailed(c, b, err)
		return
	}
	defer func() { _ = rc.Close() }()
	body, err := registry.ReadAllBounded(rc, -1, limit)
	if err != nil {
		e.storageFailed(c, b, err)
		return
	}
	c.Header("Cache-Control", "private")
	api.ServeBuffered(c, b.contentType, `"`+b.digest+`"`, b.publishedAt, body)
	if c.Writer.Status() == http.StatusOK || c.Writer.Status() == http.StatusPartialContent {
		e.meterRead(c, reg, b.ecosystem, b.name, b.version, int64(max(c.Writer.Size(), 0)))
	}
}
