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
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/config"
	"github.com/kurra-dev/kurra/internal/hosted"
	"github.com/kurra-dev/kurra/internal/mavenpackage"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/reservations"
	"github.com/kurra-dev/kurra/internal/signingkeys"
	"github.com/kurra-dev/kurra/internal/usage"
)

// mavenPublishedEcosystem is the ecosystem name deployed files carry in the
// catalog records, distinct from the mirror's "maven". Reads are metered under
// the registry's own ecosystem.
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
// file's digest ("<algorithm>:<hex>"). subjectName, when not empty, is the
// subject name the bundle must give that digest. verified is false when the bundle is
// malformed or its signature, certificate chain or subject do not check out,
// or when publishers is not empty and the signer matches none of its patterns,
// and the outcome is recorded either way; an error means the verification
// could not be carried out. Without publishers only the bundle itself is
// checked, not who signed it. Implementations live outside this package so the
// open-source build needs no verifier.
type ProvenanceIngester interface {
	IngestProvenance(ctx context.Context, tenantID, ecosystem, name, digest, subjectName string, evidence []byte, publishers []string) (verified bool, err error)
}

// requireVerifierMessage is the refusal of every deploy to a registry that
// requires verified provenance when this build cannot verify it.
const requireVerifierMessage = "This registry requires verified provenance, but this kurra build has no provenance verifier, so it cannot accept deploys."

// Handler serves hosted Maven registries from a Store, a Gateway (for file
// storage) and Usage (for metering).
type Handler struct {
	Store   mavenpackage.Store
	Gateway *cache.Gateway
	Usage   usage.Store
	// Governance audits every write, refused attempts included, and meters
	// downloads. Nil skips both; downloads are then metered through Usage.
	Governance hosted.Governance
	// Reservations holds each registry's reserved groupId prefixes, which
	// strict mode checks a deploy against. Required: deploying is refused
	// without it, because a missing store must not read as "nothing is
	// reserved".
	Reservations reservations.Store
	// EverHosted records every groupId:artifactId once a version of it is
	// available, which feeds the tenant's mirror deny list (the
	// reservations.Denier also drops its cached decisions). nil skips
	// recording.
	EverHosted EverHostedRecorder
	// Guardrail refuses deploying an artifact a mirror of the tenant already
	// serves. nil skips it.
	Guardrail *reservations.Guardrail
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

// Governed reports whether the handler was built with a Governance.
func (e *Handler) Governed() bool { return e.Governance != nil }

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
		// Never an XML type: a browser would render uploaded markup as a
		// document on the console's origin. Maven clients ignore the type.
		return "text/plain; charset=utf-8"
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
// fetching the sidecars.
func setDigestHeaders(c *gin.Context, sha1Hex, md5Hex, sha256Hex, sha512Hex string) {
	c.Header("x-checksum-sha1", sha1Hex)
	c.Header("x-checksum-md5", md5Hex)
	c.Header("x-checksum-sha256", sha256Hex)
	c.Header("x-checksum-sha512", sha512Hex)
}

// fileETag is the strong entity tag of a deployed file: its sha256. A
// checksum sidecar is a different representation and has a tag of its own.
func fileETag(sha256Hex, sidecarAlgo string) string {
	if sidecarAlgo != "" {
		return `"` + sha256Hex + "-" + sidecarAlgo + `"`
	}
	return `"` + sha256Hex + `"`
}

// lastModified is when a file last changed for readers: the later of its own
// creation and the moment its version became available.
func lastModified(v mavenpackage.Version, f mavenpackage.File) time.Time {
	t := f.CreatedAt
	if v.PublishedAt != nil && v.PublishedAt.After(t) {
		t = *v.PublishedAt
	}
	return t.UTC().Truncate(time.Second)
}

// Cache-Control of what hosted Maven serves. A removal or a regenerated
// maven-metadata.xml must reach clients that revalidate, so neither is
// shared-cacheable.
const (
	cacheFiles    = "private"
	cacheMetadata = "private, no-cache"
)

// meterRead records a download through the governance seam, or the usage
// recorder when there is none, under the registry's ecosystem. bytes are the
// bytes streamed, or the file's size when the download was redirected to
// storage. A request that served no bytes (HEAD, 304, a miss) is not a
// download.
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

// principalActor identifies the caller in an audit record.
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
		slog.WarnContext(ctx, "maven hosted audit record failed", "kind", string(ev.Kind), "name", ev.Name, "err", err)
	}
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
	if e.refuseUnverifiedSnapshotFile(c, reg, p, v, f) {
		return
	}

	setDigestHeaders(c, f.SHA1, f.MD5, f.ContentDigest, f.SHA512)
	c.Header("Cache-Control", cacheFiles)
	modified := lastModified(v, f)
	if p.Checksum != "" {
		// A sidecar is small: it answers conditional, HEAD and Range requests
		// like any buffered body.
		c.Header("X-Content-Type-Options", "nosniff")
		api.ServeBuffered(c, "text/plain", fileETag(f.ContentDigest, p.Checksum), modified, []byte(checksumOf(f, p.Checksum)))
		return
	}

	c.Header("X-Content-Type-Options", "nosniff")
	name := p.GroupID + ":" + p.ArtifactID
	api.ServeHostedFile(c, e.Gateway, api.HostedFile{
		Registry: reg, Artifact: blobArtifact(reg, p.GroupID, p.ArtifactID, v.Version, p.FilePath, f.ContentDigest),
		Name: name, Version: v.Version,
		Size: f.SizeBytes, ETag: fileETag(f.ContentDigest, ""), ModTime: modified,
		ContentType: contentType(p.Filename), Class: fileClass(p.Filename),
	}, api.HostedHooks{
		Failed: func(err error) { e.readFailed(c, p.FilePath, err) },
		Meter:  func(n int64, redirected bool) { e.meterRead(c, reg, name, v.Version, n, redirected) },
	})
}

