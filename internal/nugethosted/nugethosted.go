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
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/config"
	"github.com/kurra-dev/kurra/internal/entitlement"
	"github.com/kurra-dev/kurra/internal/hosted"
	"github.com/kurra-dev/kurra/internal/nugetpackage"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/reservations"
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
	// Usage meters package downloads when Governance is nil.
	Usage usage.Store
	// Governance audits every write, including refused attempts, and meters
	// downloads. Nil skips auditing.
	Governance hosted.Governance
	// Entitlement gates pushes behind entitlement.FeatureHostedRegistry.
	// Reads, unlist, relist and deprecation are never gated, so a lapsed
	// organization keeps serving and can still take a version out of search.
	// Required: a nil Entitlement is a caller bug, not "unlicensed."
	Entitlement entitlement.Checker
	// Reservations holds each registry's reserved id prefixes, which strict
	// mode checks a push against. Required: pushing is refused without it,
	// because a missing store must not read as "nothing is reserved".
	Reservations reservations.Store
	// EverHosted records every id pushed, which feeds the tenant's mirror
	// deny list (the reservations.Denier also drops its cached decisions).
	// nil skips recording.
	EverHosted EverHostedRecorder
	// Guardrail refuses pushing an id a mirror of the tenant already serves.
	// nil skips it.
	Guardrail *reservations.Guardrail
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

// lookupFailed answers a store error with a 502 and never falls back to a
// mirror.
func lookupFailed(c *gin.Context, what string, err error) {
	slog.WarnContext(c.Request.Context(), "nuget hosted lookup failed", "what", what, "err", err)
	c.String(http.StatusBadGateway, "lookup failed")
}

func principalActor(p auth.Principal) string {
	if p.UserID != "" {
		return p.UserID
	}
	if p.TokenID != "" {
		return "token:" + p.TokenID
	}
	return ""
}

// auditText bounds text the client supplied before it reaches the audit line.
func auditText(s string) string {
	const limit = 256
	if len(s) > limit {
		return s[:limit]
	}
	return s
}

// report records ev through the governance seam. An audit failure is logged:
// it cannot undo the write that already happened.
func (e *Handler) report(ctx context.Context, reg registries.Registry, p auth.Principal, ev hosted.Event) {
	if e.Governance == nil {
		return
	}
	ev.Registry = reg
	ev.Actor = principalActor(p)
	ev.OrganizationID = p.OrganizationID
	ev.Name = auditText(ev.Name)
	ev.Version = auditText(ev.Version)
	if err := e.Governance.Report(context.WithoutCancel(ctx), ev); err != nil {
		slog.WarnContext(ctx, "nuget hosted audit record failed", "kind", string(ev.Kind), "name", ev.Name, "err", err)
	}
}

