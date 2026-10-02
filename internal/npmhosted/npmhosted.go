// Package npmhosted serves the npm registries of kind hosted: kurra is the
// origin for what is published to them, and a miss is a 404, never a fetch
// from a public registry. See kurra's docs/npm/README.md. Handler satisfies
// api.NpmHosted.
package npmhosted

import (
	"context"
	"crypto/sha1" //nolint:gosec // npm's own legacy dist.shasum convention, not used for anything security-sensitive
	"crypto/sha256"
	"crypto/sha512"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"net/http"
	"net/url"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/config"
	"github.com/kurra-dev/kurra/internal/entitlement"
	"github.com/kurra-dev/kurra/internal/npmpackage"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/tombstones"
	"github.com/kurra-dev/kurra/internal/usage"
)

// npmPublishedEcosystem is the ecosystem name published tarballs carry in
// the catalog, usage and provenance records, distinct from the mirror's
// "npm".
const npmPublishedEcosystem = "npm-published"

// npmFakeRev is the "_rev" kurra returns for every published-package
// packument. Real (historically CouchDB-backed) npm registries use this
// as an optimistic-concurrency token; kurra doesn't implement that —
// a client only needs to see *some* _rev to round-trip through
// unpublish/deprecate, which send back whatever value they last read
// without kurra validating it matches anything. Documented
// simplification, not a bug: see docs/npm/README.md.
const npmFakeRev = "1-kurra"

// ProvenanceIngester verifies and records a build-provenance bundle for a
// published artifact. digest is "<algorithm>:<hex>" of the stored bytes.
type ProvenanceIngester interface {
	IngestProvenance(ctx context.Context, tenantID, ecosystem, name, digest string, evidence []byte) error
}

// Handler serves hosted npm registries from a Store, a
// Gateway (for tarball storage) and Usage (for metering).
type Handler struct {
	Store   npmpackage.Store
	Gateway *cache.Gateway
	Usage   usage.Store
	// Entitlement gates publish, deprecate and dist-tag writes behind
	// entitlement.FeatureHostedRegistry — see requireHostedLicensed.
	// Required: a nil Entitlement is a caller bug, not "unlicensed."
	Entitlement entitlement.Checker
	// Provenance recognizes and verifies a real `npm publish --provenance`
	// bundle when one arrives inline in the publish payload's
	// `_attachments` map. nil just means bundle recognition is skipped;
	// publish succeeds either way.
	Provenance ProvenanceIngester
	// MaxPublishBytes caps a published tarball's decoded size; 0 means
	// config.DefaultNpmMaxPublishBytes.
	MaxPublishBytes int64
	// BaseURL is the instance's public base URL (KURRA_BASE_URL); the
	// tarball URLs in a packument are built on it.
	BaseURL string
}

const (
	// npmMetadataAllowance is the publish body's room for the packument
	// and provenance bundle on top of the base64 tarball. UNVERIFIED.
	npmMetadataAllowance int64 = 16 << 20
	// npmDistTagMaxBytes bounds `npm dist-tag add`'s bare JSON version string.
	npmDistTagMaxBytes int64 = 4 << 10
)

func (e *Handler) maxTarballBytes() int64 {
	if e.MaxPublishBytes > 0 {
		return e.MaxPublishBytes
	}
	return config.DefaultNpmMaxPublishBytes
}

// maxBodyBytes is the base64-encoded tarball limit plus npmMetadataAllowance.
func (e *Handler) maxBodyBytes() int64 {
	return int64(base64.StdEncoding.EncodedLen(int(e.maxTarballBytes()))) + npmMetadataAllowance
}

// readBoundedBody reads the request body up to limit, writing 413 (or 400)
// and returning false when it can't.
func readBoundedBody(c *gin.Context, limit int64) ([]byte, bool) {
	body, err := registry.ReadAllBounded(c.Request.Body, c.Request.ContentLength, limit)
	if errors.Is(err, registry.ErrTooLarge) {
		npmTooLarge(c, fmt.Sprintf("request body exceeds %d bytes", limit))
		return nil, false
	}
	if err != nil {
		c.String(http.StatusBadRequest, "read body: %v", err)
		return nil, false
	}
	return body, true
}

// npmTooLarge writes 413 in the registry's {"error": ...} shape, which the
// npm CLI appends to its error message.
func npmTooLarge(c *gin.Context, msg string) {
	c.JSON(http.StatusRequestEntityTooLarge, gin.H{"error": msg})
}

var _ api.NpmHosted = (*Handler)(nil)

