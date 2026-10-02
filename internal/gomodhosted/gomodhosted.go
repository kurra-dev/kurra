// Package gomodhosted serves the Go registries of kind hosted: kurra is the
// origin for the modules uploaded to them, and a miss is a 404, never a fetch
// from proxy.golang.org. Handler satisfies api.GoModuleHosted. GOPROXY is
// read-only by spec, so there is no public write protocol to implement: the
// write side (RegisterRoutes) is an /api/v1 admin endpoint, not an ecosystem
// route. See docs/go/README.md.
package gomodhosted

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"os"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
	"golang.org/x/mod/module"
	"golang.org/x/mod/semver"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/config"
	"github.com/kurra-dev/kurra/internal/entitlement"
	"github.com/kurra-dev/kurra/internal/gomodpackage"
	"github.com/kurra-dev/kurra/internal/hosted"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/reservations"
	"github.com/kurra-dev/kurra/internal/storage"
	"github.com/kurra-dev/kurra/internal/usage"
)

// goModulePublishedEcosystem is the ecosystem name uploaded modules carry in
// the catalog and usage records, distinct from the mirror's "go".
const goModulePublishedEcosystem = "go-published"

// Cache-Control of every hosted response. The content is a tenant's own, so
// no shared cache may keep it, and a client revalidates with the ETag, which
// is cheap and lets an administrator's removal take effect at once.
const cacheControl = "private, no-cache"

// Handler serves hosted Go registries from a Store, a Gateway (for zip
// storage) and Usage (for metering).
type Handler struct {
	Store   gomodpackage.Store
	Gateway *cache.Gateway
	// Usage meters reads when Governance is nil.
	Usage usage.Store
	// Governance audits every upload, including refused attempts, and
	// meters reads. Nil skips auditing.
	Governance hosted.Governance
	// Entitlement gates the upload route behind
	// entitlement.FeatureHostedRegistry. Reads never check it, so a lapsed
	// organization keeps serving what it uploaded. Required: a nil
	// Entitlement is a caller bug, not "unlicensed."
	Entitlement entitlement.Checker
	// Reservations holds each registry's reserved path prefixes, which
	// strict mode checks an upload against. Required: uploading is refused
	// without it, because a missing store must not read as "nothing is
	// reserved".
	Reservations reservations.Store
	// EverHosted records every module path uploaded, which feeds the
	// tenant's mirror deny list (the reservations.Denier also drops its
	// cached decisions). nil skips recording.
	EverHosted EverHostedRecorder
	// Guardrail refuses uploading a path a mirror of the tenant already
	// serves. nil skips it.
	Guardrail *reservations.Guardrail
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
		slog.WarnContext(ctx, "go hosted audit record failed", "kind", string(ev.Kind), "name", ev.Name, "err", err)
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
	if err := e.Usage.RecordRequest(ctx, reg.TenantID, goModulePublishedEcosystem, bytes, true); err != nil {
		slog.WarnContext(ctx, "usage record failed", "err", err)
	}
}

// ServeUnsupported answers a write method on the GOPROXY routes. The protocol
// is read-only, so nothing changes: the attempt is a 405 pointing at the
// upload endpoint, and is audited as an unsupported operation.
func (e *Handler) ServeUnsupported(c *gin.Context, reg registries.Registry) {
	e.report(c.Request.Context(), reg, api.PrincipalFrom(c), hosted.Event{
		Kind:    hosted.EventRefused,
		Outcome: hosted.OutcomeUnsupported,
		Detail:  "operation=" + strconv.Quote("goproxy "+c.Request.Method) + " status=405",
	})
	c.Header("Allow", "GET, HEAD")
	c.String(http.StatusMethodNotAllowed, "the Go module proxy protocol is read-only; upload modules through the registry's go-modules admin endpoint")
}

