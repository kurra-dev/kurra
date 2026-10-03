// Package mavenhosted serves a tenant's own deployed Maven artifacts:
// kurra is the origin (not a mirror of repo1.maven.org) for that
// groupId:artifactId. Handler satisfies api.MavenHosted. See
// docs/maven/README.md for the hosted-versus-mirror split this makes on
// every request.
package mavenhosted

import (
	"context"
	"crypto/md5"  //nolint:gosec // Maven's own long-established checksum-sidecar convention, not used for anything security-sensitive
	"crypto/sha1" //nolint:gosec // ditto
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"sync"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/config"
	"github.com/kurra-dev/kurra/internal/entitlement"
	"github.com/kurra-dev/kurra/internal/mavenpackage"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/usage"
)

// mavenPublishedEcosystem scopes a tenant's own deployed artifacts'
// storage keys away from the repo1.maven.org mirror's ("maven"), so a
// hosted file and a mirrored one can never share a key.
const mavenPublishedEcosystem = "maven-published"

// ProvenanceIngester verifies and records a Sigstore bundle for a deployed
// file's digest. Implementations live outside this package so the open-source
// build needs no verifier.
type ProvenanceIngester interface {
	IngestProvenance(ctx context.Context, tenantID, ecosystem, name, digest string, evidence []byte) error
}

// Handler serves a tenant's own deployed Maven artifacts from a Store, a
// Gateway (for file storage) and Usage (for metering).
type Handler struct {
	Store   mavenpackage.Store
	Gateway *cache.Gateway
	Usage   usage.Store
	// Entitlement gates deploys behind entitlement.FeatureHostedRegistry;
	// see requireHostedLicensed. Reads and the admin delete are never
	// gated. Required: a nil Entitlement is a caller bug, not "unlicensed."
	Entitlement entitlement.Checker
	// Provenance recognizes and verifies a real Maven Central
	// `.sigstore.json` sibling file when one is PUT alongside its content;
	// see handleSigstoreSibling. Nil skips recognition and the deploy
	// still succeeds.
	Provenance ProvenanceIngester
	// MaxDeployBytes caps one deployed file; 0 means
	// config.DefaultMavenMaxDeployBytes.
	MaxDeployBytes int64

	// pendingMu/pendingSigstore hold a .sigstore.json sibling's raw bytes
	// when it PUTs before the content file it signs — mvn deploy doesn't
	// guarantee PUT order between a real artifact and its sidecars (see
	// handleSigstoreSibling's doc). Zero-valued (nil map) is a valid,
	// ready-to-use state; storePendingSigstore lazily allocates. In-memory
	// only: a restart between the two PUTs drops a pending sibling.
	pendingMu       sync.Mutex
	pendingSigstore map[string][]byte
}

// mavenMaxSigstoreBytes bounds a .sigstore.json sibling, a few KiB in
// practice.
const mavenMaxSigstoreBytes int64 = 1 << 20

func (e *Handler) maxDeployBytes() int64 {
	if e.MaxDeployBytes > 0 {
		return e.MaxDeployBytes
	}
	return config.DefaultMavenMaxDeployBytes
}

// readBoundedBody reads the PUT body up to limit, writing 413 (or 400) and
// returning false past it.
func readBoundedBody(c *gin.Context, limit int64) ([]byte, bool) {
	body, err := registry.ReadAllBounded(c.Request.Body, c.Request.ContentLength, limit)
	if errors.Is(err, registry.ErrTooLarge) {
		c.String(http.StatusRequestEntityTooLarge, "file too large: limit is %d bytes", limit)
		return nil, false
	}
	if err != nil {
		c.String(http.StatusBadRequest, "read body: %v", err)
		return nil, false
	}
	return body, true
}

var _ api.MavenHosted = (*Handler)(nil)

// requireHostedLicensed answers 403 (a plain-text body, which is what Maven
// prints) and returns false when the organization has no hosted-registry
// license. Only deploys call it: reads and the admin delete stay open, so a
// lapsed organization keeps serving and can still remove what it deployed.
func (e *Handler) requireHostedLicensed(c *gin.Context) bool {
	orgID := api.PrincipalFrom(c).OrganizationID
	licensed, err := e.Entitlement.HasFeature(c.Request.Context(), orgID, entitlement.FeatureHostedRegistry)
	if err != nil {
		c.String(http.StatusInternalServerError, "entitlement lookup failed: %v", err)
		return false
	}
	if !licensed {
		c.String(http.StatusForbidden, "hosted Maven publishing is not licensed for this organization")
		return false
	}
	return true
}

