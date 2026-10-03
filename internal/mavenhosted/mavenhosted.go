// Package mavenhosted serves the Maven registries of kind hosted: kurra is the
// origin for the artifacts deployed to them (not a mirror of repo1.maven.org),
// and a path a hosted registry does not have is a 404, never a fetch from an
// upstream. Handler satisfies api.MavenHosted. See docs/maven/README.md.
//
// A hosted registry serves the Maven 2 repository layout: GET and HEAD of
// files, their checksums and maven-metadata.xml (generated from what is
// deployed), and PUT of the same paths, which is what `mvn deploy` and Gradle's
// maven-publish do.
package mavenhosted

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/config"
	"github.com/kurra-dev/kurra/internal/entitlement"
	"github.com/kurra-dev/kurra/internal/mavenpackage"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/signingkeys"
	"github.com/kurra-dev/kurra/internal/usage"
)

// mavenPublishedEcosystem is the ecosystem name deployed files carry in the
// catalog and usage records, distinct from the mirror's "maven".
const mavenPublishedEcosystem = "maven-published"

// Defaults of the writer lease and the claim on a file being written. They
// are policy, not protocol: a lease only decides how long a crashed deploy
// keeps other principals out of its version.
const (
	defaultLeaseTTL   = time.Hour
	defaultClaimGrace = 15 * time.Minute
)

// Largest bodies of the small files: a checksum sidecar, a signature, a
// Sigstore bundle and maven-metadata.xml.
const (
	maxChecksumBytes int64 = 64 << 10
	maxSidecarBytes  int64 = 1 << 20
	maxMetadataBytes int64 = 1 << 20
)

// retryAfter is the Retry-After (seconds) of a deploy that found another
// deploy of the same file in flight.
const retryAfter = "5"

// ProvenanceIngester verifies and records a Sigstore bundle for a deployed
// file's digest. Implementations live outside this package so the open-source
// build needs no verifier.
type ProvenanceIngester interface {
	IngestProvenance(ctx context.Context, tenantID, ecosystem, name, digest string, evidence []byte) error
}

// Handler serves hosted Maven registries from a Store, a Gateway (for file
// storage) and Usage (for metering).
type Handler struct {
	Store   mavenpackage.Store
	Gateway *cache.Gateway
	Usage   usage.Store
	// Entitlement gates deploys behind entitlement.FeatureHostedRegistry;
	// see requireHostedLicensed. Reads and the admin removal are never
	// gated. Required: a nil Entitlement is a caller bug, not "unlicensed."
	Entitlement entitlement.Checker
	// SigningKeys supplies the public keys a registry's .asc files are
	// verified against. Nil means none are registered anywhere.
	SigningKeys signingkeys.Store
	// Provenance recognizes and verifies a real Maven Central
	// `.sigstore.json` sibling file when one is deployed next to its
	// content; see ingestSigstore. Nil skips recognition and the deploy
	// still succeeds.
	Provenance ProvenanceIngester
	// MaxDeployBytes caps one deployed file; 0 means
	// config.DefaultMavenMaxDeployBytes.
	MaxDeployBytes int64
	// LeaseTTL is how long a principal holds a staged version after its last
	// write; 0 means one hour. ClaimGrace is how long an unfinished claim on
	// a file blocks others; 0 means 15 minutes.
	LeaseTTL   time.Duration
	ClaimGrace time.Duration
}

func (e *Handler) maxDeployBytes() int64 {
	if e.MaxDeployBytes > 0 {
		return e.MaxDeployBytes
	}
	return config.DefaultMavenMaxDeployBytes
}

func (e *Handler) leaseTTL() time.Duration {
	if e.LeaseTTL > 0 {
		return e.LeaseTTL
	}
	return defaultLeaseTTL
}

func (e *Handler) claimGrace() time.Duration {
	if e.ClaimGrace > 0 {
		return e.ClaimGrace
	}
	return defaultClaimGrace
}

var _ api.MavenHosted = (*Handler)(nil)

// requireHostedLicensed answers 403 (a plain-text body, which is what Maven
// prints) and returns false when the organization has no hosted-registry
// license. Only deploys call it: reads and the admin removal stay open, so a
// lapsed organization keeps serving and can still remove what it deployed.
func (e *Handler) requireHostedLicensed(c *gin.Context) bool {
	orgID := api.PrincipalFrom(c).OrganizationID
	licensed, err := e.Entitlement.HasFeature(c.Request.Context(), orgID, entitlement.FeatureHostedRegistry)
	if err != nil {
		c.String(http.StatusInternalServerError, "entitlement lookup failed")
		return false
	}
	if !licensed {
		c.String(http.StatusForbidden, "hosted Maven publishing is not licensed for this organization")
		return false
	}
	return true
}

