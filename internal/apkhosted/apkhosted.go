// Package apkhosted serves the apk registries of kind hosted: kurra is the
// origin for the packages uploaded to them, and a miss is a 404, never a fetch
// from another repository. Handler satisfies api.ApkHosted. apk has no push
// protocol (a repository is a directory of .apk files and an APKINDEX.tar.gz
// that abuild or apk index generates), so the write side is an /api/v1 admin
// endpoint (RegisterRoutes) and kurra generates the APKINDEX itself.
//
// Signing: kurra never signs and holds no private key. A registry with the
// "tenant" signing mode generates every APKINDEX as a pending snapshot that is
// not served; the tenant signs its content segment elsewhere and uploads the
// RSA signature, which kurra verifies against the RSA public keys registered on
// the registry and then serves, in front of the segment it signs, as part of
// APKINDEX.tar.gz. Until then the last active snapshot keeps serving.
//
// apk-tools v2 only: a package is a run of gzip segments, not an ADB file.
package apkhosted

import (
	"errors"
	"io"
	"log/slog"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/apkpackage"
	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/config"
	"github.com/kurra-dev/kurra/internal/entitlement"
	"github.com/kurra-dev/kurra/internal/hosted"
	"github.com/kurra-dev/kurra/internal/policy"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/registry"
	apkregistry "github.com/kurra-dev/kurra/internal/registry/apk"
	"github.com/kurra-dev/kurra/internal/reservations"
	"github.com/kurra-dev/kurra/internal/signingkeys"
	"github.com/kurra-dev/kurra/internal/storage"
	"github.com/kurra-dev/kurra/internal/usage"
)

// apkPublishedEcosystem is the ecosystem name uploaded packages carry in the
// usage records, distinct from the mirror's "apk".
const apkPublishedEcosystem = "apk-published"

// keyFilePrefix is the repository-relative directory a single registered key
// is served from, by its name.
const keyFilePrefix = "keys/"

// Handler serves hosted apk registries from a Store, a Gateway (for package and
// index storage) and Usage (for metering).
type Handler struct {
	Store   apkpackage.Store
	Gateway *cache.Gateway
	Usage   usage.Store
	// Keys holds the RSA public keys registered on each registry: the signature
	// of an APKINDEX must verify against them, and so must the signature of an
	// uploaded package when any is registered.
	Keys signingkeys.Store
	// Entitlement gates uploads and the activation of a signed snapshot
	// behind entitlement.FeatureHostedRegistry. Reads never check it, so a
	// lapsed organization keeps serving what it uploaded. Required: a nil
	// Entitlement is a caller bug, not "unlicensed."
	Entitlement entitlement.Checker
	// Governance audits uploads and refusals. Nil skips auditing.
	Governance hosted.Governance
	// Reservations holds each registry's reserved name patterns, which strict
	// mode checks an upload against. Required: uploading is refused without
	// it, because a missing store must not read as "nothing is reserved".
	Reservations reservations.Store
	// EverHosted records every package name uploaded, which feeds the tenant's
	// mirror deny list. nil skips recording.
	EverHosted EverHostedRecorder
	// Guardrail refuses uploading a name a mirror of the tenant already
	// lists. nil skips it.
	Guardrail *reservations.Guardrail
	// MaxUploadBytes caps one .apk; 0 means config.DefaultApkMaxUploadBytes.
	MaxUploadBytes int64
	// Now is the clock, for tests; nil means time.Now.
	Now func() time.Time

	// flagged remembers when a blocked package's download was last flagged.
	flagged sync.Map
}

var _ api.ApkHosted = (*Handler)(nil)

func (h *Handler) maxUploadBytes() int64 {
	if h.MaxUploadBytes > 0 {
		return h.MaxUploadBytes
	}
	return config.DefaultApkMaxUploadBytes
}

func (h *Handler) now() time.Time {
	if h.Now != nil {
		return h.Now()
	}
	return time.Now()
}