// HostedNames implements api.NpmHosted.
func (e *Handler) HostedNames(ctx context.Context, tenantID string, names []string) (map[string]bool, error) {
	return e.Store.HostedNames(ctx, tenantID, names)
}

// requireHostedLicensed reports whether the calling principal's
// organization is licensed for entitlement.FeatureHostedRegistry, writing
// a 403 in the registry's {"error": ...} shape (which the npm CLI prints)
// plus the API's quota_exceeded code, and returning false if not. Called
// only for publish, deprecate and dist-tag writes. Reads and unpublish
// stay ungated so a lapsed organization's packages keep serving and can
// still be removed.
func (e *Handler) requireHostedLicensed(c *gin.Context) bool {
	orgID := api.PrincipalFrom(c).OrganizationID
	licensed, err := e.Entitlement.HasFeature(c.Request.Context(), orgID, entitlement.FeatureHostedRegistry)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "entitlement lookup failed"})
		return false
	}
	if !licensed {
		c.JSON(http.StatusForbidden, gin.H{
			"error": "the license does not include hosted registries; existing packages stay readable and can be unpublished",
			"code":  api.CodeQuotaExceeded,
		})
		return false
	}
	return true
}

// notFound writes a 404 in the registry's {"error": ...} shape.
func notFound(c *gin.Context, message string) {
	c.JSON(http.StatusNotFound, gin.H{"error": message})
}

// lookupFailed writes a 500 for a store error; it never falls back to a
// mirror.
func lookupFailed(c *gin.Context, name string, err error) {
	slog.WarnContext(c.Request.Context(), "npm hosted package lookup failed", "name", name, "err", err)
	c.JSON(http.StatusInternalServerError, gin.H{"error": "lookup failed"})
}

// objectKey is where a tarball lives in the tenant's bucket: under the
// registry's storage prefix, so purging the registry deletes it.
func objectKey(reg registries.Registry, name, file string) string {
	return registries.StoragePrefix(reg.ID) + "npm/" + name + "/" + file
}

// tarballArtifact is the gateway artifact for a published tarball.
func tarballArtifact(reg registries.Registry, name, file string) registry.Artifact {
	return registry.Artifact{Ecosystem: npmPublishedEcosystem, Name: name, Path: file, StorageKey: objectKey(reg, name, file)}
}

// ServeTarball serves name's tarball from the hosted registry reg. A miss
// is a 404; it never reaches an upstream.
func (e *Handler) ServeTarball(c *gin.Context, reg registries.Registry, name, tarball string) {
	ctx := c.Request.Context()
	principal := api.PrincipalFrom(c)

	_, err := e.Store.GetPackage(ctx, reg.TenantID, reg.ID, name)
	switch {
	case errors.Is(err, npmpackage.ErrNotFound):
		notFound(c, "Not found")
		return
	case err != nil:
		lookupFailed(c, name, err)
		return
	}
	rc, err := e.Gateway.GetDirect(ctx, principal, tarballArtifact(reg, name, tarball))
	if err != nil {
		notFound(c, "tarball not found")
		return
	}
	defer func() { _ = rc.Close() }()

	n, copyErr := io.Copy(c.Writer, rc)
	if copyErr != nil {
		slog.WarnContext(ctx, "npm published tarball copy interrupted", "name", name, "err", copyErr)
	}
	if err := e.Usage.RecordRequest(ctx, reg.TenantID, npmPublishedEcosystem, n, true); err != nil {
		slog.WarnContext(ctx, "usage record failed", "err", err)
	}
}

// ServeMetadata serves name's packument from the hosted registry reg.
func (e *Handler) ServeMetadata(c *gin.Context, reg registries.Registry, name string) {
	pkg, err := e.Store.GetPackage(c.Request.Context(), reg.TenantID, reg.ID, name)
	switch {
	case errors.Is(err, npmpackage.ErrNotFound):
		notFound(c, "Not found")
	case err != nil:
		lookupFailed(c, name, err)
	default:
		e.servePackument(c, reg, pkg)
	}
}

// ServeDistTagsList serves `npm dist-tag ls` (GET
// -/package/{pkg}/dist-tags) for a package of the hosted registry reg.
func (e *Handler) ServeDistTagsList(c *gin.Context, reg registries.Registry, name string) {
	pkg, err := e.Store.GetPackage(c.Request.Context(), reg.TenantID, reg.ID, name)
	switch {
	case errors.Is(err, npmpackage.ErrNotFound):
		notFound(c, "package not found")
		return
	case err != nil:
		lookupFailed(c, name, err)
		return
	}
	tags := pkg.DistTags
	if tags == nil {
		tags = map[string]string{}
	}
	c.JSON(http.StatusOK, tags)
}