// mavenParsePath splits a Maven 2 layout content path into its groupId,
// artifactId and version. internal/api has its own copy that returns the
// joined name, since it cannot import this package.
func mavenParsePath(path string) (groupID, artifactID, version string, ok bool) {
	segs := strings.Split(path, "/")
	if len(segs) < 4 {
		return "", "", "", false
	}
	version = segs[len(segs)-2]
	artifactID = segs[len(segs)-3]
	groupID = strings.Join(segs[:len(segs)-3], ".")
	if groupID == "" || artifactID == "" || version == "" {
		return "", "", "", false
	}
	return groupID, artifactID, version, true
}

// mavenChecksumSuffixes are the sidecar extensions `mvn deploy` PUTs
// alongside real content — always accepted and discarded (see
// HandlePut's doc): kurra recomputes and serves its own from the stored
// bytes, never trusting a client's declared checksum.
var mavenChecksumSuffixes = []string{".sha1", ".md5", ".sha256", ".sha512", ".asc"}

func isMavenChecksumPath(path string) bool {
	for _, suf := range mavenChecksumSuffixes {
		if strings.HasSuffix(path, suf) {
			return true
		}
	}
	return false
}

func isMavenMetadataPath(path string) bool {
	return path == "maven-metadata.xml" || strings.HasSuffix(path, "/maven-metadata.xml")
}

// mavenSigstoreSuffix is Maven Central's own Sigstore-signature sibling
// convention, deliberately kept out of mavenChecksumSuffixes: every one of
// those is "accept and discard" (kurra recomputes and serves its own), but
// a .sigstore.json sibling is cryptographic evidence that must be kept and
// verified. A real one (from Maven Central for
// dev.sigstore:sigstore-maven-plugin) is already a canonical Sigstore
// Bundle and needs no format translation.
const mavenSigstoreSuffix = ".sigstore.json"

func isMavenSigstorePath(path string) bool {
	return strings.HasSuffix(path, mavenSigstoreSuffix)
}

// mavenMetadataParseParent parses the groupId/artifactId out of a
// maven-metadata.xml (or checksum-sidecar) path — one directory shallower
// than a content path, since metadata lives directly under the
// artifactId directory (groupPath/artifactId/maven-metadata.xml), not a
// version directory. Snapshot-build metadata (one level deeper, under a
// -SNAPSHOT version directory) isn't served from a tenant's own
// published packages.
func mavenMetadataParseParent(path string) (groupID, artifactID string, ok bool) {
	segs := strings.Split(path, "/")
	if len(segs) < 3 {
		return "", "", false
	}
	artifactID = segs[len(segs)-2]
	groupID = strings.Join(segs[:len(segs)-2], ".")
	if groupID == "" || artifactID == "" {
		return "", "", false
	}
	return groupID, artifactID, true
}

// ServeArtifact tries to serve path's file from a tenant's own deployed
// package; reports false (caller falls through to the mirror) if no
// package exists by this groupId:artifactId, or no file was deployed at
// this exact path.
func (e *Handler) ServeArtifact(c *gin.Context, principal auth.Principal, path string) bool {
	ctx := c.Request.Context()

	groupID, artifactID, version, ok := mavenParsePath(path)
	if !ok {
		return false
	}

	if isMavenChecksumPath(path) {
		return e.serveChecksum(c, principal, groupID, artifactID, version, path)
	}

	_, err := e.Store.GetFile(ctx, principal.TenantID, groupID, artifactID, version, path)
	switch {
	case err == nil:
		art := registry.Artifact{Ecosystem: mavenPublishedEcosystem, Name: groupID + ":" + artifactID, Version: version, Path: path}
		rc, err := e.Gateway.GetDirect(ctx, principal, art)
		if err != nil {
			c.String(http.StatusNotFound, "file not found")
			return true
		}
		defer func() { _ = rc.Close() }()

		n, copyErr := io.Copy(c.Writer, rc)
		if copyErr != nil {
			slog.WarnContext(ctx, "maven published file copy interrupted", "path", path, "err", copyErr)
		}
		if err := e.Usage.RecordRequest(ctx, principal.TenantID, mavenPublishedEcosystem, n, true); err != nil {
			slog.WarnContext(ctx, "usage record failed", "err", err)
		}
		return true
	case errors.Is(err, mavenpackage.ErrNotFound):
		return false
	default:
		slog.WarnContext(ctx, "maven published-package lookup failed", "path", path, "err", err)
		return false
	}
}