// principalKey identifies who deploys, for the writer lease: the token, else
// the session, else the user. Two pipelines that may deploy one version at the
// same time must use different tokens.
func principalKey(p auth.Principal) string {
	switch {
	case p.TokenID != "":
		return "token:" + p.TokenID
	case p.SessionID != "":
		return "session:" + p.SessionID
	case p.UserID != "":
		return "user:" + p.UserID
	}
	return "tenant:" + p.TenantID
}

// lookupFailed answers a store error with a 502 and never falls back to a
// mirror.
func lookupFailed(c *gin.Context, what string, err error) {
	slog.WarnContext(c.Request.Context(), "maven hosted lookup failed", "what", what, "err", err)
	c.String(http.StatusBadGateway, "lookup failed")
}

// blobArtifact is the gateway artifact for a deployed file: its key derives
// from the content digest, under the registry's storage prefix.
func blobArtifact(reg registries.Registry, groupID, artifactID, version, path, sha256Hex string) registry.Artifact {
	return registry.Artifact{
		Ecosystem:  mavenPublishedEcosystem,
		Name:       groupID + ":" + artifactID,
		Version:    version,
		Path:       path,
		StorageKey: mavenpackage.BlobKey(reg.ID, sha256Hex),
	}
}

// checksumOf returns the digest of f for a sidecar algorithm.
func checksumOf(f mavenpackage.File, algo string) string {
	switch algo {
	case "sha1":
		return f.SHA1
	case "md5":
		return f.MD5
	case "sha256":
		return f.ContentDigest
	case "sha512":
		return f.SHA512
	}
	return ""
}

// contentType guesses the media type of a deployed file from its extension.
func contentType(path string) string {
	switch {
	case strings.HasSuffix(path, ".jar"), strings.HasSuffix(path, ".war"), strings.HasSuffix(path, ".ear"):
		return "application/java-archive"
	case strings.HasSuffix(path, ".pom"), strings.HasSuffix(path, ".xml"):
		return "application/xml"
	case strings.HasSuffix(path, ".module"), strings.HasSuffix(path, ".json"):
		return "application/json"
	case strings.HasSuffix(path, ".asc"):
		return "application/pgp-signature"
	case strings.HasSuffix(path, ".zip"):
		return "application/zip"
	}
	return "application/octet-stream"
}

// setDigestHeaders adds the x-checksum headers Maven Resolver reads instead of
// fetching the sidecars, and a strong ETag.
func setDigestHeaders(c *gin.Context, sha1Hex, md5Hex, sha256Hex, sha512Hex string) {
	c.Header("x-checksum-sha1", sha1Hex)
	c.Header("x-checksum-md5", md5Hex)
	c.Header("x-checksum-sha256", sha256Hex)
	c.Header("x-checksum-sha512", sha512Hex)
	c.Header("ETag", `"`+sha256Hex+`"`)
}

// notModified answers 304 when the request's If-None-Match names the ETag.
func notModified(c *gin.Context, sha256Hex string) bool {
	for _, tag := range strings.Split(c.GetHeader("If-None-Match"), ",") {
		tag = strings.TrimPrefix(strings.TrimSpace(tag), "W/")
		if tag == `"`+sha256Hex+`"` {
			c.Status(http.StatusNotModified)
			c.Writer.WriteHeaderNow()
			return true
		}
	}
	return false
}

// ServeFile serves a GET or HEAD of path from the hosted registry reg: a
// deployed file, a checksum of one, or maven-metadata.xml. Anything the
// registry does not have, or has only staged, is a 404 and never reaches an
// upstream.
func (e *Handler) ServeFile(c *gin.Context, reg registries.Registry, path string) {
	p, err := mavenpackage.ParsePath(path)
	if err != nil {
		c.String(http.StatusBadRequest, "invalid maven path")
		return
	}
	switch p.Kind {
	case mavenpackage.PathMetadata:
		e.serveMetadata(c, reg, p)
	case mavenpackage.PathFile:
		e.serveStored(c, reg, p)
	default:
		c.String(http.StatusNotFound, "not found")
	}
}