// servePackument builds and serves the npm packument for a package of the
// hosted registry reg, from npmpackage rather than fetched from anywhere.
func (e *Handler) servePackument(c *gin.Context, reg registries.Registry, pkg npmpackage.Package) {
	versions, err := e.Store.ListVersions(c.Request.Context(), reg.TenantID, reg.ID, pkg.Name)
	if err != nil {
		lookupFailed(c, pkg.Name, err)
		return
	}

	base := api.RegistryPublicURL(c, e.BaseURL, reg)
	versionsDoc := make(map[string]any, len(versions))
	for _, v := range versions {
		manifest := maps.Clone(v.Manifest)
		if manifest == nil {
			manifest = map[string]any{}
		}
		manifest["name"] = pkg.Name
		manifest["version"] = v.Version
		manifest["_id"] = pkg.Name + "@" + v.Version
		manifest["dist"] = npmDistObject(base, pkg.Name, v.Version, v)
		if v.Deprecated != "" {
			manifest["deprecated"] = v.Deprecated
		} else {
			delete(manifest, "deprecated")
		}
		versionsDoc[v.Version] = manifest
	}

	distTags := pkg.DistTags
	if distTags == nil {
		distTags = map[string]string{}
	}

	c.JSON(http.StatusOK, gin.H{
		"_id":       pkg.Name,
		"name":      pkg.Name,
		"dist-tags": distTags,
		"versions":  versionsDoc,
		"_rev":      npmFakeRev,
	})
}

// npmDistObject builds a published version's "dist" object — always
// server-derived from the actual stored tarball bytes (see
// npmpackage.Version's doc comment), never the client-declared values a
// publish payload sent.
func npmDistObject(registryURL, name, version string, v npmpackage.Version) map[string]any {
	return map[string]any{
		"shasum":    v.Shasum,
		"integrity": v.Integrity,
		"tarball":   registryURL + "/" + name + "/-/" + npmTarballFilename(name, version),
	}
}

// npmTarballFilename mirrors registry.npmjs.org's own convention: the
// scope, if any, is dropped from the filename itself (only the URL path
// carries it) — "@myorg/foo" version "1.0.0" is "foo-1.0.0.tgz".
func npmTarballFilename(name, version string) string {
	base := name
	if i := strings.LastIndex(name, "/"); i >= 0 {
		base = name[i+1:]
	}
	return base + "-" + version + ".tgz"
}

// npmPublishPayload is the wire shape a real `npm publish`/`npm
// deprecate` PUT sends — see HandlePublish's doc comment for how the two
// are told apart.
type npmPublishPayload struct {
	Name        string                    `json:"name"`
	DistTags    map[string]string         `json:"dist-tags"`
	Versions    map[string]map[string]any `json:"versions"`
	Attachments map[string]struct {
		ContentType string `json:"content_type"`
		Data        string `json:"data"`
	} `json:"_attachments"`
}