// serveChecksum serves a `.sha1`/`.md5`/etc. sidecar for an already
// server-computed digest (File.SHA1/File.MD5) rather than anything a
// client ever PUT — see the integrity invariant. sha256/sha512/asc
// sidecars aren't produced (Maven's own convention only requires
// sha1/md5); reporting false for those falls through to the mirror,
// which 404s the same way a real repository manager would for a
// checksum flavor it doesn't compute.
func (e *Handler) serveChecksum(c *gin.Context, principal auth.Principal, groupID, artifactID, version, path string) bool {
	contentPath := strings.TrimSuffix(path, mavenChecksumExt(path))
	file, err := e.Store.GetFile(c.Request.Context(), principal.TenantID, groupID, artifactID, version, contentPath)
	if err != nil {
		return false
	}

	switch mavenChecksumExt(path) {
	case ".sha1":
		c.String(http.StatusOK, file.SHA1)
		return true
	case ".md5":
		c.String(http.StatusOK, file.MD5)
		return true
	default:
		return false
	}
}

func mavenChecksumExt(path string) string {
	for _, suf := range mavenChecksumSuffixes {
		if strings.HasSuffix(path, suf) {
			return suf
		}
	}
	return ""
}

// ServeMetadata tries to build maven-metadata.xml (or its checksum
// siblings — server-computed the same way as any other checksum) from a
// tenant's own deployed package's version list; reports false if no
// package exists by this groupId:artifactId.
func (e *Handler) ServeMetadata(c *gin.Context, principal auth.Principal, path string) bool {
	groupID, artifactID, ok := mavenMetadataParseParent(path)
	if !ok {
		return false
	}

	versions, err := e.Store.ListVersions(c.Request.Context(), principal.TenantID, groupID, artifactID)
	switch {
	case err == nil:
		e.serveMetadataDocument(c, groupID, artifactID, versions, isMavenChecksumPath(path))
		return true
	case errors.Is(err, mavenpackage.ErrNotFound):
		return false
	default:
		slog.WarnContext(c.Request.Context(), "maven published-package lookup failed", "groupID", groupID, "artifactID", artifactID, "err", err)
		return false
	}
}

// serveMetadataDocument builds maven-metadata.xml server-side from
// versions — the write-path equivalent of the mirror's live-proxied
// metadata document, same posture as npm's servePackument and Cargo's
// server-built sparse index.
func (e *Handler) serveMetadataDocument(c *gin.Context, groupID, artifactID string, versions []mavenpackage.Version, checksum bool) {
	if len(versions) == 0 {
		c.String(http.StatusNotFound, "no versions")
		return
	}
	latest := versions[len(versions)-1].Version

	var buf strings.Builder
	buf.WriteString(`<?xml version="1.0" encoding="UTF-8"?>` + "\n")
	buf.WriteString("<metadata>\n")
	buf.WriteString("  <groupId>" + groupID + "</groupId>\n")
	buf.WriteString("  <artifactId>" + artifactID + "</artifactId>\n")
	buf.WriteString("  <versioning>\n")
	buf.WriteString("    <latest>" + latest + "</latest>\n")
	buf.WriteString("    <release>" + latest + "</release>\n")
	buf.WriteString("    <versions>\n")
	for _, v := range versions {
		buf.WriteString("      <version>" + v.Version + "</version>\n")
	}
	buf.WriteString("    </versions>\n")
	buf.WriteString("    <lastUpdated>" + versions[len(versions)-1].CreatedAt.UTC().Format("20060102150405") + "</lastUpdated>\n")
	buf.WriteString("  </versioning>\n")
	buf.WriteString("</metadata>\n")
	doc := buf.String()

	if !checksum {
		c.Data(http.StatusOK, "application/xml", []byte(doc))
		return
	}

	sum1 := sha1.Sum([]byte(doc)) //nolint:gosec // see the crypto/sha1 import comment
	sum2 := md5.Sum([]byte(doc))  //nolint:gosec // ditto
	switch {
	case strings.HasSuffix(c.Request.URL.Path, ".sha1"):
		c.String(http.StatusOK, hex.EncodeToString(sum1[:]))
	case strings.HasSuffix(c.Request.URL.Path, ".md5"):
		c.String(http.StatusOK, hex.EncodeToString(sum2[:]))
	default:
		c.String(http.StatusNotFound, "unsupported checksum flavor")
	}
}