// refuseUnverifiedSnapshotFile answers 403 and reports true for a content file
// of a ready snapshot, named with the literal -SNAPSHOT, that does not pass the
// registry's signature or provenance requirement as it is stored now. Those
// files stay writable after the version is ready, and a replacement or a new
// one is completed without the promotion check, so the requirement is applied
// when it is read.
func (e *Handler) refuseUnverifiedSnapshotFile(c *gin.Context, reg registries.Registry, p mavenpackage.Path, v mavenpackage.Version, f mavenpackage.File) bool {
	refusal, err := e.snapshotRefusal(c.Request.Context(), reg, p, v, f)
	switch {
	case err != nil:
		lookupFailed(c, "signatures of "+p.FilePath, err)
		return true
	case refusal != nil:
		c.String(http.StatusForbidden, refusal.Error())
		return true
	}
	return false
}

// snapshotRefusal is why a literal -SNAPSHOT content file of a ready snapshot
// is refused at read time: it fails the registry's signature or provenance
// requirement as it is stored now. nil when the file passes or the rule does
// not apply; err is a failed lookup of its signatures.
func (e *Handler) snapshotRefusal(ctx context.Context, reg registries.Registry, p mavenpackage.Path, v mavenpackage.Version, f mavenpackage.File) (refusal, err error) {
	if !v.Snapshot || f.BuildID != "" || f.Kind != mavenpackage.KindContent {
		return nil, nil
	}
	if registries.MavenSignaturePolicy(reg.Settings) != registries.SignaturePolicyRequire &&
		registries.AttestationPolicy(reg.Settings) != registries.AttestationsRequireValid {
		return nil, nil
	}
	files := []mavenpackage.File{f}
	for _, suffix := range []string{signatureSuffix, sigstoreSuffix} {
		_, counterpart, err := e.Store.GetFile(ctx, reg.TenantID, reg.ID, p.GroupID, p.ArtifactID, p.Version, p.FilePath+suffix)
		switch {
		case errors.Is(err, mavenpackage.ErrNotFound):
		case err != nil:
			return nil, err
		case counterpart.Served(v) && counterpart.BuildID == "":
			files = append(files, counterpart)
		}
	}
	return promotionCheck(reg)(v, files), nil
}