// ServePath dispatches repoRelativePath across the registry's indexes, its
// package files and its keys. It reports false for any other path, which the
// caller answers with a 404.
func (h *Handler) ServePath(c *gin.Context, reg registries.Registry, repoRelativePath string) bool {
	switch {
	case repoRelativePath == "keys.pem":
		h.serveKeys(c, reg, "")
		return true
	case strings.HasPrefix(repoRelativePath, keyFilePrefix):
		name := strings.TrimPrefix(repoRelativePath, keyFilePrefix)
		if name == "" || strings.Contains(name, "/") {
			return false
		}
		h.serveKeys(c, reg, name)
		return true
	}
	p := apkregistry.ParsePath(repoRelativePath)
	ref := apkpackage.RepoRef{Branch: p.Branch, Repo: p.Repository, Arch: p.Architecture}
	switch p.Kind {
	case apkregistry.KindIndex:
		h.serveIndex(c, reg, ref)
		return true
	case apkregistry.KindPackage:
		h.servePackage(c, reg, ref, p.File, p.Name, p.Version)
		return true
	}
	return false
}

// lookupFailed answers a store error with a 502 and never falls back to
// another repository.
func lookupFailed(c *gin.Context, what string, err error) {
	slog.WarnContext(c.Request.Context(), "apk hosted lookup failed", "what", what, "err", err)
	c.String(http.StatusBadGateway, "lookup failed")
}

func (h *Handler) storageFailed(c *gin.Context, what, name string, err error) {
	if api.IsBucketNotConfigured(err) {
		c.String(api.BucketNotConfiguredStatus, api.BucketNotConfiguredMessage)
		return
	}
	slog.WarnContext(c.Request.Context(), "apk hosted storage read failed", "what", what, "file", name, "err", err)
	c.String(http.StatusBadGateway, "storage unavailable")
}

// activeSnapshot loads the snapshot the repository serves, first bringing the
// repository's snapshots up to date. With tenant signing that only ever adds a
// pending snapshot, so a failure to regenerate is logged and the active one
// keeps serving; without it the active snapshot is the regenerated one, so
// the failure is the answer.
func (h *Handler) activeSnapshot(c *gin.Context, reg registries.Registry, ref apkpackage.RepoRef) (apkpackage.Snapshot, bool) {
	ctx := c.Request.Context()
	if err := h.regenerate(ctx, reg, ref); err != nil {
		if registries.ApkSigning(reg.Settings) != registries.SigningTenant {
			if api.IsBucketNotConfigured(err) {
				c.String(api.BucketNotConfiguredStatus, api.BucketNotConfiguredMessage)
				return apkpackage.Snapshot{}, false
			}
			lookupFailed(c, "regenerate", err)
			return apkpackage.Snapshot{}, false
		}
		slog.WarnContext(ctx, "apk hosted regeneration failed", "registry_id", reg.ID, "repository", ref.String(), "err", err)
	}
	snap, err := h.Store.ActiveSnapshot(ctx, reg.TenantID, reg.ID, ref)
	switch {
	case errors.Is(err, apkpackage.ErrNotFound):
		if _, rerr := h.Store.GetRepo(ctx, reg.TenantID, reg.ID, ref); rerr == nil {
			c.String(http.StatusNotFound, "this repository has no signed index yet")
		} else {
			c.String(http.StatusNotFound, "unknown repository")
		}
		return apkpackage.Snapshot{}, false
	case err != nil:
		lookupFailed(c, "snapshot", err)
		return apkpackage.Snapshot{}, false
	}
	return snap, true
}

// served describes the file a snapshot serves as APKINDEX.tar.gz.
func served(s apkpackage.Snapshot) (key, sha string, size int64) {
	if s.SignedKey != "" {
		return s.SignedKey, s.SignedSHA256, s.SignedSize
	}
	return s.ContentKey, s.ContentSHA256, s.ContentSize
}

func snapshotTime(s apkpackage.Snapshot) time.Time {
	if s.ActivatedAt != nil {
		return *s.ActivatedAt
	}
	return s.CreatedAt
}

