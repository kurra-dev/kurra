// Package nugethosted serves the NuGet registries of kind hosted: kurra is
// the origin for the packages pushed to them, and a miss is a 404, never a
// fetch from nuget.org. Handler satisfies api.NuGetHosted. See
// docs/nuget/README.md.
//
// A hosted registry serves the v3 protocol: a service index, the flat
// container (version lists, .nupkg and .nuspec files), registration, search
// and autocomplete, and `nuget push`.
package nugethosted

import (
	"errors"
	"io"
	"log/slog"
	"net/http"
	"sort"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/config"
	"github.com/kurra-dev/kurra/internal/entitlement"
	"github.com/kurra-dev/kurra/internal/nugetpackage"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/usage"
)

// nugetPublishedEcosystem is the ecosystem name pushed packages carry in the
// catalog and usage records, distinct from the mirror's "nuget".
const nugetPublishedEcosystem = "nuget-published"

// Handler serves hosted NuGet registries from a Store, a Gateway (for .nupkg
// storage) and Usage (for metering).
type Handler struct {
	Store   nugetpackage.Store
	Gateway *cache.Gateway
	Usage   usage.Store
	// Entitlement gates pushes behind entitlement.FeatureHostedRegistry.
	// Reads, unlist and relist are never gated, so a lapsed organization
	// keeps serving and can still take a version out of search. Required: a
	// nil Entitlement is a caller bug, not "unlicensed."
	Entitlement entitlement.Checker
	// MaxPushBytes caps a pushed .nupkg; 0 means
	// config.DefaultNuGetMaxPushBytes.
	MaxPushBytes int64
}

func (e *Handler) maxPushBytes() int64 {
	if e.MaxPushBytes > 0 {
		return e.MaxPushBytes
	}
	return config.DefaultNuGetMaxPushBytes
}

var _ api.NuGetHosted = (*Handler)(nil)

// requireHostedLicensed answers 403 (a plain-text body, which is what the
// nuget client prints) when the organization lacks the hosted-registry
// entitlement. Called only for pushes: reads, unlist and relist stay
// available after a license lapses.
func (e *Handler) requireHostedLicensed(c *gin.Context) bool {
	orgID := api.PrincipalFrom(c).OrganizationID
	licensed, err := e.Entitlement.HasFeature(c.Request.Context(), orgID, entitlement.FeatureHostedRegistry)
	if err != nil {
		c.String(http.StatusInternalServerError, "entitlement lookup failed")
		return false
	}
	if !licensed {
		c.String(http.StatusForbidden, "hosted NuGet publishing is not licensed for this organization")
		return false
	}
	return true
}

// lookupFailed answers a store error with a 502 and never falls back to a
// mirror.
func lookupFailed(c *gin.Context, what string, err error) {
	slog.WarnContext(c.Request.Context(), "nuget hosted lookup failed", "what", what, "err", err)
	c.String(http.StatusBadGateway, "lookup failed")
}

// packageArtifact is the gateway artifact for a pushed .nupkg: its key is
// derived from the content digest, under the registry's storage prefix.
func packageArtifact(reg registries.Registry, idKey string, v nugetpackage.Version) registry.Artifact {
	return registry.Artifact{
		Ecosystem:  nugetPublishedEcosystem,
		Name:       idKey,
		Version:    v.VersionKey,
		Path:       v.Filename(idKey),
		StorageKey: nugetpackage.BlobKey(reg.ID, v.ContentDigest),
	}
}

// sortedVersions orders versions by NuGet precedence, oldest first.
func sortedVersions(versions []nugetpackage.Version) []nugetpackage.Version {
	out := append([]nugetpackage.Version(nil), versions...)
	sort.SliceStable(out, func(i, j int) bool { return nugetpackage.CompareKeys(out[i].VersionKey, out[j].VersionKey) < 0 })
	return out
}

// resource is one entry of the service index.
type resource struct {
	ID      string `json:"@id"`
	Type    string `json:"@type"`
	Comment string `json:"comment,omitempty"`
}

// ServeServiceIndex serves the v3 service index of the hosted registry reg,
// whose clients reach it at publicURL. Every resource is a URL under the
// registry's own prefix. RepositorySignatures is not advertised: it would
// make .NET require every package to be repository-signed (NU3004), which
// kurra does not do.
func (e *Handler) ServeServiceIndex(c *gin.Context, _ registries.Registry, publicURL string) {
	repeat := func(base string, types ...string) []resource {
		out := make([]resource, len(types))
		for i, t := range types {
			out[i] = resource{ID: base, Type: t}
		}
		return out
	}
	var resources []resource
	add := func(rs []resource) { resources = append(resources, rs...) }
	add(repeat(publicURL+"/v3/push", "PackagePublish/2.0.0"))
	add(repeat(publicURL+"/v3-flatcontainer/", "PackageBaseAddress/3.0.0"))
	add(repeat(publicURL+"/v3/registration/", "RegistrationsBaseUrl", "RegistrationsBaseUrl/3.0.0-beta", "RegistrationsBaseUrl/3.0.0-rc"))
	add(repeat(publicURL+"/v3/registration-semver2/", "RegistrationsBaseUrl/3.6.0"))
	add(repeat(publicURL+"/v3/search", "SearchQueryService", "SearchQueryService/3.0.0-beta", "SearchQueryService/3.0.0-rc", "SearchQueryService/3.5.0"))
	add(repeat(publicURL+"/v3/autocomplete", "SearchAutocompleteService", "SearchAutocompleteService/3.0.0-beta", "SearchAutocompleteService/3.0.0-rc", "SearchAutocompleteService/3.5.0"))
	c.JSON(http.StatusOK, gin.H{"version": "3.0.0", "resources": resources})
}

