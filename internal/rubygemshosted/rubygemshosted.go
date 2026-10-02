// Package rubygemshosted serves the RubyGems registries of kind hosted: kurra
// is the origin for the gems pushed to them, and a miss is a 404, never a
// fetch from rubygems.org. Handler satisfies api.RubyGemsHosted. See
// docs/rubygems/README.md.
//
// A hosted registry serves Bundler: the compact index (versions, info/<gem>,
// names) and .gem downloads. The legacy Marshal indexes `gem install --source`
// reads are not served.
package rubygemshosted

import (
	"bytes"
	"crypto/md5" //nolint:gosec // the compact index's own per-gem checksum and ETag, not a security boundary
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/config"
	"github.com/kurra-dev/kurra/internal/entitlement"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/rubygemspackage"
	"github.com/kurra-dev/kurra/internal/storage"
	"github.com/kurra-dev/kurra/internal/usage"
)

// rubygemsPublishedEcosystem is the ecosystem name pushed gems carry in the
// catalog and usage records, distinct from the mirror's "rubygems".
const rubygemsPublishedEcosystem = "rubygems-published"

// Handler serves hosted RubyGems registries from a Store, a Gateway (for .gem
// storage) and Usage (for metering).
type Handler struct {
	Store   rubygemspackage.Store
	Gateway *cache.Gateway
	Usage   usage.Store
	// Entitlement gates push behind entitlement.FeatureHostedRegistry. Reads,
	// yank and unyank are never gated, so a lapsed organization keeps serving
	// and can still take a version out of service. Required: a nil
	// Entitlement is a caller bug, not "unlicensed."
	Entitlement entitlement.Checker
	// MaxPushBytes caps a pushed .gem; 0 means config.DefaultRubyGemsMaxPushBytes.
	MaxPushBytes int64
}

func (e *Handler) maxGemBytes() int64 {
	if e.MaxPushBytes > 0 {
		return e.MaxPushBytes
	}
	return config.DefaultRubyGemsMaxPushBytes
}

var _ api.RubyGemsHosted = (*Handler)(nil)

// requireHostedLicensed answers 403 (plain text, which `gem` prints) unless
// the organization holds the hosted-registry entitlement. Called only for
// pushes: reads and yank stay available to a lapsed organization.
func (e *Handler) requireHostedLicensed(c *gin.Context) bool {
	orgID := api.PrincipalFrom(c).OrganizationID
	licensed, err := e.Entitlement.HasFeature(c.Request.Context(), orgID, entitlement.FeatureHostedRegistry)
	if err != nil {
		c.String(http.StatusInternalServerError, "entitlement lookup failed")
		return false
	}
	if !licensed {
		c.String(http.StatusForbidden, "hosted RubyGems publishing is not licensed for this organization")
		return false
	}
	return true
}

// lookupFailed answers a store error with a 502 and never falls back to a
// mirror.
func lookupFailed(c *gin.Context, what string, err error) {
	slog.WarnContext(c.Request.Context(), "rubygems hosted lookup failed", "what", what, "err", err)
	c.String(http.StatusBadGateway, "lookup failed")
}

// infoBody builds a gem's compact-index info document: "---" then one line per
// non-yanked version, "<version>[-platform] <deps>|checksum:<sha256>[,ruby:<req>]".
// It is built from the rows on every read. https://guides.rubygems.org/rubygems-org-compact-index-api/
func infoBody(versions []rubygemspackage.Version) []byte {
	var buf bytes.Buffer
	buf.WriteString("---\n")
	for _, v := range versions {
		if v.Yanked {
			continue
		}
		buf.WriteString(versionToken(v))
		buf.WriteByte(' ')
		for i, d := range v.Dependencies {
			if i > 0 {
				buf.WriteByte(',')
			}
			buf.WriteString(d.Name + ":" + d.Requirements)
		}
		buf.WriteString("|checksum:" + v.ContentDigest)
		if v.RubyVersion != "" {
			buf.WriteString(",ruby:" + v.RubyVersion)
		}
		buf.WriteByte('\n')
	}
	return buf.Bytes()
}

// versionToken is the version as the index spells it: "1.0.0", or
// "1.0.0-java" for another platform.
func versionToken(v rubygemspackage.Version) string {
	if v.Platform == "" || v.Platform == rubygemspackage.RubyPlatform {
		return v.Version
	}
	return v.Version + "-" + v.Platform
}

