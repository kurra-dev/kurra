// Package composerhosted serves the Composer registries of kind hosted: kurra
// is the origin for the packages uploaded to them, and a miss is a 404, never
// a fetch from Packagist. Handler satisfies api.ComposerHosted.
//
// Real Composer has no client-initiated push protocol at all — a private
// repository is just a document Satis or private Packagist regenerates from a
// set of stored packages — so the write side (RegisterRoutes) is an /api/v1
// admin upload endpoint, not an ecosystem route. See docs/composer/README.md.
package composerhosted

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/composerpackage"
	"github.com/kurra-dev/kurra/internal/config"
	"github.com/kurra-dev/kurra/internal/entitlement"
	"github.com/kurra-dev/kurra/internal/hosted"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/reservations"
	"github.com/kurra-dev/kurra/internal/storage"
	"github.com/kurra-dev/kurra/internal/usage"
)

// composerPublishedEcosystem is the ecosystem name uploaded packages carry in
// the catalog and usage records, distinct from the mirror's "composer".
const composerPublishedEcosystem = "composer-published"

// Cache-Control of every hosted response. The content is a tenant's own, so no
// shared cache may keep it, and a client revalidates with the validators, which
// is cheap and lets an administrator's removal take effect at once.
const cacheControl = "private, no-cache"

// Handler serves hosted Composer registries from a Store, a Gateway (for zip
// storage) and Usage (for metering).
type Handler struct {
	Store   composerpackage.Store
	Gateway *cache.Gateway
	// Usage meters reads when Governance is nil.
	Usage usage.Store
	// Governance audits every write, including refused attempts, and meters
	// reads. Nil skips auditing.
	Governance hosted.Governance
	// Entitlement gates the upload route behind
	// entitlement.FeatureHostedRegistry. Reads never check it, so a lapsed
	// organization keeps serving what it uploaded. Required: a nil
	// Entitlement is a caller bug, not "unlicensed."
	Entitlement entitlement.Checker
	// Reservations holds each registry's reserved vendors, which strict mode
	// checks an upload against. Required: uploading is refused without it,
	// because a missing store must not read as "nothing is reserved".
	Reservations reservations.Store
	// EverHosted records every package uploaded, which feeds the tenant's
	// mirror deny list (the reservations.Denier also drops its cached
	// decisions). nil skips recording.
	EverHosted EverHostedRecorder
	// Guardrail refuses uploading a name a mirror of the tenant already
	// serves. nil skips it.
	Guardrail *reservations.Guardrail
	// MaxUploadBytes caps the package zip; 0 means
	// config.DefaultComposerMaxUploadBytes.
	MaxUploadBytes int64
	// BaseURL is the instance's public base URL (KURRA_BASE_URL); the URLs in
	// generated documents are built on it, never on the request's Host.
	BaseURL string
}

var _ api.ComposerHosted = (*Handler)(nil)

func (e *Handler) maxZipBytes() int64 {
	if e.MaxUploadBytes > 0 {
		return e.MaxUploadBytes
	}
	return config.DefaultComposerMaxUploadBytes
}

// HostedNames implements api.ComposerHosted.
func (e *Handler) HostedNames(ctx context.Context, tenantID string, names []string) (map[string]bool, error) {
	return e.Store.HostedNames(ctx, tenantID, names)
}

// lookupFailed answers a store error with a 502 and never falls back to a
// mirror.
func lookupFailed(c *gin.Context, what string, err error) {
	slog.WarnContext(c.Request.Context(), "composer hosted lookup failed", "what", what, "err", err)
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

// report records ev through the governance seam. An audit failure is logged:
// it cannot undo the write that already happened.
func (e *Handler) report(ctx context.Context, reg registries.Registry, p auth.Principal, ev hosted.Event) {
	if e.Governance == nil || reg.Kind != registries.KindHosted {
		return
	}
	ev.Registry = reg
	ev.Actor = principalActor(p)
	ev.OrganizationID = p.OrganizationID
	if err := e.Governance.Report(context.WithoutCancel(ctx), ev); err != nil {
		slog.WarnContext(ctx, "composer hosted audit record failed", "kind", string(ev.Kind), "name", ev.Name, "err", err)
	}
}

// meterRead meters a read through the governance seam, or the usage recorder
// when there is none. A request that served no bytes (HEAD, 304) is not a
// read.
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
	if err := e.Usage.RecordRequest(ctx, reg.TenantID, composerPublishedEcosystem, bytes, true); err != nil {
		slog.WarnContext(ctx, "usage record failed", "err", err)
	}
}

