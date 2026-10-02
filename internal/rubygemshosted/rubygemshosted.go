// Package rubygemshosted implements api.RubyGemsHosted — a tenant's own
// pushed gems, kurra's origin (not a mirror of rubygems.org) for those gem
// names.
//
// Unlike the other hosted ecosystems, RubyGems' compact-index
// `versions` document is one global, gem-agnostic file, so a per-gem
// shadow-check can't work for it: AppendPublishedVersionLines instead
// merges a tenant's gems into the already-proxied mirror body (dropping
// any mirror line for a gem name the tenant published, so `versions`
// agrees with the shadowing ServeInfo). `info/<gem>` and .gem downloads
// are keyed by name, so those are ordinary shadow-checks.
//
// Known gaps: owners/API-key management endpoints are not implemented;
// the legacy Marshal quick-spec formats aren't served for published gems
// either (same v1 deferral as the mirror).
package rubygemshosted

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/md5" //nolint:gosec // compact index's own per-gem info checksum, not a security boundary
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"regexp"
	"strings"

	"github.com/gin-gonic/gin"
	"gopkg.in/yaml.v3"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/entitlement"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/rubygemspackage"
	"github.com/kurra-dev/kurra/internal/usage"
)

// rubygemsPublishedEcosystem scopes published gems' storage keys away
// from the rubygems.org mirror's ("rubygems").
const rubygemsPublishedEcosystem = "rubygems-published"

const maxGemBytes = 100 << 20

var gemNamePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)

// Handler implements api.RubyGemsHosted.
type Handler struct {
	Store   rubygemspackage.Store
	Gateway *cache.Gateway
	Usage   usage.Store
	// Entitlement gates push, yank and unyank behind
	// entitlement.FeatureHostedRegistry. Reads are never gated. Required: a
	// nil Entitlement is a caller bug, not "unlicensed."
	Entitlement entitlement.Checker
}

var _ api.RubyGemsHosted = (*Handler)(nil)

// requireHostedLicensed answers 403 (plain text, which `gem` prints) unless
// the organization holds the hosted-registry entitlement. Called only for
// writes: reads stay available to a lapsed organization.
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

// infoBody builds a gem's compact-index info document: "---" then one
// line per non-yanked version, "<version>[-platform] <deps>|checksum:
// <sha256>[,ruby:<req>]". Server-built on every read.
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

func versionToken(v rubygemspackage.Version) string {
	if v.Platform == "" || v.Platform == "ruby" {
		return v.Version
	}
	return v.Version + "-" + v.Platform
}

// ServeInfo serves a published gem's info document, reporting false
// (caller falls through to the mirror) if the tenant hasn't published it.
func (e *Handler) ServeInfo(c *gin.Context, principal auth.Principal, gemName string) bool {
	versions, err := e.Store.ListVersions(c.Request.Context(), principal.TenantID, gemName)
	switch {
	case err == nil:
		c.Data(http.StatusOK, "text/plain; charset=utf-8", infoBody(versions))
		return true
	case errors.Is(err, rubygemspackage.ErrNotFound):
		return false
	default:
		slog.WarnContext(c.Request.Context(), "rubygems published-gem lookup failed", "name", gemName, "err", err)
		return false
	}
}

// AppendPublishedVersionLines merges the tenant's gems into the mirror's
// `versions` body: mirror lines for gem names the tenant published are
// dropped, then one line per published gem is appended — "<name> <v1,
// -v2,...> <md5 of that gem's info document>", a "-" prefix marking a
// yanked version, exactly as rubygems.org does.
func (e *Handler) AppendPublishedVersionLines(ctx context.Context, principal auth.Principal, body []byte) ([]byte, error) {
	all, err := e.Store.ListAllVersions(ctx, principal.TenantID)
	if err != nil {
		return nil, err
	}
	if len(all) == 0 {
		return body, nil
	}

	byName := map[string][]rubygemspackage.Version{}
	var order []string
	for _, nv := range all {
		if _, ok := byName[nv.Name]; !ok {
			order = append(order, nv.Name)
		}
		byName[nv.Name] = append(byName[nv.Name], nv.Version)
	}

	var out bytes.Buffer
	for _, line := range strings.SplitAfter(string(body), "\n") {
		if line == "" {
			continue
		}
		name, _, _ := strings.Cut(line, " ")
		if _, shadowed := byName[name]; shadowed {
			continue
		}
		out.WriteString(line)
		if !strings.HasSuffix(line, "\n") {
			out.WriteByte('\n')
		}
	}
	for _, name := range order {
		vs := byName[name]
		tokens := make([]string, len(vs))
		for i, v := range vs {
			tokens[i] = versionToken(v)
			if v.Yanked {
				tokens[i] = "-" + tokens[i]
			}
		}
		sum := md5.Sum(infoBody(vs)) //nolint:gosec // see the crypto/md5 import comment
		fmt.Fprintf(&out, "%s %s %s\n", name, strings.Join(tokens, ","), hex.EncodeToString(sum[:]))
	}
	return out.Bytes(), nil
}