// HandlePublish serves the write side of a package name path: `npm
// publish`/`npm deprecate` (both PUT the whole doc) or `npm dist-tag add`
// (PUT to -/package/{name}/dist-tags/{tag}).
//
// @Summary		npm publish / deprecate / dist-tag add
// @Description	PUT /{pkg}: npm publish (a payload with a new tarball attachment) or
// @Description	npm deprecate (a payload with no new attachment, modifying an existing
// @Description	version's "deprecated" field). PUT /-/package/{pkg}/dist-tags/{tag}: npm
// @Description	dist-tag add, body is the target version as a bare JSON string.
// @Tags			npm
// @Security		BearerAuth
// @Param			slug	path	string	true	"Registry slug"
// @Param			pkg	path	string	true	"Package name (percent-encoded if scoped), or -/package/name/dist-tags/tag"
// @Success		201	{object}	object	"{ok, id, rev}"
// @Failure		403	{string}	string	"read-only token, or the license does not include hosted registries (JSON error with code quota_exceeded)"
// @Failure		409	{string}	string	"version already published"
// @Failure		405	{object}	object	"the registry is a mirror"
// @Router			/npm/{slug}/{pkg} [put]
func (e *Handler) HandlePublish(c *gin.Context) {
	pkgPath := strings.TrimPrefix(c.Param("pkg"), "/")
	principal := api.PrincipalFrom(c)
	reg := api.RegistryFrom(c)

	if name, tag, ok := parseNpmDistTagsPath(pkgPath); ok {
		if tag == "" {
			c.String(http.StatusBadRequest, "missing dist-tag name")
			return
		}
		if !e.requireHostedLicensed(c) {
			return
		}
		e.setNpmDistTag(c, reg, name, tag)
		return
	}

	body, ok := readBoundedBody(c, e.maxBodyBytes())
	if !ok {
		return
	}
	var payload npmPublishPayload
	if err := json.Unmarshal(body, &payload); err != nil {
		c.String(http.StatusBadRequest, "invalid publish payload: %v", err)
		return
	}

	// `npm unpublish <pkg>@<version>` on a package with other versions
	// remaining doesn't DELETE — it PUTs to the *package's* -rev path
	// (not .../<version>/-rev/..., even though it's removing one specific
	// version) with the full packument minus that version, verified live
	// against a real `npm unpublish`. HandleDelete's DELETE only ever
	// arrives for "remove the last/only version", which npm CLI sends
	// once nothing remains to omit from the payload.
	if name, _, ok := parseNpmUnpublishPath(pkgPath); ok {
		if registry.HasPathTraversalSegment(name) {
			c.String(http.StatusBadRequest, "invalid package name")
			return
		}
		e.unpublishViaPublishPayload(c, principal, reg, name, payload)
		return
	}

	name, err := url.PathUnescape(pkgPath)
	if err != nil {
		c.String(http.StatusBadRequest, "malformed package name")
		return
	}
	if registry.HasPathTraversalSegment(name) {
		c.String(http.StatusBadRequest, "invalid package name")
		return
	}
	if payload.Name != "" && payload.Name != name {
		c.String(http.StatusBadRequest, "payload name %q does not match package %q", payload.Name, name)
		return
	}

	if !e.requireHostedLicensed(c) {
		return
	}
	if len(payload.Attachments) == 0 {
		e.deprecateFromPublishPayload(c, reg, name, payload)
		return
	}
	e.publishNewVersion(c, principal, reg, name, payload)
}

// HandleDelete serves `npm unpublish` of a package's last remaining
// version (DELETE {pkg}/-rev/{rev} — see HandlePublish's doc comment for
// the other, more common shape) and `npm dist-tag rm` (DELETE
// -/package/{pkg}/dist-tags/{tag}).
//
// @Summary		npm unpublish / dist-tag rm
// @Tags			npm
// @Security		BearerAuth
// @Param			slug	path	string	true	"Registry slug"
// @Param			pkg	path	string	true	"name/-rev/rev, name/version/-rev/rev, or -/package/name/dist-tags/tag"
// @Success		200	{object}	object	"{ok}"
// @Failure		403	{string}	string	"read-only token, or (dist-tag rm only) the license does not include hosted registries"
// @Failure		404	{string}	string	"not found"
// @Failure		405	{object}	object	"the registry is a mirror"
// @Router			/npm/{slug}/{pkg} [delete]
func (e *Handler) HandleDelete(c *gin.Context) {
	pkgPath := strings.TrimPrefix(c.Param("pkg"), "/")
	principal := api.PrincipalFrom(c)
	reg := api.RegistryFrom(c)

	if name, tag, ok := parseNpmDistTagsPath(pkgPath); ok {
		if tag == "" {
			c.String(http.StatusBadRequest, "missing dist-tag name")
			return
		}
		if !e.requireHostedLicensed(c) {
			return
		}
		e.deleteNpmDistTag(c, reg, name, tag)
		return
	}

	// `npm unpublish` also DELETEs the removed version's own tarball
	// attachment path directly, as a follow-up to the version-removal PUT
	// (HandlePublish) or whole-package DELETE below. The version (and its
	// tarball) are already gone by the time this arrives, so it's just
	// acknowledged.
	if isNpmUnpublishAttachmentPath(pkgPath) {
		c.JSON(http.StatusOK, gin.H{"ok": true})
		return
	}

	name, version, ok := parseNpmUnpublishPath(pkgPath)
	if !ok {
		c.String(http.StatusBadRequest, "malformed unpublish path")
		return
	}
	e.unpublishNpm(c, principal, reg, name, version)
}