// fileClass is the delivery class of a deployed file: POMs and signatures
// always stream, jars and the like may redirect.
func fileClass(filename string) registries.RouteClass {
	lower := strings.ToLower(filename)
	if strings.HasSuffix(lower, ".pom") || strings.HasSuffix(lower, ".asc") {
		return registries.RouteMetadata
	}
	return registries.RouteArtifact
}

// readFailed answers a failed read of a ready file's object. A ready file
// whose object cannot be read is damage or an outage, not an absent file: a
// 404 would make Maven try the next repository.
func (e *Handler) readFailed(c *gin.Context, path string, err error) {
	c.Writer.Header().Del("ETag")
	c.Writer.Header().Del("Last-Modified")
	if api.IsBucketNotConfigured(err) {
		c.String(api.BucketNotConfiguredStatus, api.BucketNotConfiguredMessage)
		return
	}
	slog.WarnContext(c.Request.Context(), "maven hosted file read failed", "path", path, "err", err)
	c.String(http.StatusBadGateway, "file storage unavailable")
}

// serveMetadata serves maven-metadata.xml, or a checksum of it, generated from
// the registry's ready versions: the version list of an artifact, the latest
// ready build of a snapshot, the plugin prefixes of a group, or the artifact
// and group documents merged where a path is both.
func (e *Handler) serveMetadata(c *gin.Context, reg registries.Registry, p mavenpackage.Path) {
	doc, ok, err := e.metadataFor(c.Request.Context(), api.PrincipalFrom(c), reg, p.Dirs)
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

	// The document and its checksums come from one generation, so a body and
	// the checksum fetched next never straddle a deploy. The strong ETag is
	// the document's digest: it changes exactly when a listed version, the
	// latest build or a plugin entry does.
	setDigestHeaders(c, g.sha1, g.md5, g.sha256, g.sha512)
	c.Header("Cache-Control", cacheMetadata)
	modified := doc.modified()
	if e.Gateway.HasBlocklist() {
		// A new block changes the versions listed but not lastUpdated.
		modified = time.Time{}
	}
	if p.Checksum != "" {
		api.ServeBuffered(c, "text/plain", fileETag(g.sha256, p.Checksum), modified, []byte(g.checksum(p.Checksum)))
		return
	}
	c.Header("X-Content-Type-Options", "nosniff")
	api.ServeBuffered(c, "text/plain; charset=utf-8", fileETag(g.sha256, ""), modified, g.body)
}

// unblocked is versions without those the governance blocklist blocks for the
// artifact name ("groupId:artifactId"), asked as the document is served.
func (e *Handler) unblocked(ctx context.Context, principal auth.Principal, reg registries.Registry, name string, versions []mavenpackage.Version) []mavenpackage.Version {
	if !e.Gateway.HasBlocklist() {
		return versions
	}
	names := make([]string, 0, len(versions))
	for _, v := range versions {
		names = append(names, v.Version)
	}
	mark, _ := api.HostedListingMarks(ctx, e.Gateway, principal, registry.Artifact{Ecosystem: string(reg.Ecosystem), Name: name}, names)
	if mark == nil {
		return versions
	}
	kept := make([]mavenpackage.Version, 0, len(versions))
	for _, v := range versions {
		if mark(v.Version) == "" {
			kept = append(kept, v)
		}
	}
	return kept
}

// metadataFor builds the document at the directory dirs (the path without
// maven-metadata.xml); ok is false when the registry has nothing there. An
// artifact's version the governance blocklist blocks is left out, so a version
// range never selects it; a dependency that names it still reaches its files,
// which refuse it with the reason.
func (e *Handler) metadataFor(ctx context.Context, principal auth.Principal, reg registries.Registry, dirs []string) (doc metadataDoc, ok bool, err error) {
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
			doc.Versioning = artifactMetadata(pkg, e.unblocked(ctx, principal, reg, groupID+":"+artifactID, versions))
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