// serveIndex serves the repository's APKINDEX.tar.gz from its active snapshot.
// Its checksum is a strong validator, so a conditional request is answered
// without reading the object.
func (h *Handler) serveIndex(c *gin.Context, reg registries.Registry, ref apkpackage.RepoRef) {
	snap, ok := h.activeSnapshot(c, reg, ref)
	if !ok {
		return
	}
	ctx := c.Request.Context()
	key, sha, size := served(snap)
	modTime := snapshotTime(snap)
	c.Header("Cache-Control", "private, no-cache")
	if api.WriteNotModified(c, `"`+sha+`"`, modTime) {
		return
	}
	c.Header("Content-Type", "application/gzip")
	c.Header("Accept-Ranges", "bytes")
	if c.Request.Method == http.MethodHead {
		c.Header("Content-Length", strconv.FormatInt(size, 10))
		c.Status(http.StatusOK)
		c.Writer.WriteHeaderNow()
		return
	}
	store, err := h.Gateway.TenantStorage(ctx, reg.TenantID)
	if err != nil {
		h.storageFailed(c, "index", ref.String(), err)
		return
	}
	rc, err := store.Get(ctx, key)
	if errors.Is(err, storage.ErrNotFound) {
		slog.ErrorContext(ctx, "apk hosted index missing for a snapshot", "registry_id", reg.ID, "repository", ref.String())
		c.String(http.StatusBadGateway, "index unavailable")
		return
	}
	if err != nil {
		h.storageFailed(c, "index", ref.String(), err)
		return
	}
	defer func() { _ = rc.Close() }()
	if c.GetHeader("Range") != "" || c.GetHeader("If-Range") != "" {
		serveSpooled(c, rc, size, modTime)
		return
	}
	c.Header("Content-Length", strconv.FormatInt(size, 10))
	c.Status(http.StatusOK)
	if _, err := io.Copy(c.Writer, rc); err != nil {
		slog.WarnContext(ctx, "apk index copy interrupted", "repository", ref.String(), "err", err)
	}
}

// serveKeys serves the public keys registered on the registry as PEM, for a
// client that takes its keys from a URL. name narrows it to the keys of that
// key name, which is how /etc/apk/keys/<name> is fetched.
func (h *Handler) serveKeys(c *gin.Context, reg registries.Registry, name string) {
	keys, err := h.Keys.List(c.Request.Context(), reg.TenantID, reg.ID)
	if err != nil {
		lookupFailed(c, "keys", err)
		return
	}
	var body string
	if name == "" {
		body = signingkeys.RSAPublicKeysPEM(keys)
	} else {
		named := signingkeys.RSAKeysNamed(keys, name)
		if len(named) == 0 {
			// A key may be labelled without the .rsa.pub suffix.
			named = signingkeys.RSAKeysNamed(keys, strings.TrimSuffix(name, ".rsa.pub"))
		}
		body = signingkeys.RSAPublicKeysPEM(named)
	}
	if body == "" {
		c.String(http.StatusNotFound, "no such signing key is registered on this repository")
		return
	}
	c.Header("Cache-Control", "private, no-cache")
	api.ServeBuffered(c, "application/x-pem-file", bodyETag([]byte(body)), time.Time{}, []byte(body))
}

// packageArtifact is the gateway artifact of a package file: its key is derived
// from the content digest, under the registry's storage prefix.
func packageArtifact(reg registries.Registry, p apkpackage.Package) registry.Artifact {
	return registry.Artifact{
		Ecosystem:  apkPublishedEcosystem,
		Name:       p.Name,
		Version:    p.Version + "/" + p.Arch,
		Path:       "apk",
		StorageKey: apkpackage.PoolKey(reg.ID, p.SHA256),
	}
}