// parseNpmDistTagsPath parses "-/package/<name>/dist-tags[/<tag>]" into
// (name, tag, true) — tag is "" for the list/add-target-unspecified form.
// name is percent-decoded: a scoped package's "/" is encoded by real npm
// tooling here to keep the name one path segment, distinct from what
// follows it. kurra's own OSS npm.go has an identical copy for its GET
// dispatch — small, self-contained, and route-shape logic naturally
// belongs wherever the route is registered, so it's not worth an export
// just to deduplicate roughly a dozen lines.
func parseNpmDistTagsPath(pkgPath string) (name, tag string, ok bool) {
	rest, ok := strings.CutPrefix(pkgPath, "-/package/")
	if !ok {
		return "", "", false
	}
	encodedName, tagPart, found := strings.Cut(rest, "/dist-tags")
	if !found || encodedName == "" {
		return "", "", false
	}
	decoded, err := url.PathUnescape(encodedName)
	if err != nil {
		return "", "", false
	}
	return decoded, strings.TrimPrefix(tagPart, "/"), true
}

// parseNpmUnpublishPath parses "<name>/-rev/<rev>" (whole-package
// unpublish) or "<name>/<version>/-rev/<rev>" (single-version unpublish).
// name is percent-decoded — see parseNpmDistTagsPath.
func parseNpmUnpublishPath(pkgPath string) (name, version string, ok bool) {
	segments := strings.Split(pkgPath, "/")
	// The router hands over the decoded path, so a scoped name arrives as
	// two segments ("@scope/name").
	nameSegments := 1
	if strings.HasPrefix(segments[0], "@") {
		nameSegments = 2
	}
	if len(segments) < nameSegments+2 {
		return "", "", false
	}
	rest := segments[nameSegments:]
	switch {
	case len(rest) == 2 && rest[0] == "-rev":
		// whole-package unpublish; version stays ""
	case len(rest) == 3 && rest[1] == "-rev":
		version = rest[0]
	default:
		return "", "", false
	}
	decoded, err := url.PathUnescape(strings.Join(segments[:nameSegments], "/"))
	if err != nil {
		return "", "", false
	}
	return decoded, version, true
}

// isNpmUnpublishAttachmentPath reports whether pkgPath is
// "<name>/-/<file>/-rev/<rev>" — see HandleDelete's doc comment.
func isNpmUnpublishAttachmentPath(pkgPath string) bool {
	name, tail, found := strings.Cut(pkgPath, "/-/")
	if !found || name == "" {
		return false
	}
	segments := strings.Split(tail, "/")
	return len(segments) == 3 && segments[1] == "-rev"
}