// ServeGemFile serves a published .gem, reporting false if the tenant
// hasn't published one by this filename. A yanked version 404s, as on
// rubygems.org.
func (e *Handler) ServeGemFile(c *gin.Context, principal auth.Principal, filename string) bool {
	ctx := c.Request.Context()
	nv, err := e.Store.GetByFilename(ctx, principal.TenantID, filename)
	switch {
	case err == nil:
	case errors.Is(err, rubygemspackage.ErrNotFound):
		return false
	default:
		slog.WarnContext(ctx, "rubygems published-gem lookup failed", "filename", filename, "err", err)
		return false
	}
	if nv.Yanked {
		c.String(http.StatusNotFound, "gem has been yanked")
		return true
	}

	rc, err := e.Gateway.GetDirect(ctx, principal, storageArtifact(nv.Name, nv.Version))
	if err != nil {
		c.String(http.StatusNotFound, "gem not found")
		return true
	}
	defer func() { _ = rc.Close() }()

	n, copyErr := io.Copy(c.Writer, rc)
	if copyErr != nil {
		slog.WarnContext(ctx, "rubygems published gem copy interrupted", "filename", filename, "err", copyErr)
	}
	if err := e.Usage.RecordRequest(ctx, principal.TenantID, rubygemsPublishedEcosystem, n, true); err != nil {
		slog.WarnContext(ctx, "usage record failed", "err", err)
	}
	return true
}

func storageArtifact(name string, v rubygemspackage.Version) registry.Artifact {
	return registry.Artifact{Ecosystem: rubygemsPublishedEcosystem, Name: name, Version: versionToken(v), Path: v.Filename(name)}
}

// HandlePush serves `gem push` — POST /api/v1/gems, body is the raw .gem.
// Name/version/platform/dependencies are read from the gem's own
// metadata; checksums are always computed here from the actual bytes.
//
// @Summary		gem push
// @Tags			rubygems
// @Security		ApiKeyAuth
// @Success		200	{string}	string	"Successfully registered gem"
// @Failure		400	{string}	string	"invalid gem"
// @Failure		403	{string}	string	"not licensed"
// @Failure		409	{string}	string	"version already published"
// @Router			/rubygems/api/v1/gems [post]
func (e *Handler) HandlePush(c *gin.Context) {
	if !e.requireHostedLicensed(c) {
		return
	}

	body, err := io.ReadAll(io.LimitReader(c.Request.Body, maxGemBytes+1))
	if err != nil {
		c.String(http.StatusBadRequest, "read body: "+err.Error())
		return
	}
	if len(body) > maxGemBytes {
		c.String(http.StatusRequestEntityTooLarge, "gem too large")
		return
	}

	name, v, err := parseGem(body)
	if err != nil {
		c.String(http.StatusBadRequest, "invalid gem: "+err.Error())
		return
	}
	if !gemNamePattern.MatchString(name) || registry.HasPathTraversalSegment(name) ||
		registry.HasPathTraversalSegment(v.Version) || registry.HasPathTraversalSegment(v.Platform) {
		c.String(http.StatusBadRequest, "invalid gem name, version, or platform")
		return
	}

	sum := sha256.Sum256(body)
	v.ContentDigest = hex.EncodeToString(sum[:])
	v.SizeBytes = int64(len(body))

	principal := api.PrincipalFrom(c)
	art := storageArtifact(name, v)
	// The version row is the claim: the .gem is written only
	// once it's held, so a duplicate or a concurrent loser gets 409 before
	// touching storage and nothing here ever deletes a key another push owns.
	// PutFromBytes overwrites any orphan of an earlier failed attempt and
	// records the catalog row the console's package-detail page reads.
	storeGem := func(ctx context.Context) error {
		return e.Gateway.PutFromBytes(ctx, principal, art, body)
	}
	if err := e.Store.PutVersion(c.Request.Context(), principal.TenantID, name, v, storeGem); err != nil {
		if errors.Is(err, rubygemspackage.ErrVersionExists) {
			c.String(http.StatusConflict, "Repushing of gem versions is not allowed.")
			return
		}
		if api.IsBucketNotConfigured(err) {
			c.String(api.BucketNotConfiguredStatus, api.BucketNotConfiguredMessage)
			return
		}
		slog.WarnContext(c.Request.Context(), "rubygems push failed", "name", name, "err", err)
		c.String(http.StatusBadGateway, "push failed")
		return
	}
	c.String(http.StatusOK, "Successfully registered gem: %s (%s)", name, v.Version)
}

// HandleYank serves `gem yank` — DELETE /api/v1/gems/yank
// (gem_name, version, optional platform).
func (e *Handler) HandleYank(c *gin.Context) { e.setYanked(c, true) }

// HandleUnyank serves PUT /api/v1/gems/unyank. No current `gem` client calls it (un-yank was removed from the client), so it is only reachable directly.
func (e *Handler) HandleUnyank(c *gin.Context) { e.setYanked(c, false) }