// listedPackage finds the package a path names. apk-tools asks for a noarch
// package under noarch/, which is no repository of its own: the package is
// listed in each accepted architecture, so the first one that lists it
// answers and ref becomes that repository.
func (h *Handler) listedPackage(c *gin.Context, reg registries.Registry, ref *apkpackage.RepoRef, name, version string) (apkpackage.Package, error) {
	ctx := c.Request.Context()
	if ref.Arch != noArch {
		return h.Store.GetListedPackage(ctx, reg.TenantID, reg.ID, *ref, name, version)
	}
	for _, arch := range registries.ApkHostedArchitectures(reg.Settings) {
		listed := apkpackage.RepoRef{Branch: ref.Branch, Repo: ref.Repo, Arch: arch}
		pkg, err := h.Store.GetListedPackage(ctx, reg.TenantID, reg.ID, listed, name, version)
		if errors.Is(err, apkpackage.ErrNotFound) {
			continue
		}
		if err == nil && pkg.Arch != noArch {
			return apkpackage.Package{}, apkpackage.ErrNotFound
		}
		*ref = listed
		return pkg, err
	}
	return apkpackage.Package{}, apkpackage.ErrNotFound
}

// servePackage serves a .apk at its repository path: the repository the
// package is listed in (see listedPackage for noarch), and only a repository
// that serves an index serves packages.
func (h *Handler) servePackage(c *gin.Context, reg registries.Registry, ref apkpackage.RepoRef, file, name, version string) {
	ctx := c.Request.Context()
	pkg, err := h.listedPackage(c, reg, &ref, name, version)
	if errors.Is(err, apkpackage.ErrNotFound) || (err == nil && pkg.FileName() != file) {
		c.String(http.StatusNotFound, "unknown package")
		return
	}
	if err != nil {
		lookupFailed(c, "package "+file, err)
		return
	}
	if _, err := h.Store.ActiveSnapshot(ctx, reg.TenantID, reg.ID, ref); err != nil {
		if errors.Is(err, apkpackage.ErrNotFound) {
			c.String(http.StatusNotFound, "unknown package")
		} else {
			lookupFailed(c, "snapshot", err)
		}
		return
	}

	if c.Request.Method != http.MethodHead {
		h.flagBlocked(c, reg, pkg)
	}

	// The digest of the bytes is a strong validator: HEAD and conditional
	// requests are answered from the row without reading the object.
	c.Header("Cache-Control", "private, max-age=31536000, immutable")
	if api.WriteNotModified(c, `"`+pkg.SHA256+`"`, pkg.CreatedAt) {
		return
	}
	c.Header("Content-Type", "application/vnd.apk")
	c.Header("Accept-Ranges", "bytes")
	art := packageArtifact(reg, pkg)
	if c.Request.Method == http.MethodHead {
		present, err := h.Gateway.ExistsDirect(ctx, api.PrincipalFrom(c), art)
		if err == nil && !present {
			err = storage.ErrNotFound
		}
		if err != nil {
			h.packageUnavailable(c, file, err)
			return
		}
		c.Header("Content-Length", strconv.FormatInt(pkg.SizeBytes, 10))
		c.Status(http.StatusOK)
		c.Writer.WriteHeaderNow()
		return
	}

	rc, err := h.Gateway.GetDirect(ctx, api.PrincipalFrom(c), art)
	if err != nil {
		h.packageUnavailable(c, file, err)
		return
	}
	defer func() { _ = rc.Close() }()

	var n int64
	if c.GetHeader("Range") != "" || c.GetHeader("If-Range") != "" {
		// The storage layer streams whole objects, so a range is cut from a
		// temporary copy.
		if n = serveSpooled(c, rc, pkg.SizeBytes, pkg.CreatedAt); n < 0 {
			return
		}
	} else {
		c.Header("Content-Length", strconv.FormatInt(pkg.SizeBytes, 10))
		var copyErr error
		n, copyErr = io.Copy(c.Writer, rc)
		if copyErr != nil {
			slog.WarnContext(ctx, "apk hosted package copy interrupted", "package", file, "err", copyErr)
		}
	}
	if err := h.Usage.RecordRequest(ctx, reg.TenantID, apkPublishedEcosystem, n, true); err != nil {
		slog.WarnContext(ctx, "usage record failed", "err", err)
	}
}