// publishNewVersion handles `npm publish`'s wire shape — a payload
// carrying exactly one new version and one tarball attachment. Called
// once HandlePublish has already ruled out dist-tag, unpublish, and
// deprecate shapes for this same PUT-to-a-package-name-path payload.
func (e *Handler) publishNewVersion(c *gin.Context, principal auth.Principal, reg registries.Registry, name string, payload npmPublishPayload) {
	ctx := c.Request.Context()

	if len(payload.Versions) != 1 {
		c.String(http.StatusBadRequest, "expected exactly one version in a publish payload, got %d", len(payload.Versions))
		return
	}
	var versionStr string
	var manifest map[string]any
	for k, v := range payload.Versions {
		versionStr, manifest = k, v
	}
	if versionStr == "" {
		c.String(http.StatusBadRequest, "missing version")
		return
	}
	if registry.HasPathTraversalSegment(versionStr) {
		c.String(http.StatusBadRequest, "invalid version")
		return
	}
	versionKey, err := tombstones.CanonicalVersion(registries.NPM, versionStr)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": fmt.Sprintf("invalid version %q: it must be a semantic version", versionStr)})
		return
	}

	// A real `npm publish --provenance` sends *two* attachments: the
	// tarball, and a "<name>-<version>.sigstore" entry carrying the
	// Sigstore bundle (confirmed against libnpmpublish's actual publish.js
	// — not assumed) — so this can no longer require exactly one. The
	// tarball is whichever attachment key does *not* end in ".sigstore";
	// anything else with that suffix is provenance evidence, handled
	// after the tarball itself is stored below. More than one non-.sigstore
	// attachment, or more than one .sigstore attachment, is rejected —
	// real npm tooling never sends either.
	if len(payload.Attachments) == 0 || len(payload.Attachments) > 2 {
		c.String(http.StatusBadRequest, "expected one or two attachments (tarball, optionally plus a provenance bundle), got %d", len(payload.Attachments))
		return
	}
	var tarballData, provenanceData string
	haveTarball, haveProvenance := false, false
	for filename, a := range payload.Attachments {
		if strings.HasSuffix(filename, ".sigstore") {
			if haveProvenance {
				c.String(http.StatusBadRequest, "more than one provenance bundle attachment")
				return
			}
			provenanceData, haveProvenance = a.Data, true
			continue
		}
		if haveTarball {
			c.String(http.StatusBadRequest, "more than one tarball attachment")
			return
		}
		tarballData, haveTarball = a.Data, true
	}
	if !haveTarball {
		c.String(http.StatusBadRequest, "missing tarball attachment")
		return
	}
	// Bound the decoded size before allocating it; DecodedLen may overcount
	// by up to two padding bytes, so the exact check follows the decode.
	maxTarball := e.maxTarballBytes()
	tooLarge := fmt.Sprintf("tarball exceeds %d bytes", maxTarball)
	if int64(base64.StdEncoding.DecodedLen(len(tarballData))) > maxTarball+2 {
		npmTooLarge(c, tooLarge)
		return
	}
	tarballBytes := make([]byte, base64.StdEncoding.DecodedLen(len(tarballData)))
	n, err := io.ReadFull(base64.NewDecoder(base64.StdEncoding, strings.NewReader(tarballData)), tarballBytes)
	if err != nil && !errors.Is(err, io.ErrUnexpectedEOF) && !errors.Is(err, io.EOF) {
		c.String(http.StatusBadRequest, "invalid tarball attachment: %v", err)
		return
	}
	if int64(n) > maxTarball {
		npmTooLarge(c, tooLarge)
		return
	}
	tarballBytes = tarballBytes[:n]

	// dist is always server-derived below from the bytes actually stored
	// — never the client-declared shasum/tarball URL, so a manifest GET
	// can never be made to point npm install at bytes kurra never
	// verified.
	delete(manifest, "dist")

	sum256 := sha256.Sum256(tarballBytes)
	sum1 := sha1.Sum(tarballBytes) //nolint:gosec // see the crypto/sha1 import comment // nosemgrep: go.lang.security.audit.crypto.use_of_weak_crypto.use-of-sha1
	sum512 := sha512.Sum512(tarballBytes)

	art := tarballArtifact(reg, name, npmTarballFilename(name, versionStr))

	v := npmpackage.Version{
		Version:       versionStr,
		VersionKey:    versionKey,
		PublishedBy:   principal.UserID,
		Manifest:      manifest,
		ContentDigest: hex.EncodeToString(sum256[:]),
		Shasum:        hex.EncodeToString(sum1[:]),
		Integrity:     "sha512-" + base64.StdEncoding.EncodeToString(sum512[:]),
		SizeBytes:     int64(len(tarballBytes)),
	}
	// The version row is the claim: the tarball is written
	// only once it's held, so a duplicate gets 409 before touching storage
	// and nothing here ever deletes a key another publish owns.
	// PutFromBytes overwrites any orphan of an earlier failed attempt and
	// records the catalog row the console's package-detail page reads.
	storeTarball := func(ctx context.Context) error {
		return e.Gateway.PutFromBytes(ctx, principal, art, tarballBytes)
	}
	if _, _, err := e.Store.PublishVersion(ctx, reg.TenantID, reg.ID, name, v, storeTarball); err != nil {
		if errors.Is(err, npmpackage.ErrVersionExists) {
			c.String(http.StatusConflict, "cannot publish over the previously published version")
			return
		}
		if api.IsBucketNotConfigured(err) {
			c.String(api.BucketNotConfiguredStatus, api.BucketNotConfiguredMessage)
			return
		}
		slog.WarnContext(ctx, "npm publish failed", "name", name, "version", versionStr, "err", err)
		c.String(http.StatusBadGateway, "publish failed")
		return
	}

	// A provenance bundle, if one arrived, is verified after the tarball
	// is durably stored — never blocking the publish itself either way
	// (no policy-enforcement gate exists yet, matching
	// cache.Gateway.Scanner/Policy's "seam, not a hard gate" posture).
	// e.Provenance is nil when no ingester is wired, and recognition is
	// simply skipped then. Not base64-decoded: unlike the tarball attachment, npm's own
	// publish.js writes the bundle's `data` as a plain
	// JSON.stringify(...) string, confirmed against the real
	// libnpmpublish source, not assumed.
	if haveProvenance && e.Provenance != nil {
		digest := "sha512:" + hex.EncodeToString(sum512[:])
		if err := e.Provenance.IngestProvenance(ctx, principal.TenantID, npmPublishedEcosystem, name, digest, []byte(provenanceData)); err != nil {
			// A malformed bundle here is a real signal (someone attached
			// garbage), but still shouldn't fail an otherwise-successful
			// publish — logged, not surfaced to the client, same posture
			// as the usage-recording failures elsewhere in this file.
			slog.WarnContext(ctx, "npm publish: provenance ingestion failed", "name", name, "version", versionStr, "err", err)
		}
	}

	// Apply whatever dist-tags the payload asked for; npm CLI always
	// sends at least "latest" on a normal publish, but fall back to
	// setting it ourselves if a payload somehow didn't (defensive, not
	// load-bearing for real npm CLI traffic).
	tags := payload.DistTags
	if len(tags) == 0 {
		tags = map[string]string{"latest": versionStr}
	}
	for tag, tagVersion := range tags {
		if _, err := e.Store.SetDistTag(ctx, reg.TenantID, reg.ID, name, tag, tagVersion); err != nil {
			slog.WarnContext(ctx, "npm publish: set dist-tag failed", "name", name, "tag", tag, "err", err)
		}
	}

	c.JSON(http.StatusCreated, gin.H{"ok": true, "id": name, "rev": npmFakeRev})
}