// ServeUnsupported answers a write method on a repository route. The
// repository protocol is read-only, so nothing changes: the attempt is a 405
// pointing at the upload endpoint, and is audited as an unsupported operation.
func (e *Handler) ServeUnsupported(c *gin.Context, reg registries.Registry) {
	e.report(c.Request.Context(), reg, api.PrincipalFrom(c), hosted.Event{
		Kind:    hosted.EventRefused,
		Outcome: hosted.OutcomeUnsupported,
		Detail:  "operation=" + strconv.Quote("composer "+c.Request.Method) + " status=405",
	})
	c.Header("Allow", "GET, HEAD")
	c.String(http.StatusMethodNotAllowed, "the Composer repository protocol is read-only; upload packages through the registry's composer-packages admin endpoint")
}

// ServePath dispatches repoRelativePath, the part of the request path after
// the registry's own prefix, to what a hosted registry serves: packages.json,
// the package list, a p2 package document or a stored zip. It reports false
// for any other path, and the caller answers 404.
func (e *Handler) ServePath(c *gin.Context, reg registries.Registry, repoRelativePath string) bool {
	switch {
	case repoRelativePath == "packages.json":
		e.serveRoot(c, reg)
		return true
	case repoRelativePath == "packages/list.json":
		e.serveList(c, reg)
		return true
	case strings.HasPrefix(repoRelativePath, "p2/") && strings.HasSuffix(repoRelativePath, ".json"):
		e.serveP2(c, reg, repoRelativePath)
		return true
	case strings.HasPrefix(repoRelativePath, "files/"):
		e.serveFile(c, reg, repoRelativePath)
		return true
	default:
		return false
	}
}

// serveDoc writes a document with a strong ETag and answers conditional and
// HEAD requests through net/http. etag is the ETag's content without quotes.
func (e *Handler) serveDoc(c *gin.Context, reg registries.Registry, name string, etag string, lastModified time.Time, body []byte) {
	c.Header("Cache-Control", cacheControl)
	api.ServeBuffered(c, "application/json", `"`+etag+`"`, lastModified, body)
	e.meterRead(c, reg, name, "", int64(max(c.Writer.Size(), 0)))
}

// bodyETag is the ETag of a document whose bytes are all there is to hash.
func bodyETag(body []byte) string {
	sum := sha256.Sum256(body)
	return hex.EncodeToString(sum[:])
}

// rootDocument is the registry's packages.json: Composer 2's repository root,
// https://getcomposer.org/doc/05-repositories.md#composer. A hosted
// repository needs no inline package list: Composer fetches metadata-url for
// each package it requires, and available-packages tells it which names this
// repository can answer, so it asks nothing else of it.
type rootDocument struct {
	Packages          map[string]any `json:"packages"`
	MetadataURL       string         `json:"metadata-url"`
	AvailablePackages []string       `json:"available-packages"`
	List              string         `json:"list"`
}

// serveRoot writes the repository's packages.json. available-packages names
// every package the registry holds a row for, including one whose versions
// were all removed: Composer must keep asking this registry for the name, and
// the registry answers with an empty version list.
func (e *Handler) serveRoot(c *gin.Context, reg registries.Registry) {
	names, modified, err := e.Store.ListNames(c.Request.Context(), reg.TenantID, reg.ID)
	if err != nil {
		lookupFailed(c, "packages.json", err)
		return
	}
	base := api.RegistryPublicURL(c, e.BaseURL, reg)
	body, err := json.Marshal(rootDocument{
		Packages:          map[string]any{},
		MetadataURL:       base + "/p2/%package%.json",
		AvailablePackages: nonNil(names),
		List:              base + "/packages/list.json",
	})
	if err != nil {
		panic(err) // plain strings and maps always marshal
	}
	e.serveDoc(c, reg, "packages.json", bodyETag(body), modified, body)
}