// HandlePut serves `mvn deploy`'s PUT of one file. A checksum sidecar
// (`.sha1`/`.md5`/...) is accepted and discarded — kurra recomputes and
// serves its own from the real content PUT, never trusting a client's
// declared checksum (see the integrity invariant). A real content path
// already deployed (ErrFileExists) is rejected: Maven artifacts are
// immutable per-path once deployed.
//
// @Summary		mvn deploy
// @Description	PUT of one Maven 2 layout path. A checksum sidecar (.sha1/.md5/...) is
// @Description	accepted and discarded; kurra always serves its own, server-computed
// @Description	from the real content. A real content path already deployed is rejected
// @Description	(409): Maven artifacts are immutable per-path once deployed.
// @Tags			maven
// @Security		BasicAuth
// @Param			path	path	string	true	"Maven 2 repository layout path"
// @Success		201	{string}	string	"deployed"
// @Failure		400	{string}	string	"invalid maven path"
// @Failure		403	{string}	string	"not licensed"
// @Failure		409	{string}	string	"already deployed"
// @Router			/maven/{path} [put]
func (e *Handler) HandlePut(c *gin.Context) {
	if !e.requireHostedLicensed(c) {
		return
	}

	path := strings.Trim(c.Param("path"), "/")
	if path == "" || strings.Contains(path, "..") {
		c.String(http.StatusBadRequest, "invalid maven path")
		return
	}

	if isMavenSigstorePath(path) {
		e.handleSigstoreSibling(c, path)
		return
	}

	// Classified before the sidecar and path-parse steps: a
	// client's maven-metadata.xml (G/A/V level) is not a version file, so
	// it must never reach mavenParsePath. kurra builds the served
	// document itself from the version rows, so the PUT is accepted and
	// discarded (201 every time, or Maven/Gradle fail the build). The
	// Treating the metadata PUT as the commit point is not supported yet.
	if isMavenChecksumPath(path) || isMavenMetadataPath(path) {
		// Discarded — see the doc comment above. Still 201 (not 200): a
		// real `mvn deploy` PUTs the checksum right after the content
		// and doesn't distinguish the two responses.
		if _, err := io.Copy(io.Discard, registry.NewBoundedReader(c.Request.Body, e.maxDeployBytes())); errors.Is(err, registry.ErrTooLarge) {
			c.String(http.StatusRequestEntityTooLarge, "file too large: limit is %d bytes", e.maxDeployBytes())
			return
		}
		c.String(http.StatusCreated, "checksum accepted (server-computed checksums are served instead)")
		return
	}

	groupID, artifactID, version, ok := mavenParsePath(path)
	if !ok {
		c.String(http.StatusBadRequest, "invalid maven artifact path")
		return
	}

	body, ok := readBoundedBody(c, e.maxDeployBytes())
	if !ok {
		return
	}

	sum256 := sha256.Sum256(body)
	sha256Hex := hex.EncodeToString(sum256[:])
	sum1 := sha1.Sum(body) //nolint:gosec // see the crypto/sha1 import comment
	sum2 := md5.Sum(body)  //nolint:gosec // ditto

	principal := api.PrincipalFrom(c)
	art := registry.Artifact{Ecosystem: mavenPublishedEcosystem, Name: groupID + ":" + artifactID, Version: version, Path: path}

	f := mavenpackage.File{
		Path:          path,
		ContentDigest: sha256Hex,
		SHA1:          hex.EncodeToString(sum1[:]),
		MD5:           hex.EncodeToString(sum2[:]),
		SizeBytes:     int64(len(body)),
	}
	// The file row is the claim: the bytes are written
	// only once it's held, so a duplicate gets 409 before touching storage
	// and nothing here ever deletes a key another deploy owns.
	// PutFromBytes overwrites any orphan of an earlier failed attempt and
	// records the catalog row the console's package-detail page reads.
	storeFile := func(ctx context.Context) error {
		return e.Gateway.PutFromBytes(ctx, principal, art, body)
	}
	if _, _, err := e.Store.PutFile(c.Request.Context(), principal.TenantID, groupID, artifactID, version, f, storeFile); err != nil {
		if errors.Is(err, mavenpackage.ErrFileExists) {
			c.String(http.StatusConflict, "cannot deploy over an already-deployed artifact")
			return
		}
		if api.IsBucketNotConfigured(err) {
			c.String(api.BucketNotConfiguredStatus, api.BucketNotConfiguredMessage)
			return
		}
		slog.WarnContext(c.Request.Context(), "maven deploy failed", "path", path, "err", err)
		c.String(http.StatusBadGateway, "deploy failed")
		return
	}

	// A .sigstore.json sibling that arrived BEFORE this content PUT (PUT
	// order isn't guaranteed by the protocol) is verified now that the
	// content it signs finally exists — see handleSigstoreSibling's doc.
	if e.Provenance != nil {
		if evidence, ok := e.takePendingSigstore(principal.TenantID, path); ok {
			e.ingestSigstoreSibling(c.Request.Context(), principal.TenantID, groupID, artifactID, sha256Hex, evidence)
		}
	}

	c.String(http.StatusCreated, "deployed")
}