// ServeMeta serves escapedModule's "@latest" or "@v/list" document from the
// hosted registry reg. A module the registry has no ready version of is a
// 404: it never reaches an upstream.
//
// @v/list names the tagged versions, releases and prereleases alike, oldest
// first, and leaves out pseudo-versions as the protocol asks. @latest picks
// the highest release by semver precedence, else the highest prerelease, else
// the most recent pseudo-version by its time. Retracted and deprecated
// versions are listed and served like any other: the go command reads the
// retract and Deprecated directives from the go.mod it fetches and filters
// them itself. See docs/go/README.md.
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
		e.serveDoc(c, reg, escapedModule, "", "text/plain; charset=utf-8", listBody(versions), time.Time{})
	case "@latest":
		latest, ok := pickLatest(versions)
		if !ok {
			c.String(http.StatusNotFound, "no versions published")
			return
		}
		e.serveDoc(c, reg, escapedModule, latest.Version, "application/json; charset=utf-8", infoBody(latest), time.Time{})
	default:
		c.String(http.StatusNotFound, "not found")
	}
}

// listBody is the @v/list document: the non-pseudo versions in semantic
// version order, one per line.
func listBody(versions []gomodpackage.Version) []byte {
	var vs []string
	for _, v := range versions {
		if !module.IsPseudoVersion(v.Version) {
			vs = append(vs, v.Version)
		}
	}
	semver.Sort(vs)
	var buf bytes.Buffer
	for _, v := range vs {
		buf.WriteString(v)
		buf.WriteByte('\n')
	}
	return buf.Bytes()
}

// pickLatest selects @latest's target version, see ServeMeta.
func pickLatest(versions []gomodpackage.Version) (gomodpackage.Version, bool) {
	var release, prerelease, pseudo *gomodpackage.Version
	higher := func(best *gomodpackage.Version, v *gomodpackage.Version) *gomodpackage.Version {
		if best == nil || semver.Compare(v.Version, best.Version) > 0 {
			return v
		}
		return best
	}
	for i := range versions {
		v := &versions[i]
		switch {
		case module.IsPseudoVersion(v.Version):
			if pseudo == nil || v.Time().After(pseudo.Time()) || (v.Time().Equal(pseudo.Time()) && semver.Compare(v.Version, pseudo.Version) > 0) {
				pseudo = v
			}
		case semver.Prerelease(v.Version) != "":
			prerelease = higher(prerelease, v)
		default:
			release = higher(release, v)
		}
	}
	for _, best := range []*gomodpackage.Version{release, prerelease, pseudo} {
		if best != nil {
			return *best, true
		}
	}
	return gomodpackage.Version{}, false
}

// info is a version's .info document: {"Version", "Time"} per the GOPROXY
// protocol.
type info struct {
	Version string
	Time    time.Time
}

// infoBody builds the .info JSON of v. Time is the commit time the uploader
// recorded, else the time the version was published.
func infoBody(v gomodpackage.Version) []byte {
	b, err := json.Marshal(info{Version: v.Version, Time: v.Time().UTC().Truncate(time.Second)})
	if err != nil {
		panic(err) // a string and a time always marshal
	}
	return b
}