// serveList answers Composer's package-name listing (the root's "list"
// endpoint, used by `composer search` and `composer show --all`): the names
// the registry holds, optionally narrowed by ?filter=, a pattern in which *
// matches any run of characters.
func (e *Handler) serveList(c *gin.Context, reg registries.Registry) {
	names, modified, err := e.Store.ListNames(c.Request.Context(), reg.TenantID, reg.ID)
	if err != nil {
		lookupFailed(c, "packages list", err)
		return
	}
	if filter := c.Query("filter"); filter != "" {
		re, err := regexp.Compile("(?i)^" + strings.ReplaceAll(regexp.QuoteMeta(filter), `\*`, ".*") + "$")
		if err != nil {
			c.String(http.StatusBadRequest, "invalid filter")
			return
		}
		kept := names[:0:0]
		for _, n := range names {
			if re.MatchString(n) {
				kept = append(kept, n)
			}
		}
		names = kept
	}
	body, err := json.Marshal(map[string][]string{"packageNames": nonNil(names)})
	if err != nil {
		panic(err)
	}
	e.serveDoc(c, reg, "packages/list.json", bodyETag(body), modified, body)
}

func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

// zipArtifact is the gateway artifact for an uploaded package zip: its key is
// derived from the content digest, under the registry's storage prefix.
func zipArtifact(reg registries.Registry, name, version, digest string) registry.Artifact {
	return registry.Artifact{
		Ecosystem:  composerPublishedEcosystem,
		Name:       name,
		Version:    version,
		Path:       "zip",
		StorageKey: composerpackage.BlobKey(reg.ID, digest),
	}
}

// packageETag identifies one rendering of a package's document: the package's
// revision says what it holds, the variant which of its documents this is, and
// the base URL is part of every URL in it.
func packageETag(pkg composerpackage.Package, variant, baseURL string) string {
	sum := sha256.Sum256([]byte(baseURL))
	return pkg.ID + "-" + strconv.FormatInt(pkg.Revision, 10) + "-" + variant + "-" + hex.EncodeToString(sum[:4])
}

// composerTime is the format of an entry's time, as Packagist writes it.
const composerTime = "2006-01-02T15:04:05+00:00"

// serveP2 builds and serves a p2/{vendor}/{package}[~dev].json document,
// https://packagist.org/apidoc#get-package-data. As on Packagist the plain
// document holds the tagged versions and the "~dev" one the branch versions.
//
// A package the registry has no row for is a 404, which Composer reads as "not
// here, ask the next repository". A package whose versions were all removed
// keeps its rows, and its plain document is an empty list: Composer treats a
// name found in a canonical repository as settled and does not ask the
// repositories after it, so the name cannot fall through to a public package of
// the same name. A ~dev document with no version is a 404.
//
// Every entry is the package's own composer.json with the version,
// version_normalized, dist and time fields kurra owns merged over it, newest
// first. The documents carry an ETag derived from the package's revision and
// Last-Modified from its last change; a conditional request is answered after
// reading the package row alone. Composer revalidates with If-Modified-Since.
func (e *Handler) serveP2(c *gin.Context, reg registries.Registry, repoRelativePath string) {
	rest := strings.TrimSuffix(strings.TrimPrefix(repoRelativePath, "p2/"), ".json")
	dev := strings.HasSuffix(rest, "~dev")
	rest = strings.TrimSuffix(rest, "~dev")
	vendor, name, ok := strings.Cut(rest, "/")
	if !ok || vendor == "" || name == "" || strings.Contains(name, "/") {
		c.String(http.StatusNotFound, "unknown composer package")
		return
	}
	ctx := c.Request.Context()

	pkg, err := e.Store.GetPackage(ctx, reg.TenantID, reg.ID, vendor, name)
	if errors.Is(err, composerpackage.ErrNotFound) {
		c.String(http.StatusNotFound, "unknown composer package")
		return
	}
	if err != nil {
		lookupFailed(c, "p2 "+vendor+"/"+name, err)
		return
	}
	base := api.RegistryPublicURL(c, e.BaseURL, reg)
	variant := "tagged"
	if dev {
		variant = "dev"
	}
	etag := `"` + packageETag(pkg, variant, base) + `"`
	c.Header("Cache-Control", cacheControl)
	if api.WriteNotModified(c, etag, pkg.UpdatedAt) {
		return
	}

	_, versions, err := e.Store.ListVersions(ctx, reg.TenantID, reg.ID, vendor, name)
	if errors.Is(err, composerpackage.ErrNotFound) {
		c.Writer.Header().Del("ETag")
		c.Writer.Header().Del("Last-Modified")
		c.String(http.StatusNotFound, "unknown composer package")
		return
	}
	if err != nil {
		lookupFailed(c, "p2 "+vendor+"/"+name, err)
		return
	}

	entries := make([]map[string]any, 0, len(versions))
	for i := len(versions) - 1; i >= 0; i-- {
		if v := versions[i]; v.Dev == dev {
			entries = append(entries, entryOf(base, vendor, name, pkg, v))
		}
	}
	if dev && len(entries) == 0 {
		c.Writer.Header().Del("ETag")
		c.Writer.Header().Del("Last-Modified")
		c.String(http.StatusNotFound, "unknown composer package")
		return
	}
	body, err := json.Marshal(map[string]any{"packages": map[string]any{vendor + "/" + name: entries}})
	if err != nil {
		slog.ErrorContext(ctx, "composer hosted p2 document did not encode", "package", vendor+"/"+name, "err", err)
		c.String(http.StatusInternalServerError, "internal error")
		return
	}
	api.ServeBuffered(c, "application/json", etag, pkg.UpdatedAt, body)
	e.meterRead(c, reg, vendor+"/"+name, "", int64(max(c.Writer.Size(), 0)))
}