// versionsBody builds the registry's compact-index versions document from all
// its ready versions (ordered by gem, then oldest first): a created_at header,
// "---", then "<gem> <v1,-v2,...> <md5 of the gem's info document>" per gem, a
// "-" prefix marking a yanked version, as rubygems.org writes it.
func versionsBody(all []rubygemspackage.NamedVersion) []byte {
	var (
		buf     bytes.Buffer
		created time.Time
		names   []string
		byName  = map[string][]rubygemspackage.Version{}
	)
	for _, nv := range all {
		if _, ok := byName[nv.Name]; !ok {
			names = append(names, nv.Name)
		}
		byName[nv.Name] = append(byName[nv.Name], nv.Version)
		if nv.CreatedAt.After(created) {
			created = nv.CreatedAt
		}
	}
	buf.WriteString("created_at: " + created.UTC().Format("2006-01-02T15:04:05Z") + "\n---\n")
	for _, name := range names {
		vs := byName[name]
		tokens := make([]string, len(vs))
		for i, v := range vs {
			tokens[i] = versionToken(v)
			if v.Yanked {
				tokens[i] = "-" + tokens[i]
			}
		}
		sum := md5.Sum(infoBody(vs)) //nolint:gosec // see the crypto/md5 import comment
		fmt.Fprintf(&buf, "%s %s %s\n", name, strings.Join(tokens, ","), hex.EncodeToString(sum[:]))
	}
	return buf.Bytes()
}

// namesBody builds the compact-index names document: "---" and one gem name
// per line.
func namesBody(all []rubygemspackage.NamedVersion) []byte {
	var buf bytes.Buffer
	buf.WriteString("---\n")
	last := ""
	for _, nv := range all {
		if nv.Name == last {
			continue
		}
		last = nv.Name
		buf.WriteString(nv.Name + "\n")
	}
	return buf.Bytes()
}

// serveCompact writes a compact-index document. The ETag is the quoted md5 of
// the body, which is what Bundler checks a downloaded index file against. Range
// requests are not honoured: the documents are rebuilt on every read (a yank
// removes a line), so a client's cached prefix may no longer be a prefix, and
// answering 200 with the whole document is always correct.
func serveCompact(c *gin.Context, body []byte) {
	sum := md5.Sum(body) //nolint:gosec // see the crypto/md5 import comment
	etag := `"` + hex.EncodeToString(sum[:]) + `"`
	if api.WriteNotModified(c, etag, time.Time{}) {
		return
	}
	c.Data(http.StatusOK, "text/plain; charset=utf-8", body)
}

// ServeVersions serves the versions document of the hosted registry reg: the
// registry's own gems only, never merged with rubygems.org.
func (e *Handler) ServeVersions(c *gin.Context, reg registries.Registry) {
	all, err := e.Store.ListAllVersions(c.Request.Context(), reg.TenantID, reg.ID)
	if err != nil {
		lookupFailed(c, "versions", err)
		return
	}
	serveCompact(c, versionsBody(all))
}

// ServeNames serves the names document of the hosted registry reg.
func (e *Handler) ServeNames(c *gin.Context, reg registries.Registry) {
	all, err := e.Store.ListAllVersions(c.Request.Context(), reg.TenantID, reg.ID)
	if err != nil {
		lookupFailed(c, "names", err)
		return
	}
	serveCompact(c, namesBody(all))
}

// ServeInfo serves name's info document from the hosted registry reg. The
// document exists only at the gem's own spelling. A gem with no ready version,
// or none, is a 404; it never reaches an upstream.
func (e *Handler) ServeInfo(c *gin.Context, reg registries.Registry, name string) {
	pkg, versions, err := e.Store.ListVersions(c.Request.Context(), reg.TenantID, reg.ID, name)
	switch {
	case errors.Is(err, rubygemspackage.ErrNotFound):
		c.String(http.StatusNotFound, "gem not found")
		return
	case err != nil:
		lookupFailed(c, "info "+name, err)
		return
	}
	if pkg.Name != name {
		c.String(http.StatusNotFound, "gem not found")
		return
	}
	serveCompact(c, infoBody(versions))
}

// ServeGemFile serves a pushed .gem from the hosted registry reg, found by its
// filename. A yanked version is a 404, as on rubygems.org, and so is anything
// the registry does not have: a miss never reaches an upstream. A storage
// failure is not a miss: it is answered as the failure it is.
func (e *Handler) ServeGemFile(c *gin.Context, reg registries.Registry, filename string) {
	ctx := c.Request.Context()
	nv, err := e.Store.GetByFilename(ctx, reg.TenantID, reg.ID, filename)
	switch {
	case errors.Is(err, rubygemspackage.ErrNotFound):
		c.String(http.StatusNotFound, "gem not found")
		return
	case err != nil:
		lookupFailed(c, "download "+filename, err)
		return
	}
	if nv.Yanked {
		c.String(http.StatusNotFound, "gem has been yanked")
		return
	}

	rc, err := e.Gateway.GetDirect(ctx, api.PrincipalFrom(c), gemArtifact(reg, nv.Name, nv.Version))
	switch {
	case errors.Is(err, storage.ErrNotFound):
		c.String(http.StatusNotFound, "gem not found")
		return
	case api.IsBucketNotConfigured(err):
		c.String(api.BucketNotConfiguredStatus, api.BucketNotConfiguredMessage)
		return
	case err != nil:
		slog.WarnContext(ctx, "rubygems hosted gem read failed", "filename", filename, "err", err)
		c.String(http.StatusBadGateway, "gem storage unavailable")
		return
	}
	defer func() { _ = rc.Close() }()

	c.Header("Content-Type", "application/octet-stream")
	c.Header("Content-Length", strconv.FormatInt(nv.SizeBytes, 10))
	n, copyErr := io.Copy(c.Writer, rc)
	if copyErr != nil {
		slog.WarnContext(ctx, "rubygems pushed gem copy interrupted", "filename", filename, "err", copyErr)
	}
	if err := e.Usage.RecordRequest(ctx, reg.TenantID, rubygemsPublishedEcosystem, n, true); err != nil {
		slog.WarnContext(ctx, "usage record failed", "err", err)
	}
}