// blockedFlagInterval is how long a flag in the audit log silences the next
// one for the same package.
const blockedFlagInterval = time.Hour

// flagBlocked records in the audit log that a package an administrator has
// blocked is still served. A listed package is not refused at download time: a
// 403 on one file aborts the whole install, and the signed index that lists it
// is not kurra's to edit. The block takes effect when the package is removed
// from the registry. The flag is repeated at most once per interval per
// package.
func (h *Handler) flagBlocked(c *gin.Context, reg registries.Registry, pkg apkpackage.Package) {
	if h.Gateway == nil || h.Gateway.Blocklist == nil {
		return
	}
	ctx := c.Request.Context()
	art := registry.Artifact{Ecosystem: registries.Apk, Name: pkg.Name, Version: pkg.Version}
	verdict, err := h.Gateway.Blocklist.Check(ctx, api.PrincipalFrom(c), art)
	if err != nil || verdict.Decision == policy.Allow {
		return
	}
	key := reg.ID + "/" + pkg.ID
	now := h.now()
	if last, ok := h.flagged.Load(key); ok && now.Sub(last.(time.Time)) < blockedFlagInterval {
		return
	}
	h.flagged.Store(key, now)
	h.report(ctx, reg, api.PrincipalFrom(c), hosted.Event{
		Kind: hosted.EventChange, Action: audit.ActionHostedBlockedServed, Name: pkg.Name, Version: versionLabel(pkg),
		Outcome: hosted.OutcomeRefused,
		Detail:  "decision=" + verdict.Decision.String() + " served=true",
	})
}

// packageUnavailable answers a failed read of a listed package's object: a
// tenant without a bucket gets its own error, and a missing object is damage
// (a 502), never a 404 that looks like a removal.
func (h *Handler) packageUnavailable(c *gin.Context, filename string, err error) {
	c.Writer.Header().Del("ETag")
	c.Writer.Header().Del("Last-Modified")
	switch {
	case api.IsBucketNotConfigured(err):
		c.String(api.BucketNotConfiguredStatus, api.BucketNotConfiguredMessage)
	case errors.Is(err, storage.ErrNotFound):
		slog.ErrorContext(c.Request.Context(), "apk hosted package missing for a stored row", "package", filename)
		c.String(http.StatusBadGateway, "package file unavailable")
	default:
		slog.WarnContext(c.Request.Context(), "apk hosted package read failed", "package", filename, "err", err)
		c.String(http.StatusBadGateway, "package file unavailable")
	}
}

// serveSpooled answers a Range request for an object the storage layer can
// only stream: the object is copied to a temporary file, which
// http.ServeContent can seek, and the answer is made from it. It returns the
// bytes written to the client, or -1 when nothing could be answered. want is
// the object's expected size; a copy of another size is a storage failure.
func serveSpooled(c *gin.Context, rc io.Reader, want int64, modTime time.Time) int64 {
	ctx := c.Request.Context()
	tmp, err := os.CreateTemp("", "kurra-apk-range-*")
	if err != nil {
		slog.WarnContext(ctx, "apk hosted range spool failed", "err", err)
		c.String(http.StatusBadGateway, "storage unavailable")
		return -1
	}
	defer func() {
		_ = tmp.Close()
		_ = os.Remove(tmp.Name())
	}()
	n, err := io.Copy(tmp, io.LimitReader(rc, want+1))
	if err != nil || n != want {
		slog.WarnContext(ctx, "apk hosted range spool incomplete", "got", n, "want", want, "err", err)
		c.String(http.StatusBadGateway, "storage unavailable")
		return -1
	}
	http.ServeContent(c.Writer, c.Request, "", modTime, tmp)
	return int64(max(c.Writer.Size(), 0))
}