// entryOf is the p2 entry of v: the package's own composer.json with the
// fields kurra owns merged over it. The zip is the only thing kurra serves, so
// a source of the package's own is dropped, and so is an abandoned flag it
// carries: the registry's flag decides.
func entryOf(base, vendor, name string, pkg composerpackage.Package, v composerpackage.Version) map[string]any {
	entry := make(map[string]any, len(v.ComposerJSON)+6)
	for k, val := range v.ComposerJSON {
		entry[k] = val
	}
	delete(entry, "source")
	delete(entry, "abandoned")
	ref := v.Reference()
	dist := map[string]any{
		"type":      "zip",
		"url":       base + "/files/" + vendor + "/" + name + "/" + v.Version + "/" + ref + ".zip",
		"reference": ref,
	}
	if v.ContentSHA1 != "" {
		dist["shasum"] = v.ContentSHA1
	}
	entry["name"] = vendor + "/" + name
	entry["version"] = v.Version
	entry["version_normalized"] = v.VersionKey
	entry["dist"] = dist
	entry["time"] = v.PublishedAt.UTC().Format(composerTime)
	if pkg.Abandoned {
		if pkg.Replacement != "" {
			entry["abandoned"] = pkg.Replacement
		} else {
			entry["abandoned"] = true
		}
	}
	return entry
}

var referencePattern = regexp.MustCompile(`^[0-9a-f]{40}$`)

// serveFile serves a stored package zip through the gateway. rel is
// "files/{vendor}/{package}/{version}/{reference}.zip", the shape serveP2
// builds dist.url from; a version can itself contain a slash (dev-feature/x).
// The reference names the upload, so a lock that pins an older upload of a
// moving branch asks for exactly it: that upload is served until its retention
// window, counted from the moment a newer one replaced it, has ended.
func (e *Handler) serveFile(c *gin.Context, reg registries.Registry, rel string) {
	rest, ok := strings.CutSuffix(strings.TrimPrefix(rel, "files/"), ".zip")
	dir, reference := path.Split(rest)
	parts := strings.SplitN(strings.TrimSuffix(dir, "/"), "/", 3)
	if !ok || len(parts) != 3 || !referencePattern.MatchString(reference) {
		c.String(http.StatusNotFound, "unknown composer file")
		return
	}
	vendor, name, version := parts[0], parts[1], parts[2]

	ctx := c.Request.Context()
	v, err := e.Store.GetVersionByReference(ctx, reg.TenantID, reg.ID, vendor, name, version, reference)
	switch {
	case errors.Is(err, composerpackage.ErrNotFound):
		c.String(http.StatusNotFound, "unknown composer package version")
		return
	case err != nil:
		lookupFailed(c, "file "+vendor+"/"+name+"@"+version, err)
		return
	}
	if v.State == composerpackage.StateSuperseded && !withinRetention(reg, v, time.Now()) {
		c.String(http.StatusNotFound, "this upload of the version was replaced and is no longer kept")
		return
	}
	e.serveZip(c, reg, vendor+"/"+name, v)
}

// withinRetention reports whether a superseded upload is still inside the
// registry's retention window at now.
func withinRetention(reg registries.Registry, v composerpackage.Version, now time.Time) bool {
	if v.RemovedAt == nil {
		return false
	}
	return now.Before(v.RemovedAt.Add(time.Duration(reg.RetentionDays) * 24 * time.Hour))
}