// gemArtifact is the gateway artifact for a pushed .gem: its key is derived
// from the content digest, under the registry's storage prefix.
func gemArtifact(reg registries.Registry, name string, v rubygemspackage.Version) registry.Artifact {
	return registry.Artifact{
		Ecosystem:  rubygemsPublishedEcosystem,
		Name:       name,
		Version:    versionToken(v),
		Path:       v.Filename(name),
		StorageKey: rubygemspackage.BlobKey(reg.ID, v.ContentDigest),
	}
}

// HandleYank serves `gem yank` — DELETE /rubygems/{slug}/api/v1/gems/yank
// (gem_name, version, optional platform).
//
// @Summary		gem yank
// @Description	Takes a version out of service: it leaves the info document, is marked
// @Description	with a "-" in versions and its .gem answers 404, so new resolutions skip it
// @Description	and it can be un-yanked. Parameters come from the query or a form body. Not
// @Description	gated by the license.
// @Tags			rubygems
// @Security		ApiKeyAuth
// @Param			slug		path		string	true	"Registry slug"
// @Param			gem_name	formData	string	true	"Gem name"
// @Param			version		formData	string	true	"Version"
// @Param			platform	formData	string	false	"Platform, ruby when omitted"
// @Success		200			{string}	string	"Successfully yanked gem"
// @Failure		400			{string}	string	"gem_name and version are required"
// @Failure		404			{string}	string	"unknown registry or version"
// @Failure		405			{string}	string	"the registry is a mirror"
// @Router			/rubygems/{slug}/api/v1/gems/yank [delete]
func (e *Handler) HandleYank(c *gin.Context) { e.setYanked(c, true) }

// HandleUnyank serves PUT /rubygems/{slug}/api/v1/gems/unyank. No current
// `gem` client calls it (un-yank was removed from the client), so it is only
// reachable directly.
//
// @Summary		gem un-yank
// @Tags			rubygems
// @Security		ApiKeyAuth
// @Param			slug		path		string	true	"Registry slug"
// @Param			gem_name	formData	string	true	"Gem name"
// @Param			version		formData	string	true	"Version"
// @Param			platform	formData	string	false	"Platform, ruby when omitted"
// @Success		200			{string}	string	"Successfully updated gem"
// @Failure		400			{string}	string	"gem_name and version are required"
// @Failure		404			{string}	string	"unknown registry or version"
// @Failure		405			{string}	string	"the registry is a mirror"
// @Router			/rubygems/{slug}/api/v1/gems/unyank [put]
func (e *Handler) HandleUnyank(c *gin.Context) { e.setYanked(c, false) }

// setYanked is never license-gated: yank is how a gem client takes a version
// out of service, so a lapsed organization can still do it.
func (e *Handler) setYanked(c *gin.Context, yanked bool) {
	reg := api.RegistryFrom(c)
	params := requestParams(c)
	name, version, platform := params.Get("gem_name"), params.Get("version"), params.Get("platform")
	if name == "" || version == "" {
		c.String(http.StatusBadRequest, "gem_name and version are required")
		return
	}
	_, err := e.Store.SetYanked(c.Request.Context(), reg.TenantID, reg.ID, name, version, platform, yanked)
	if errors.Is(err, rubygemspackage.ErrNotFound) {
		c.String(http.StatusNotFound, "no such published version")
		return
	}
	if err != nil {
		slog.WarnContext(c.Request.Context(), "rubygems yank failed", "name", name, "version", version, "yanked", yanked, "err", err)
		c.String(http.StatusBadGateway, "yank failed")
		return
	}
	if yanked {
		c.String(http.StatusOK, "Successfully yanked gem: %s (%s)", name, version)
		return
	}
	c.String(http.StatusOK, "Successfully updated gem: %s (%s)", name, version)
}

// maxParamsBytes bounds the form body of a yank request.
const maxParamsBytes = 1 << 20

// requestParams merges URL query and form-encoded body params. `gem yank`
// sends its params in a DELETE body, which net/http's ParseForm ignores for
// DELETE, so the body is parsed by hand.
func requestParams(c *gin.Context) url.Values {
	params := c.Request.URL.Query()
	if c.Request.Body == nil {
		return params
	}
	body, err := io.ReadAll(io.LimitReader(c.Request.Body, maxParamsBytes))
	if err != nil {
		return params
	}
	if form, err := url.ParseQuery(string(body)); err == nil {
		for k, vs := range form {
			for _, v := range vs {
				params.Add(k, v)
			}
		}
	}
	return params
}