// setYanked is never license-gated: yank is how a gem client takes a version
// out of service, so a lapsed organization can still do it.
func (e *Handler) setYanked(c *gin.Context, yanked bool) {
	params := requestParams(c)
	name, version, platform := params.Get("gem_name"), params.Get("version"), params.Get("platform")
	if name == "" || version == "" {
		c.String(http.StatusBadRequest, "gem_name and version are required")
		return
	}
	if platform == "" {
		platform = "ruby"
	}
	err := e.Store.SetYanked(c.Request.Context(), api.PrincipalFrom(c).TenantID, name, version, platform, yanked)
	if errors.Is(err, rubygemspackage.ErrNotFound) {
		c.String(http.StatusNotFound, "no such published version")
		return
	}
	if err != nil {
		slog.WarnContext(c.Request.Context(), "rubygems yank failed", "name", name, "err", err)
		c.String(http.StatusBadGateway, "yank failed")
		return
	}
	c.String(http.StatusOK, "Successfully updated gem: %s (%s)", name, version)
}

// requestParams merges URL query and form-encoded body params. `gem yank`
// sends its params in a DELETE body, which net/http's ParseForm ignores
// for DELETE, so the body is parsed by hand.
func requestParams(c *gin.Context) url.Values {
	params := c.Request.URL.Query()
	if c.Request.Body == nil {
		return params
	}
	body, err := io.ReadAll(io.LimitReader(c.Request.Body, 1<<20))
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

// gemSpec is the subset of a gem's metadata.gz (a YAML-serialized
// Gem::Specification) kurra reads. yaml.v3 — unlike goccy/go-yaml —
// tolerates Ruby's "!ruby/object:..." tags.
type gemSpec struct {
	Name     string `yaml:"name"`
	Version  tagged `yaml:"version"`
	Platform string `yaml:"platform"`
	Deps     []struct {
		Name        string `yaml:"name"`
		Requirement tagged `yaml:"requirement"`
		Type        string `yaml:"type"`
	} `yaml:"dependencies"`
	RubyVersion tagged `yaml:"required_ruby_version"`
}

// tagged covers Gem::Version ({version: "1.0.0"}) and Gem::Requirement
// ({requirements: [[">=", {version: "2.7"}], ...]}).
type tagged struct {
	Version      any     `yaml:"version"`
	Requirements [][]any `yaml:"requirements"`
}

func (t tagged) requirement() string {
	var parts []string
	for _, r := range t.Requirements {
		if len(r) != 2 {
			continue
		}
		v := ""
		if m, ok := r[1].(map[string]any); ok {
			v = fmt.Sprint(m["version"])
		}
		parts = append(parts, fmt.Sprintf("%v %s", r[0], v))
	}
	return strings.Join(parts, "&")
}

// parseGem reads name/version/platform/deps out of a .gem (an
// uncompressed tar holding metadata.gz and data.tar.gz).
func parseGem(gem []byte) (string, rubygemspackage.Version, error) {
	tr := tar.NewReader(bytes.NewReader(gem))
	var metadata []byte
	sawData := false
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return "", rubygemspackage.Version{}, fmt.Errorf("read gem archive: %w", err)
		}
		switch hdr.Name {
		case "metadata.gz":
			zr, err := gzip.NewReader(tr)
			if err != nil {
				return "", rubygemspackage.Version{}, fmt.Errorf("open metadata.gz: %w", err)
			}
			metadata, err = io.ReadAll(io.LimitReader(zr, 4<<20))
			_ = zr.Close()
			if err != nil {
				return "", rubygemspackage.Version{}, fmt.Errorf("read metadata.gz: %w", err)
			}
		case "data.tar.gz":
			sawData = true
		}
	}
	if metadata == nil || !sawData {
		return "", rubygemspackage.Version{}, errors.New("missing metadata.gz or data.tar.gz")
	}

	var spec gemSpec
	if err := yaml.Unmarshal(metadata, &spec); err != nil {
		return "", rubygemspackage.Version{}, fmt.Errorf("parse gem metadata: %w", err)
	}
	version := fmt.Sprint(spec.Version.Version)
	if spec.Name == "" || spec.Version.Version == nil || version == "" {
		return "", rubygemspackage.Version{}, errors.New("gem metadata missing name or version")
	}
	platform := spec.Platform
	if platform == "" {
		platform = "ruby"
	}

	v := rubygemspackage.Version{Version: version, Platform: platform, RubyVersion: spec.RubyVersion.requirement()}
	if v.RubyVersion == ">= 0" {
		v.RubyVersion = ""
	}
	for _, d := range spec.Deps {
		if d.Type != ":runtime" {
			continue
		}
		v.Dependencies = append(v.Dependencies, rubygemspackage.Dependency{Name: d.Name, Requirements: d.Requirement.requirement()})
	}
	return spec.Name, v, nil
}