// meterRead meters a download through the governance seam, or the usage
// recorder when there is none. A request that served no bytes (HEAD, 304) is
// not a download.
func (e *Handler) meterRead(c *gin.Context, reg registries.Registry, name, version string, bytes int64) {
	if bytes <= 0 {
		return
	}
	ctx := c.Request.Context()
	if e.Governance != nil {
		e.report(ctx, reg, api.PrincipalFrom(c), hosted.Event{Kind: hosted.EventRead, Name: name, Version: version, Bytes: bytes})
		return
	}
	if e.Usage == nil {
		return
	}
	if err := e.Usage.RecordRequest(ctx, reg.TenantID, nugetPublishedEcosystem, bytes, true); err != nil {
		slog.WarnContext(ctx, "usage record failed", "err", err)
	}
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

// cacheControl is what every document answers: a client may keep a copy but
// must revalidate it, which a matching ETag makes a 304.
const cacheControl = "private, no-cache"

// bytesETag is a strong entity tag for a body: equal tags mean equal bytes.
func bytesETag(body []byte) string {
	sum := sha256.Sum256(body)
	return `"` + hex.EncodeToString(sum[:16]) + `"`
}

// packageETag is the entity tag of a document built from a package's rows. The
// package's revision counts every change to them, so the tag follows from the
// package row alone. variant tells apart the documents built from one package
// (the version list, each registration hive and the URLs they carry). It is
// strong: equal tags mean equal bytes.
func packageETag(pkg nugetpackage.Package, variant string) string {
	sum := sha256.Sum256([]byte(pkg.ID + "/" + strconv.FormatInt(pkg.Revision, 10) + "/" + variant))
	return `"` + hex.EncodeToString(sum[:16]) + `"`
}

// notModified answers a conditional request for a document of pkg with a 304
// when its validators still match, after one indexed read of the package row.
// It sets the validators and Cache-Control either way. done reports that the
// response is written: a 304, or the 404 or 502 of a package that cannot be
// read.
func (e *Handler) notModified(c *gin.Context, reg registries.Registry, id, variant string) (pkg nugetpackage.Package, etag string, done bool) {
	pkg, err := e.Store.GetPackage(c.Request.Context(), reg.TenantID, reg.ID, id)
	switch {
	case errors.Is(err, nugetpackage.ErrNotFound):
		c.String(http.StatusNotFound, "package not found")
		return pkg, "", true
	case err != nil:
		lookupFailed(c, "package "+id, err)
		return pkg, "", true
	}
	etag = packageETag(pkg, variant)
	c.Header("Cache-Control", cacheControl)
	return pkg, etag, api.WriteNotModified(c, etag, pkg.UpdatedAt)
}

// dropValidators removes the validators set before a 404 or 502 that
// followed them.
func dropValidators(c *gin.Context) {
	c.Writer.Header().Del("ETag")
	c.Writer.Header().Del("Last-Modified")
}

// serveJSON writes v as a JSON document with the validators, answering HEAD.
func serveJSON(c *gin.Context, v any, etag string, lastModified time.Time) {
	body, err := json.Marshal(v)
	if err != nil {
		dropValidators(c)
		slog.WarnContext(c.Request.Context(), "nuget hosted document encode failed", "err", err)
		c.String(http.StatusInternalServerError, "document could not be encoded")
		return
	}
	if etag == "" {
		etag = bytesETag(body)
	}
	c.Header("Cache-Control", cacheControl)
	api.ServeBuffered(c, "application/json", etag, lastModified, body)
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
// kurra does not do. The document's ETag follows from its bytes.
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
	serveJSON(c, gin.H{"version": "3.0.0", "resources": resources}, "", time.Time{})
}

// ServeVersions serves id's flat-container version list from the hosted
// registry reg: every ready version, listed or not, as canonical lowercase
// versions in NuGet order. A package with no ready version is a 404; it never
// reaches an upstream. The list has a strong ETag and Last-Modified from the
// package row, so a conditional request is a 304 after one indexed read.
// https://learn.microsoft.com/nuget/api/package-base-address-resource
func (e *Handler) ServeVersions(c *gin.Context, reg registries.Registry, id string) {
	pkg, etag, done := e.notModified(c, reg, id, "versions")
	if done {
		return
	}
	_, versions, err := e.Store.ListVersions(c.Request.Context(), reg.TenantID, reg.ID, id)
	switch {
	case errors.Is(err, nugetpackage.ErrNotFound):
		dropValidators(c)
		c.String(http.StatusNotFound, "package not found")
		return
	case err != nil:
		dropValidators(c)
		lookupFailed(c, "versions "+id, err)
		return
	}
	keys := make([]string, 0, len(versions))
	for _, v := range sortedVersions(versions) {
		keys = append(keys, v.VersionKey)
	}
	serveJSON(c, gin.H{"versions": keys}, etag, pkg.UpdatedAt)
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
		e.serveNuspec(c, reg, pkg, v)
	case strings.EqualFold(filename, pkg.Key+"."+version+".nupkg"):
		e.servePackage(c, reg, pkg, v)
	default:
		c.String(http.StatusNotFound, "file not found")
	}
}

// serveNuspec serves the XML the package was pushed with. The version never
// changes, so the tag follows from its bytes and Last-Modified is when it
// was published.
func (e *Handler) serveNuspec(c *gin.Context, reg registries.Registry, pkg nugetpackage.Package, v nugetpackage.Version) {
	body := []byte(v.NuspecXML)
	c.Header("Cache-Control", cacheControl)
	// Plain text, never an XML type: uploaded markup must not render as a
	// document on the console's origin. NuGet clients parse the body only.
	c.Header("X-Content-Type-Options", "nosniff")
	api.ServeBuffered(c, "text/plain; charset=utf-8", bytesETag(body), v.PublishedAt, body)
	if c.Writer.Status() == http.StatusOK && c.Request.Method == http.MethodGet {
		e.meterRead(c, reg, pkg.Key, v.VersionKey, int64(len(body)))
	}
}