// serveZip streams the version's zip with Content-Length, a strong ETag (the
// zip's sha256), Last-Modified and Accept-Ranges. HEAD and conditional
// requests are answered from the version row; a Range request is answered
// from a temporary copy, because storage streams whole objects only.
func (e *Handler) serveZip(c *gin.Context, reg registries.Registry, name string, v composerpackage.Version) {
	ctx := c.Request.Context()
	principal := api.PrincipalFrom(c)
	c.Header("Cache-Control", cacheControl)
	if api.WriteNotModified(c, `"`+v.ContentDigest+`"`, v.PublishedAt) {
		return
	}
	c.Header("Content-Type", "application/zip")
	c.Header("Accept-Ranges", "bytes")
	art := zipArtifact(reg, name, v.Version, v.ContentDigest)

	if c.Request.Method == http.MethodHead {
		present, err := e.Gateway.ExistsDirect(ctx, principal, art)
		if err != nil {
			e.zipFailed(c, name, v.Version, err)
			return
		}
		if !present {
			e.zipFailed(c, name, v.Version, storage.ErrNotFound)
			return
		}
		c.Header("Content-Length", strconv.FormatInt(v.SizeBytes, 10))
		c.Status(http.StatusOK)
		c.Writer.WriteHeaderNow()
		return
	}

	rc, err := e.Gateway.GetDirect(ctx, principal, art)
	if err != nil {
		e.zipFailed(c, name, v.Version, err)
		return
	}
	defer func() { _ = rc.Close() }()

	if c.GetHeader("Range") != "" {
		e.serveZipRange(c, reg, name, v, rc)
		return
	}
	c.Header("Content-Length", strconv.FormatInt(v.SizeBytes, 10))
	n, copyErr := io.Copy(c.Writer, rc)
	if copyErr != nil {
		slog.WarnContext(ctx, "composer hosted zip copy interrupted", "package", name, "version", v.Version, "err", copyErr)
	}
	e.meterRead(c, reg, name, v.Version, n)
}

// zipFailed answers a failed read of a version's zip. Whatever the cause it is
// not a 404: the row says the registry has this upload, and a 404 would make
// Composer look in the next repository.
func (e *Handler) zipFailed(c *gin.Context, name, version string, err error) {
	c.Writer.Header().Del("ETag")
	c.Writer.Header().Del("Last-Modified")
	switch {
	case api.IsBucketNotConfigured(err):
		c.String(api.BucketNotConfiguredStatus, api.BucketNotConfiguredMessage)
	case errors.Is(err, storage.ErrNotFound):
		slog.ErrorContext(c.Request.Context(), "composer hosted zip missing for a ready version", "package", name, "version", version)
		c.String(http.StatusBadGateway, "package zip unavailable")
	default:
		slog.WarnContext(c.Request.Context(), "composer hosted zip read failed", "package", name, "version", version, "err", err)
		c.String(http.StatusBadGateway, "package zip unavailable")
	}
}

// serveZipRange answers a Range or If-Range request: the zip is copied to a
// temporary file, which http.ServeContent can seek, and the ranges are served
// from it.
func (e *Handler) serveZipRange(c *gin.Context, reg registries.Registry, name string, v composerpackage.Version, rc io.Reader) {
	ctx := c.Request.Context()
	tmp, err := os.CreateTemp("", "kurra-composer-range-*")
	if err != nil {
		slog.WarnContext(ctx, "composer hosted range spool failed", "package", name, "err", err)
		e.zipFailed(c, name, v.Version, err)
		return
	}
	defer func() {
		_ = tmp.Close()
		_ = os.Remove(tmp.Name())
	}()
	n, err := io.Copy(tmp, io.LimitReader(rc, v.SizeBytes+1))
	if err != nil || n != v.SizeBytes {
		slog.WarnContext(ctx, "composer hosted range spool incomplete", "package", name, "got", n, "want", v.SizeBytes, "err", err)
		e.zipFailed(c, name, v.Version, errors.New("incomplete copy"))
		return
	}
	http.ServeContent(c.Writer, c.Request, "", v.PublishedAt, tmp)
	e.meterRead(c, reg, name, v.Version, int64(max(c.Writer.Size(), 0)))
}