// serveDoc writes a small document with a strong ETag of its bytes, so a
// conditional, HEAD or Range request is answered by net/http.
func (e *Handler) serveDoc(c *gin.Context, reg registries.Registry, name, version, contentType string, body []byte, lastModified time.Time) {
	sum := sha256.Sum256(body)
	c.Header("Cache-Control", cacheControl)
	api.ServeBuffered(c, contentType, `"`+hex.EncodeToString(sum[:])+`"`, lastModified, body)
	e.meterRead(c, reg, name, version, int64(max(c.Writer.Size(), 0)))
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
	if module.CanonicalVersion(version) != version {
		c.String(http.StatusNotFound, "a hosted registry serves only the versions uploaded to it; branch, commit and other version queries are not supported")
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
		e.serveDoc(c, reg, escapedModule, version, "application/json; charset=utf-8", infoBody(v), v.PublishedAt)
	case "mod":
		e.serveDoc(c, reg, escapedModule, version, "text/plain; charset=utf-8", []byte(v.GoModContent), v.PublishedAt)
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

// serveZip streams the version's zip with Content-Length, a strong ETag (the
// zip's sha256), Last-Modified and Accept-Ranges. HEAD and conditional
// requests are answered from the version row; a Range request is answered
// from a temporary copy, because storage streams whole objects only.
func (e *Handler) serveZip(c *gin.Context, reg registries.Registry, escapedModule string, v gomodpackage.Version) {
	ctx := c.Request.Context()
	principal := api.PrincipalFrom(c)
	if api.WriteNotModified(c, `"`+v.ContentDigest+`"`, v.PublishedAt) {
		return
	}
	c.Header("Content-Type", "application/zip")
	c.Header("Accept-Ranges", "bytes")
	c.Header("Cache-Control", cacheControl)
	art := zipArtifact(reg, escapedModule, v.Version, v.ContentDigest)

	if c.Request.Method == http.MethodHead {
		present, err := e.Gateway.ExistsDirect(ctx, principal, art)
		if err != nil {
			e.zipFailed(c, escapedModule, v.Version, err)
			return
		}
		if !present {
			e.zipFailed(c, escapedModule, v.Version, storage.ErrNotFound)
			return
		}
		c.Header("Content-Length", strconv.FormatInt(v.SizeBytes, 10))
		c.Status(http.StatusOK)
		c.Writer.WriteHeaderNow()
		return
	}

	rc, err := e.Gateway.GetDirect(ctx, principal, art)
	if err != nil {
		e.zipFailed(c, escapedModule, v.Version, err)
		return
	}
	defer func() { _ = rc.Close() }()

	if c.GetHeader("Range") != "" {
		e.serveZipRange(c, reg, escapedModule, v, rc)
		return
	}
	c.Header("Content-Length", strconv.FormatInt(v.SizeBytes, 10))
	n, copyErr := io.Copy(c.Writer, rc)
	if copyErr != nil {
		slog.WarnContext(ctx, "go hosted module zip copy interrupted", "module", escapedModule, "version", v.Version, "err", copyErr)
	}
	e.meterRead(c, reg, escapedModule, v.Version, n)
}

// zipFailed answers a failed read of a version's zip. Whatever the cause it is
// never a 404: the version row says the module has this version, and a 404
// would make the client ask the next proxy for it.
func (e *Handler) zipFailed(c *gin.Context, escapedModule, version string, err error) {
	c.Writer.Header().Del("ETag")
	c.Writer.Header().Del("Last-Modified")
	switch {
	case api.IsBucketNotConfigured(err):
		c.String(api.BucketNotConfiguredStatus, api.BucketNotConfiguredMessage)
	case errors.Is(err, storage.ErrNotFound):
		slog.ErrorContext(c.Request.Context(), "go hosted zip missing for a ready version", "module", escapedModule, "version", version)
		c.String(http.StatusBadGateway, "module zip unavailable")
	default:
		slog.WarnContext(c.Request.Context(), "go hosted zip read failed", "module", escapedModule, "version", version, "err", err)
		c.String(http.StatusBadGateway, "module zip unavailable")
	}
}

// serveZipRange answers a Range or If-Range request: the zip is copied to a
// temporary file, which http.ServeContent can seek, and the ranges are served
// from it.
func (e *Handler) serveZipRange(c *gin.Context, reg registries.Registry, escapedModule string, v gomodpackage.Version, rc io.Reader) {
	ctx := c.Request.Context()
	tmp, err := os.CreateTemp("", "kurra-gomod-range-*")
	if err != nil {
		slog.WarnContext(ctx, "go hosted range spool failed", "module", escapedModule, "err", err)
		e.zipFailed(c, escapedModule, v.Version, err)
		return
	}
	defer func() {
		_ = tmp.Close()
		_ = os.Remove(tmp.Name())
	}()
	n, err := io.Copy(tmp, io.LimitReader(rc, v.SizeBytes+1))
	if err != nil || n != v.SizeBytes {
		slog.WarnContext(ctx, "go hosted range spool incomplete", "module", escapedModule, "got", n, "want", v.SizeBytes, "err", err)
		e.zipFailed(c, escapedModule, v.Version, errors.New("incomplete copy"))
		return
	}
	http.ServeContent(c.Writer, c.Request, "", v.PublishedAt, tmp)
	e.meterRead(c, reg, escapedModule, v.Version, int64(max(c.Writer.Size(), 0)))
}