// deprecateFromPublishPayload handles `npm deprecate`'s wire shape — see
// HandlePublish's doc comment for how it's told apart from a real
// publish. Applies every version's "deprecated" field (present = set
// that message; absent = clear it) from the payload.
func (e *Handler) deprecateFromPublishPayload(c *gin.Context, reg registries.Registry, name string, payload npmPublishPayload) {
	ctx := c.Request.Context()

	if len(payload.Versions) == 0 {
		c.String(http.StatusBadRequest, "no versions in payload")
		return
	}
	for versionStr, manifest := range payload.Versions {
		message, _ := manifest["deprecated"].(string)
		if err := e.Store.SetDeprecated(ctx, reg.TenantID, reg.ID, name, versionStr, message); err != nil {
			if errors.Is(err, npmpackage.ErrNotFound) {
				c.String(http.StatusNotFound, "version %s not found", versionStr)
				return
			}
			slog.WarnContext(ctx, "npm deprecate failed", "name", name, "version", versionStr, "err", err)
			c.String(http.StatusBadGateway, "deprecate failed")
			return
		}
	}
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

// setNpmDistTag handles `npm dist-tag add` — the body is the target
// version as a bare JSON string (e.g. `"1.0.0"`), matching real npm
// tooling's wire format for this endpoint.
func (e *Handler) setNpmDistTag(c *gin.Context, reg registries.Registry, name, tag string) {
	ctx := c.Request.Context()

	body, ok := readBoundedBody(c, npmDistTagMaxBytes)
	if !ok {
		return
	}
	var version string
	if err := json.Unmarshal(body, &version); err != nil || version == "" {
		c.String(http.StatusBadRequest, "expected the target version as a JSON string body")
		return
	}

	if _, err := e.Store.SetDistTag(ctx, reg.TenantID, reg.ID, name, tag, version); err != nil {
		if errors.Is(err, npmpackage.ErrNotFound) {
			c.String(http.StatusNotFound, fmt.Sprintf("%s@%s not found", name, version))
			return
		}
		slog.WarnContext(ctx, "npm set dist-tag failed", "name", name, "tag", tag, "err", err)
		c.String(http.StatusBadGateway, "set dist-tag failed")
		return
	}
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

func (e *Handler) deleteNpmDistTag(c *gin.Context, reg registries.Registry, name, tag string) {
	ctx := c.Request.Context()

	if _, err := e.Store.DeleteDistTag(ctx, reg.TenantID, reg.ID, name, tag); err != nil {
		if errors.Is(err, npmpackage.ErrNotFound) {
			c.String(http.StatusNotFound, "dist-tag not found")
			return
		}
		slog.WarnContext(ctx, "npm delete dist-tag failed", "name", name, "tag", tag, "err", err)
		c.String(http.StatusBadGateway, "delete dist-tag failed")
		return
	}
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

// unpublishNpm handles `npm unpublish` — version == "" unpublishes the
// whole package (every version), matching real npm's own "unpublishing
// the last version unpublishes the package" behavior for the single-
// version case too. Storage cleanup is best-effort: a package/version's
// DB rows are the source of truth for what's servable, so a tarball
// orphaned by a failed delete here is unreachable (not leaked as
// user-visible data) even if it isn't reclaimed — same posture as kurra's
// Helm GC paths.
func (e *Handler) unpublishNpm(c *gin.Context, principal auth.Principal, reg registries.Registry, name, version string) {
	ctx := c.Request.Context()

	if version == "" {
		versions, err := e.Store.ListVersions(ctx, reg.TenantID, reg.ID, name)
		if err != nil {
			if errors.Is(err, npmpackage.ErrNotFound) {
				c.String(http.StatusNotFound, "package not found")
				return
			}
			c.String(http.StatusInternalServerError, "lookup failed")
			return
		}
		if err := e.Store.UnpublishPackage(ctx, reg.TenantID, reg.ID, name); err != nil {
			if errors.Is(err, npmpackage.ErrNotFound) {
				c.String(http.StatusNotFound, "package not found")
				return
			}
			slog.WarnContext(ctx, "npm unpublish package failed", "name", name, "err", err)
			c.String(http.StatusBadGateway, "unpublish failed")
			return
		}
		for _, v := range versions {
			e.deleteNpmPublishedTarball(ctx, principal, reg, name, v.Version)
		}
		c.JSON(http.StatusOK, gin.H{"ok": true})
		return
	}

	if err := e.Store.UnpublishVersion(ctx, reg.TenantID, reg.ID, name, version); err != nil {
		if errors.Is(err, npmpackage.ErrNotFound) {
			c.String(http.StatusNotFound, "version not found")
			return
		}
		slog.WarnContext(ctx, "npm unpublish version failed", "name", name, "version", version, "err", err)
		c.String(http.StatusBadGateway, "unpublish failed")
		return
	}
	e.deleteNpmPublishedTarball(ctx, principal, reg, name, version)
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

// unpublishViaPublishPayload handles `npm unpublish <pkg>@<version>` when
// other versions remain published: real npm CLI doesn't DELETE that one
// version, it PUTs to the package's own -rev path with the full packument
// minus the version being removed. The one currently-published version
// absent from payload.Versions is unpublished; payload.DistTags is
// reapplied afterward, since npm CLI already repoints e.g. "latest"
// client-side away from a removed version before sending this.
func (e *Handler) unpublishViaPublishPayload(c *gin.Context, principal auth.Principal, reg registries.Registry, name string, payload npmPublishPayload) {
	ctx := c.Request.Context()

	existing, err := e.Store.ListVersions(ctx, reg.TenantID, reg.ID, name)
	if err != nil {
		if errors.Is(err, npmpackage.ErrNotFound) {
			c.String(http.StatusNotFound, "package not found")
			return
		}
		c.String(http.StatusInternalServerError, "lookup failed")
		return
	}

	var removed []string
	for _, v := range existing {
		if _, keep := payload.Versions[v.Version]; !keep {
			removed = append(removed, v.Version)
		}
	}
	// `npm owner add` PUTs only {_id,_rev,maintainers} here;
	// with no versions in the body that reads as "remove them all". Only
	// an unpublish of exactly one version is honoured.
	if len(payload.Versions) == 0 {
		c.JSON(http.StatusNotImplemented, gin.H{"error": "metadata-only updates (npm owner, access) are not supported on hosted registries; nothing was changed"})
		return
	}
	if len(removed) != 1 {
		c.JSON(http.StatusConflict, gin.H{"error": fmt.Sprintf("a -rev update must remove exactly one version, this one removes %d; nothing was changed", len(removed))})
		return
	}

	version := removed[0]
	if err := e.Store.UnpublishVersion(ctx, reg.TenantID, reg.ID, name, version); err != nil && !errors.Is(err, npmpackage.ErrNotFound) {
		slog.WarnContext(ctx, "npm unpublish (via publish payload) failed", "name", name, "version", version, "err", err)
		c.String(http.StatusBadGateway, "unpublish failed")
		return
	}
	e.deleteNpmPublishedTarball(ctx, principal, reg, name, version)

	for tag, version := range payload.DistTags {
		if _, err := e.Store.SetDistTag(ctx, reg.TenantID, reg.ID, name, tag, version); err != nil {
			slog.WarnContext(ctx, "npm unpublish: reapply dist-tag failed", "name", name, "tag", tag, "err", err)
		}
	}

	c.JSON(http.StatusOK, gin.H{"ok": true})
}

func (e *Handler) deleteNpmPublishedTarball(ctx context.Context, principal auth.Principal, reg registries.Registry, name, version string) {
	art := tarballArtifact(reg, name, npmTarballFilename(name, version))
	if err := e.Gateway.DeleteDirect(ctx, principal, art); err != nil {
		slog.WarnContext(ctx, "npm unpublish: delete tarball failed", "name", name, "version", version, "err", err)
	}
}