// servePackage serves the .nupkg. Responses carry Content-Length, a strong
// ETag (the package's sha256, which never changes for a version),
// Last-Modified and Accept-Ranges. HEAD and conditional requests are answered
// from the version row without reading the content. A Range request is
// answered from a temporary copy of the object, because the storage layer
// streams whole objects only; a plain GET streams straight through.
func (e *Handler) servePackage(c *gin.Context, reg registries.Registry, pkg nugetpackage.Package, v nugetpackage.Version) {
	ctx := c.Request.Context()
	principal := api.PrincipalFrom(c)

	if api.WriteNotModified(c, `"`+v.ContentDigest+`"`, v.PublishedAt) {
		return
	}
	c.Header("Content-Type", "application/octet-stream")
	c.Header("X-Content-Type-Options", "nosniff")
	c.Header("Accept-Ranges", "bytes")
	c.Header("Cache-Control", "private")
	art := packageArtifact(reg, pkg.Key, v)

	if c.Request.Method == http.MethodHead {
		present, err := e.Gateway.ExistsDirect(ctx, principal, art)
		if err != nil {
			e.storageFailed(c, pkg.Key, v, err)
			return
		}
		if !present {
			e.storageFailed(c, pkg.Key, v, errMissingObject)
			return
		}
		c.Header("Content-Length", strconv.FormatInt(v.SizeBytes, 10))
		c.Status(http.StatusOK)
		c.Writer.WriteHeaderNow()
		return
	}

	rc, err := e.Gateway.GetDirect(ctx, principal, art)
	if err != nil {
		e.storageFailed(c, pkg.Key, v, err)
		return
	}
	defer func() { _ = rc.Close() }()

	if c.GetHeader("Range") != "" {
		e.serveRange(c, reg, pkg, v, rc)
		return
	}
	c.Header("Content-Length", strconv.FormatInt(v.SizeBytes, 10))
	n, copyErr := io.Copy(c.Writer, rc)
	if copyErr != nil {
		slog.WarnContext(ctx, "nuget pushed package copy interrupted", "id", pkg.Key, "version", v.VersionKey, "err", copyErr)
	}
	e.meterRead(c, reg, pkg.Key, v.VersionKey, n)
}

// errMissingObject is the failure of a HEAD that found no object for a ready
// version.
var errMissingObject = errors.New("nugethosted: object missing")

// storageFailed answers a failed read of a package's object: a tenant without
// a bucket gets its own error and anything else, a missing object included, a
// 502, never a 404 that NuGet would read as "not in this source".
func (e *Handler) storageFailed(c *gin.Context, id string, v nugetpackage.Version, err error) {
	dropValidators(c)
	c.Writer.Header().Del("Accept-Ranges")
	if api.IsBucketNotConfigured(err) {
		c.String(api.BucketNotConfiguredStatus, api.BucketNotConfiguredMessage)
		return
	}
	slog.WarnContext(c.Request.Context(), "nuget hosted package read failed", "id", id, "version", v.VersionKey, "err", err)
	c.String(http.StatusBadGateway, "package storage unavailable")
}

// serveRange answers a Range or If-Range request: the object is copied to a
// temporary file, which http.ServeContent can seek, and the ranges are served
// from it.
func (e *Handler) serveRange(c *gin.Context, reg registries.Registry, pkg nugetpackage.Package, v nugetpackage.Version, rc io.Reader) {
	ctx := c.Request.Context()
	tmp, err := os.CreateTemp("", "kurra-nuget-range-*")
	if err != nil {
		slog.WarnContext(ctx, "nuget hosted range spool failed", "id", pkg.Key, "err", err)
		e.storageFailed(c, pkg.Key, v, err)
		return
	}
	defer func() {
		_ = tmp.Close()
		_ = os.Remove(tmp.Name())
	}()
	n, err := io.Copy(tmp, io.LimitReader(rc, v.SizeBytes+1))
	if err != nil || n != v.SizeBytes {
		e.storageFailed(c, pkg.Key, v, fmt.Errorf("range spool: copied %d of %d bytes: %v", n, v.SizeBytes, err))
		return
	}
	http.ServeContent(c.Writer, c.Request, "", v.PublishedAt, tmp)
	e.meterRead(c, reg, pkg.Key, v.VersionKey, int64(max(c.Writer.Size(), 0)))
}