// handleSigstoreSibling handles a .sigstore.json PUT — Maven Central's
// real Sigstore-signature convention (see isMavenSigstorePath's doc), a
// sibling file exactly like the existing .sha1/.md5 sidecars in shape but
// real cryptographic evidence to keep and verify, not discarded. PUT
// order between a content file and its .sigstore.json sibling isn't
// guaranteed by the protocol — this handler works either way: if the
// content this signs already exists, verified immediately against its
// already-computed ContentDigest; otherwise the bytes are held pending
// (see the Handler.pendingSigstore doc) and verified once the content
// PUT arrives, from HandlePut's own tail.
func (e *Handler) handleSigstoreSibling(c *gin.Context, path string) {
	contentPath := strings.TrimSuffix(path, mavenSigstoreSuffix)
	groupID, artifactID, version, ok := mavenParsePath(contentPath)
	if !ok {
		c.String(http.StatusBadRequest, "invalid maven artifact path")
		return
	}

	body, ok := readBoundedBody(c, mavenMaxSigstoreBytes)
	if !ok {
		return
	}

	if e.Provenance == nil {
		// No verifier wired: accepted for protocol compatibility (mvn
		// deploy always sends every configured sidecar), never stored or
		// verified, like a discarded checksum sidecar.
		c.String(http.StatusCreated, "sigstore signature accepted")
		return
	}

	principal := api.PrincipalFrom(c)
	file, err := e.Store.GetFile(c.Request.Context(), principal.TenantID, groupID, artifactID, version, contentPath)
	if err != nil {
		if !errors.Is(err, mavenpackage.ErrNotFound) {
			slog.WarnContext(c.Request.Context(), "maven sigstore sibling: content lookup failed", "path", contentPath, "err", err)
		}
		e.storePendingSigstore(principal.TenantID, contentPath, body)
		c.String(http.StatusCreated, "sigstore signature accepted (verification pending its content file)")
		return
	}

	e.ingestSigstoreSibling(c.Request.Context(), principal.TenantID, groupID, artifactID, file.ContentDigest, body)
	c.String(http.StatusCreated, "sigstore signature accepted")
}

// ingestSigstoreSibling verifies evidence (a real Sigstore Bundle, no
// translation needed — see isMavenSigstorePath's doc) against the
// content's own sha256, the subject-digest algorithm real Maven Central
// bundles carry. Failures are logged, never surfaced: attestation trouble
// never blocks the deploy.
func (e *Handler) ingestSigstoreSibling(ctx context.Context, tenantID, groupID, artifactID, sha256Hex string, evidence []byte) {
	name := groupID + ":" + artifactID
	if err := e.Provenance.IngestProvenance(ctx, tenantID, mavenPublishedEcosystem, name, "sha256:"+sha256Hex, evidence); err != nil {
		slog.WarnContext(ctx, "maven deploy: provenance ingestion failed", "name", name, "err", err)
	}
}

func (e *Handler) storePendingSigstore(tenantID, contentPath string, evidence []byte) {
	e.pendingMu.Lock()
	defer e.pendingMu.Unlock()
	if e.pendingSigstore == nil {
		e.pendingSigstore = make(map[string][]byte)
	}
	e.pendingSigstore[tenantID+"|"+contentPath] = evidence
}

func (e *Handler) takePendingSigstore(tenantID, contentPath string) ([]byte, bool) {
	e.pendingMu.Lock()
	defer e.pendingMu.Unlock()
	key := tenantID + "|" + contentPath
	evidence, ok := e.pendingSigstore[key]
	if ok {
		delete(e.pendingSigstore, key)
	}
	return evidence, ok
}