// ServeVersions serves id's flat-container version list from the hosted
// registry reg: every ready version, listed or not, as canonical lowercase
// versions in NuGet order. A package with no ready version is a 404; it never
// reaches an upstream.
func (e *Handler) ServeVersions(c *gin.Context, reg registries.Registry, id string) {
	_, versions, err := e.Store.ListVersions(c.Request.Context(), reg.TenantID, reg.ID, id)
	switch {
	case errors.Is(err, nugetpackage.ErrNotFound):
		c.String(http.StatusNotFound, "package not found")
		return
	case err != nil:
		lookupFailed(c, "versions "+id, err)
		return
	}
	keys := make([]string, 0, len(versions))
	for _, v := range sortedVersions(versions) {
		keys = append(keys, v.VersionKey)
	}
	c.JSON(http.StatusOK, gin.H{"versions": keys})
}

// ServePackageFile serves id/version/filename from the hosted registry reg:
// the .nupkg itself, or its .nuspec as the XML the package was pushed with.
// The version may be spelled any way NuGet reads as that version; the file
// name must restate it. Anything the registry does not have is a 404 and
// never reaches an upstream; a storage failure is a 502, not a 404 that looks
// like a removal (so is a ready version whose object is missing, which is
// damage and not an absent package).
func (e *Handler) ServePackageFile(c *gin.Context, reg registries.Registry, id, version, filename string) {
	ctx := c.Request.Context()
	pkg, v, err := e.Store.GetVersion(ctx, reg.TenantID, reg.ID, id, version)
	switch {
	case errors.Is(err, nugetpackage.ErrNotFound):
		c.String(http.StatusNotFound, "package not found")
		return
	case err != nil:
		lookupFailed(c, "download "+id+" "+version, err)
		return
	}
	switch {
	case strings.EqualFold(filename, pkg.Key+".nuspec"):
		c.Header("Content-Type", "text/xml")
		c.Header("Content-Length", strconv.Itoa(len(v.NuspecXML)))
		if c.Request.Method == http.MethodHead {
			c.Status(http.StatusOK)
			c.Writer.WriteHeaderNow()
			return
		}
		c.String(http.StatusOK, "%s", v.NuspecXML)
	case strings.EqualFold(filename, pkg.Key+"."+version+".nupkg"):
		e.servePackage(c, reg, pkg, v)
	default:
		c.String(http.StatusNotFound, "file not found")
	}
}

func (e *Handler) servePackage(c *gin.Context, reg registries.Registry, pkg nugetpackage.Package, v nugetpackage.Version) {
	ctx := c.Request.Context()
	if c.Request.Method == http.MethodHead {
		c.Header("Content-Type", "application/octet-stream")
		c.Header("Content-Length", strconv.FormatInt(v.SizeBytes, 10))
		c.Status(http.StatusOK)
		c.Writer.WriteHeaderNow()
		return
	}
	rc, err := e.Gateway.GetDirect(ctx, api.PrincipalFrom(c), packageArtifact(reg, pkg.Key, v))
	switch {
	case api.IsBucketNotConfigured(err):
		c.String(api.BucketNotConfiguredStatus, api.BucketNotConfiguredMessage)
		return
	case err != nil:
		slog.WarnContext(ctx, "nuget hosted package read failed", "id", pkg.Key, "version", v.VersionKey, "err", err)
		c.String(http.StatusBadGateway, "package storage unavailable")
		return
	}
	defer func() { _ = rc.Close() }()

	c.Header("Content-Type", "application/octet-stream")
	c.Header("Content-Length", strconv.FormatInt(v.SizeBytes, 10))
	n, copyErr := io.Copy(c.Writer, rc)
	if copyErr != nil {
		slog.WarnContext(ctx, "nuget pushed package copy interrupted", "id", pkg.Key, "version", v.VersionKey, "err", copyErr)
	}
	if err := e.Usage.RecordRequest(ctx, reg.TenantID, nugetPublishedEcosystem, n, true); err != nil {
		slog.WarnContext(ctx, "usage record failed", "err", err)
	}
}
