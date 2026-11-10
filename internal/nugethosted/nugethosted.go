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
	"log/slog"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/config"
	"github.com/kurra-dev/kurra/internal/hosted"
	"github.com/kurra-dev/kurra/internal/hosteddoc"
	"github.com/kurra-dev/kurra/internal/nugetpackage"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/reservations"
	"github.com/kurra-dev/kurra/internal/usage"
)

// nugetPublishedEcosystem is the ecosystem name pushed packages carry in the
// catalog records, distinct from the mirror's "nuget". Reads are metered under
// the registry's own ecosystem.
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

	// listing holds each package revision's versions for the governance
	// marks of its documents.
	listing api.HostedListingVersions
}

// Governed reports whether the handler was built with a Governance.
func (e *Handler) Governed() bool { return e.Governance != nil }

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
	return p.Actor()
}

// auditText bounds text the client supplied before it reaches an audit record.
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
// recorder when there is none, under the registry's ecosystem. bytes are the
// bytes streamed, or the file's size when the download was redirected to
// storage. A request that served no bytes (HEAD, 304) is not a download.
func (e *Handler) meterRead(c *gin.Context, reg registries.Registry, name, version string, bytes int64, redirected bool) {
	if bytes <= 0 {
		return
	}
	ctx := c.Request.Context()
	if e.Governance != nil {
		e.report(ctx, reg, api.PrincipalFrom(c), hosted.Event{Kind: hosted.EventRead, Name: name, Version: version, Bytes: bytes, Redirected: redirected})
		return
	}
	hosted.MeterRead(ctx, e.Usage, reg, bytes, redirected)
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
func (e *Handler) notModified(c *gin.Context, reg registries.Registry, id, variant string) (pkg nugetpackage.Package, etag string, blocked func(versionKey string) string, done bool) {
	ctx := c.Request.Context()
	pkg, err := e.Store.GetPackage(ctx, reg.TenantID, reg.ID, id)
	switch {
	case errors.Is(err, nugetpackage.ErrNotFound):
		c.String(http.StatusNotFound, "package not found")
		return pkg, "", nil, true
	case err != nil:
		lookupFailed(c, "package "+id, err)
		return pkg, "", nil, true
	}
	// What the governance blocklist blocks is part of every document of the
	// package, so it is part of the validators too. Last-Modified, which a
	// new block does not move, is left out while a blocklist could block
	// anything.
	key := hosteddoc.Key{RegistryID: reg.ID, Variant: "versions\x00" + pkg.ID, Version: strconv.FormatInt(pkg.Revision, 10)}
	blocked, marked, err := e.listing.Marks(ctx, e.Gateway, api.PrincipalFrom(c), registry.Artifact{Ecosystem: string(reg.Ecosystem), Name: pkg.Key}, key,
		func(ctx context.Context) ([]string, error) {
			_, versions, err := e.Store.ListVersions(ctx, reg.TenantID, reg.ID, id)
			keys := make([]string, 0, len(versions))
			for _, v := range versions {
				keys = append(keys, v.VersionKey)
			}
			return keys, err
		})
	switch {
	case errors.Is(err, nugetpackage.ErrNotFound):
		c.String(http.StatusNotFound, "package not found")
		return pkg, "", nil, true
	case err != nil:
		lookupFailed(c, "versions "+id, err)
		return pkg, "", nil, true
	}
	etag = packageETag(pkg, variant)
	if marked != "" {
		etag = strings.TrimSuffix(etag, `"`) + "-" + marked + `"`
	}
	c.Header("Cache-Control", cacheControl)
	return pkg, etag, blocked, api.WriteNotModified(c, etag, e.lastModified(pkg))
}

// lastModified is what the package's documents send as Last-Modified.
func (e *Handler) lastModified(pkg nugetpackage.Package) time.Time {
	if e.Gateway.HasBlocklist() {
		return time.Time{}
	}
	return pkg.UpdatedAt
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
// package row, so a conditional request is a 304 after one indexed read. A
// version the governance blocklist blocks is left out: restore resolves a
// range from this list and does not skip an unlisted version, so leaving it
// out is what keeps a range from selecting it.
// https://learn.microsoft.com/nuget/api/package-base-address-resource
func (e *Handler) ServeVersions(c *gin.Context, reg registries.Registry, id string) {
	pkg, etag, blocked, done := e.notModified(c, reg, id, "versions")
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
		if blocked == nil || blocked(v.VersionKey) == "" {
			keys = append(keys, v.VersionKey)
		}
	}
	serveJSON(c, gin.H{"versions": keys}, etag, e.lastModified(pkg))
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
		e.meterRead(c, reg, pkg.Key, v.VersionKey, int64(len(body)), false)
	}
}

// servePackage serves the .nupkg. Responses carry Content-Length, a strong
// ETag (the package's sha256, which never changes for a version),
// Last-Modified and Accept-Ranges. HEAD and conditional requests are answered
// from the version row without reading the content. Delivery (stream, Range,
// or a 307 to storage in redirect delivery mode) and governance are
// api.ServeHostedFile's.
func (e *Handler) servePackage(c *gin.Context, reg registries.Registry, pkg nugetpackage.Package, v nugetpackage.Version) {
	c.Header("X-Content-Type-Options", "nosniff")
	c.Header("Cache-Control", "private")
	api.ServeHostedFile(c, e.Gateway, api.HostedFile{
		Registry: reg, Artifact: packageArtifact(reg, pkg.Key, v), Name: pkg.Key, Version: v.VersionKey,
		Size: v.SizeBytes, ETag: `"` + v.ContentDigest + `"`, ModTime: v.PublishedAt,
		ContentType: "application/octet-stream", Class: registries.RouteArtifact,
	}, api.HostedHooks{
		Failed: func(err error) { e.storageFailed(c, pkg.Key, v, err) },
		Meter:  func(n int64, redirected bool) { e.meterRead(c, reg, pkg.Key, v.VersionKey, n, redirected) },
	})
}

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