func (e *Handler) serveStored(c *gin.Context, reg registries.Registry, p mavenpackage.Path) {
	ctx := c.Request.Context()
	v, f, err := e.Store.GetFile(ctx, reg.TenantID, reg.ID, p.GroupID, p.ArtifactID, p.Version, p.FilePath)
	switch {
	case errors.Is(err, mavenpackage.ErrNotFound):
		c.String(http.StatusNotFound, "file not found")
		return
	case err != nil:
		lookupFailed(c, "file "+p.FilePath, err)
		return
	case !f.Served(v):
		c.String(http.StatusNotFound, "file not found")
		return
	}

	setDigestHeaders(c, f.SHA1, f.MD5, f.ContentDigest, f.SHA512)
	if notModified(c, f.ContentDigest) {
		return
	}
	if p.Checksum != "" {
		body := checksumOf(f, p.Checksum)
		c.Header("Content-Type", "text/plain")
		c.Header("Content-Length", strconv.Itoa(len(body)))
		if c.Request.Method == http.MethodHead {
			c.Status(http.StatusOK)
			c.Writer.WriteHeaderNow()
			return
		}
		c.String(http.StatusOK, "%s", body)
		return
	}

	c.Header("Content-Type", contentType(p.Filename))
	c.Header("Content-Length", strconv.FormatInt(f.SizeBytes, 10))
	if c.Request.Method == http.MethodHead {
		c.Status(http.StatusOK)
		c.Writer.WriteHeaderNow()
		return
	}
	principal := api.PrincipalFrom(c)
	rc, err := e.Gateway.GetDirect(ctx, principal, blobArtifact(reg, p.GroupID, p.ArtifactID, v.Version, p.FilePath, f.ContentDigest))
	switch {
	case api.IsBucketNotConfigured(err):
		c.String(api.BucketNotConfiguredStatus, api.BucketNotConfiguredMessage)
		return
	case err != nil:
		// A ready file whose object cannot be read is damage or an outage,
		// not an absent file: a 404 would make Maven try the next repository.
		slog.WarnContext(ctx, "maven hosted file read failed", "path", p.FilePath, "err", err)
		c.String(http.StatusBadGateway, "file storage unavailable")
		return
	}
	defer func() { _ = rc.Close() }()

	n, copyErr := io.Copy(c.Writer, rc)
	if copyErr != nil {
		slog.WarnContext(ctx, "maven deployed file copy interrupted", "path", p.FilePath, "err", copyErr)
	}
	if err := e.Usage.RecordRequest(ctx, reg.TenantID, mavenPublishedEcosystem, n, true); err != nil {
		slog.WarnContext(ctx, "usage record failed", "err", err)
	}
}

// serveMetadata serves maven-metadata.xml, or a checksum of it, generated from
// the registry's ready versions: the version list of an artifact, the latest
// ready build of a snapshot, the plugin prefixes of a group, or the artifact
// and group documents merged where a path is both.
func (e *Handler) serveMetadata(c *gin.Context, reg registries.Registry, p mavenpackage.Path) {
	doc, ok, err := e.metadataFor(c.Request.Context(), reg, p.Dirs)
	switch {
	case err != nil:
		lookupFailed(c, "metadata "+strings.Join(p.Dirs, "/"), err)
		return
	case !ok:
		c.String(http.StatusNotFound, "metadata not found")
		return
	}
	g, err := newGenerated(doc)
	if err != nil {
		lookupFailed(c, "metadata encode", err)
		return
	}

	setDigestHeaders(c, g.sha1, g.md5, g.sha256, g.sha512)
	body, mediaType := g.body, "application/xml"
	if p.Checksum != "" {
		body, mediaType = []byte(g.checksum(p.Checksum)), "text/plain"
	}
	c.Header("Content-Type", mediaType)
	c.Header("Content-Length", strconv.Itoa(len(body)))
	if c.Request.Method == http.MethodHead {
		c.Status(http.StatusOK)
		c.Writer.WriteHeaderNow()
		return
	}
	c.Data(http.StatusOK, mediaType, body)
}

// metadataFor builds the document at the directory dirs (the path without
// maven-metadata.xml); ok is false when the registry has nothing there.
func (e *Handler) metadataFor(ctx context.Context, reg registries.Registry, dirs []string) (doc metadataDoc, ok bool, err error) {
	last := dirs[len(dirs)-1]
	if strings.HasSuffix(last, "-SNAPSHOT") && len(dirs) >= 3 {
		groupID, artifactID := strings.Join(dirs[:len(dirs)-2], "."), dirs[len(dirs)-2]
		info, err := e.Store.SnapshotInfo(ctx, reg.TenantID, reg.ID, groupID, artifactID, last)
		switch {
		case errors.Is(err, mavenpackage.ErrNotFound):
			return metadataDoc{}, false, nil
		case err != nil:
			return metadataDoc{}, false, err
		}
		return snapshotMetadata(groupID, artifactID, info), true, nil
	}

	if len(dirs) >= 2 {
		groupID, artifactID := strings.Join(dirs[:len(dirs)-1], "."), last
		pkg, versions, err := e.Store.ListVersions(ctx, reg.TenantID, reg.ID, groupID, artifactID)
		switch {
		case err == nil:
			doc.GroupID, doc.ArtifactID = groupID, artifactID
			doc.Versioning = artifactMetadata(pkg, versions)
			ok = true
		case !errors.Is(err, mavenpackage.ErrNotFound):
			return metadataDoc{}, false, err
		}
	}
	plugins, err := e.Store.ListPlugins(ctx, reg.TenantID, reg.ID, strings.Join(dirs, "."))
	if err != nil {
		return metadataDoc{}, false, err
	}
	if len(plugins) > 0 {
		doc.Plugins = pluginsMetadata(plugins)
		ok = true
	}
	return doc, ok, nil
}
