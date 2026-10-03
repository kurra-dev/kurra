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
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"sort"
	"strconv"

	"github.com/Masterminds/semver/v3"
	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/config"
	"github.com/kurra-dev/kurra/internal/entitlement"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/registry"
	tfregistry "github.com/kurra-dev/kurra/internal/registry/terraform"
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
	Usage       usage.Store
	// Entitlement gates the upload routes behind
	// entitlement.FeatureHostedRegistry. Reads never check it, so a lapsed
	// organization keeps serving what it published. Required: a nil
	// Entitlement is a caller bug, not "unlicensed."
	Entitlement entitlement.Checker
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
	c.JSON(http.StatusOK, gin.H{"modules": []gin.H{{
		"source":   terraformpackage.ModuleName(namespace, name, system),
		"versions": entries,
	}}})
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
	e.serveBlob(c, reg, moduleArtifact(reg, tok.Namespace, tok.Name, tok.System, v.Version, v.ContentDigest), moduleEcosystem, "application/gzip", v.SizeBytes)
}

// serveBlob streams an artifact the registry holds. A ready row whose object
// is missing is damage, not an absent item: it is a 502, because a 404 would
// read as "this release does not exist".
func (e *Handler) serveBlob(c *gin.Context, reg registries.Registry, art registry.Artifact, ecosystem, contentType string, size int64) {
	ctx := c.Request.Context()
	c.Header("Content-Type", contentType)
	if size >= 0 {
		c.Header("Content-Length", strconv.FormatInt(size, 10))
	}
	if c.Request.Method == http.MethodHead {
		c.Status(http.StatusOK)
		return
	}
	rc, err := e.Gateway.GetDirect(ctx, auth.Principal{TenantID: reg.TenantID}, art)
	switch {
	case api.IsBucketNotConfigured(err):
		c.Writer.Header().Del("Content-Length")
		c.AbortWithStatusJSON(api.BucketNotConfiguredStatus, gin.H{"errors": []string{api.BucketNotConfiguredMessage}})
		return
	case err != nil:
		if errors.Is(err, storage.ErrNotFound) {
			slog.ErrorContext(ctx, "terraform hosted object missing for a ready version", "name", art.Name, "version", art.Version)
		} else {
			slog.WarnContext(ctx, "terraform hosted object read failed", "name", art.Name, "version", art.Version, "err", err)
		}
		c.Writer.Header().Del("Content-Length")
		c.Writer.Header().Del("Content-Type")
		c.AbortWithStatusJSON(http.StatusBadGateway, gin.H{"errors": []string{"the file is temporarily unavailable"}})
		return
	}
	defer func() { _ = rc.Close() }()

	n, copyErr := io.Copy(c.Writer, rc)
	if copyErr != nil {
		slog.WarnContext(ctx, "terraform hosted download interrupted", "name", art.Name, "version", art.Version, "err", copyErr)
	}
	if err := e.Usage.RecordRequest(ctx, reg.TenantID, ecosystem, n, true); err != nil {
		slog.WarnContext(ctx, "usage record failed", "err", err)
	}
}
