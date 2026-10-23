// Package apthosted serves the apt registries of kind hosted: kurra is the
// origin for the packages uploaded to them, and a miss is a 404, never a fetch
// from another repository. Handler satisfies api.AptHosted. apt has no push
// protocol (a repository is a tree of index files and .deb files that a tool
// such as apt-ftparchive or reprepro generates), so the write side is an
// /api/v1 admin endpoint (RegisterRoutes) and kurra generates the indexes and
// the Release file itself. See docs/apt/README.md.
//
// Signing: kurra never signs and holds no private key. A registry with the
// "tenant" signing mode generates every Release file as a pending snapshot that
// is not served; the tenant signs it elsewhere and uploads the detached
// signature (Release.gpg) and the cleartext signed copy (InRelease), which kurra
// verifies against the public keys registered on the registry and then serves
// verbatim next to the Release file they sign.
//
// Binary packages only: source packages, .udeb and .ddeb files are not hosted,
// so the repository has no Sources indexes, no debian-installer indexes and
// apt-get source finds nothing to fetch.
package apthosted

import (
	"errors"
	"log/slog"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/aptpackage"
	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/config"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/entitlement"
	"github.com/kurra-dev/kurra/internal/hosted"
	"github.com/kurra-dev/kurra/internal/policy"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/reservations"
	"github.com/kurra-dev/kurra/internal/signingkeys"
	"github.com/kurra-dev/kurra/internal/storage"
	"github.com/kurra-dev/kurra/internal/usage"
)

// aptPublishedEcosystem is the ecosystem name uploaded packages carry in the
// catalog, distinct from the mirror's "apt". Reads are metered under the
// registry's own ecosystem.
const aptPublishedEcosystem = "apt-published"

// byHashRetention is how many previously active snapshots of a suite still
// answer by-hash requests, besides the active one: a client that fetched a
// Release file just before the suite changed finds the index files it names.
const byHashRetention = 3

var (
	suitePattern     = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._+-]{0,63}$`)
	componentPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9._+-]{0,63}$`)
	archDirPattern   = regexp.MustCompile(`^binary-[a-z0-9][a-z0-9-]*$`)
	packagesNames    = map[string]bool{"Packages": true, "Packages.gz": true, "Packages.xz": true}
	hexPattern       = regexp.MustCompile(`^[0-9a-f]+$`)
	poolFilename     = regexp.MustCompile(`^([a-z0-9][a-z0-9+.-]+)_([^_/]+)_([a-z0-9][a-z0-9-]*)\.deb$`)
)

// Handler serves hosted apt registries from a Store, a Gateway (for package and
// index storage) and Usage (for metering).
type Handler struct {
	Store   aptpackage.Store
	Gateway *cache.Gateway
	Usage   usage.Store
	// Keys holds the public keys registered on each registry: the signatures
	// of a Release file must verify against them.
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
	// MaxUploadBytes caps one .deb; 0 means config.DefaultAptMaxUploadBytes.
	MaxUploadBytes int64
	// Now is the clock, for tests; nil means time.Now.
	Now func() time.Time

	// flagged remembers when a blocked package's download was last flagged.
	flagged sync.Map
}

var _ api.AptHosted = (*Handler)(nil)

// Governed reports whether the handler was built with a Governance.
func (h *Handler) Governed() bool { return h.Governance != nil }

func (h *Handler) maxUploadBytes() int64 {
	if h.MaxUploadBytes > 0 {
		return h.MaxUploadBytes
	}
	return config.DefaultAptMaxUploadBytes
}

// ServePath dispatches repoRelativePath across the registry's dists/ documents,
// its pool/ files and its key. It reports false for any other path, which the
// caller answers with a 404.
func (h *Handler) ServePath(c *gin.Context, reg registries.Registry, repoRelativePath string) bool {
	if repoRelativePath == "key.pgp" {
		h.serveKey(c, reg)
		return true
	}
	if rest, ok := strings.CutPrefix(repoRelativePath, "dists/"); ok {
		return h.serveDist(c, reg, rest)
	}
	if strings.HasPrefix(repoRelativePath, "pool/") {
		h.servePool(c, reg, repoRelativePath)
		return true
	}
	return false
}

// serveDist serves a path under dists/. rest starts with the suite.
func (h *Handler) serveDist(c *gin.Context, reg registries.Registry, rest string) bool {
	suite, tail, ok := strings.Cut(rest, "/")
	if !ok || !suitePattern.MatchString(suite) {
		return false
	}
	switch tail {
	case "Release", "InRelease", "Release.gpg":
		h.serveRelease(c, reg, suite, tail)
		return true
	}
	parts := strings.Split(tail, "/")
	switch {
	case len(parts) == 3 && componentPattern.MatchString(parts[0]) && archDirPattern.MatchString(parts[1]) && packagesNames[parts[2]]:
		h.serveIndex(c, reg, suite, tail)
		return true
	case len(parts) == 5 && componentPattern.MatchString(parts[0]) && archDirPattern.MatchString(parts[1]) && parts[2] == "by-hash" &&
		(parts[3] == "SHA256" || parts[3] == "SHA512") && hexPattern.MatchString(parts[4]):
		h.serveByHash(c, reg, suite, parts[0]+"/"+parts[1], parts[3], parts[4])
		return true
	}
	return false
}

// lookupFailed answers a store error with a 502 and never falls back to
// another repository.
func lookupFailed(c *gin.Context, what string, err error) {
	slog.WarnContext(c.Request.Context(), "apt hosted lookup failed", "what", what, "err", err)
	c.String(http.StatusBadGateway, "lookup failed")
}

func (h *Handler) storageFailed(c *gin.Context, what, name string, err error) {
	if api.IsBucketNotConfigured(err) {
		c.String(api.BucketNotConfiguredStatus, api.BucketNotConfiguredMessage)
		return
	}
	slog.WarnContext(c.Request.Context(), "apt hosted storage read failed", "what", what, "file", name, "err", err)
	c.String(http.StatusBadGateway, "storage unavailable")
}

// activeSnapshot loads the snapshot the suite serves, first bringing the
// suite's snapshots up to date. With tenant signing that only ever adds a
// pending snapshot, so a failure to regenerate is logged and the active one
// keeps serving; without it the active snapshot is the regenerated one, so
// the failure is the answer.
func (h *Handler) activeSnapshot(c *gin.Context, reg registries.Registry, suite string) (aptpackage.Snapshot, bool) {
	ctx := c.Request.Context()
	if err := h.regenerate(ctx, reg, suite); err != nil {
		if registries.AptSigning(reg.Settings) != registries.SigningTenant {
			if api.IsBucketNotConfigured(err) {
				c.String(api.BucketNotConfiguredStatus, api.BucketNotConfiguredMessage)
				return aptpackage.Snapshot{}, false
			}
			lookupFailed(c, "regenerate", err)
			return aptpackage.Snapshot{}, false
		}
		slog.WarnContext(ctx, "apt hosted regeneration failed", "registry_id", reg.ID, "suite", suite, "err", err)
	}
	snap, err := h.Store.ActiveSnapshot(ctx, reg.TenantID, reg.ID, suite)
	switch {
	case errors.Is(err, aptpackage.ErrNotFound):
		if _, serr := h.Store.GetSuite(ctx, reg.TenantID, reg.ID, suite); serr == nil {
			c.String(http.StatusNotFound, "this suite has no signed Release yet")
		} else {
			c.String(http.StatusNotFound, "unknown suite")
		}
		return aptpackage.Snapshot{}, false
	case err != nil:
		lookupFailed(c, "snapshot", err)
		return aptpackage.Snapshot{}, false
	}
	return snap, true
}

// snapshotTime is the Last-Modified of a snapshot's files: the Date of its
// Release file. Every snapshot's Date is later than the one before, by at
// least a second, so a client that sends If-Modified-Since never takes a
// changed Release for an unchanged one, which the activation time, shared by
// two changes made within one second, could not promise.
func snapshotTime(s aptpackage.Snapshot) time.Time { return s.Date }

// serveRelease serves the suite's Release file or one of the tenant's
// signatures of it, byte for byte.
func (h *Handler) serveRelease(c *gin.Context, reg registries.Registry, suite, name string) {
	snap, ok := h.activeSnapshot(c, reg, suite)
	if !ok {
		return
	}
	body, contentType := snap.Release, "text/plain; charset=utf-8"
	switch name {
	case "Release.gpg":
		body, contentType = snap.ReleaseGPG, "application/pgp-signature"
	case "InRelease":
		body = snap.InRelease
	}
	if len(body) == 0 {
		c.String(http.StatusNotFound, "this suite has no "+name)
		return
	}
	c.Header("Cache-Control", "private, no-cache")
	api.ServeBuffered(c, contentType, bodyETag(body), snapshotTime(snap), body)
}

// serveKey serves the public keys registered on the registry, armored, for a
// client that takes the repository key from a URL (Signed-By: key.pgp).
func (h *Handler) serveKey(c *gin.Context, reg registries.Registry) {
	keys, err := h.Keys.List(c.Request.Context(), reg.TenantID, reg.ID)
	if err != nil {
		lookupFailed(c, "keys", err)
		return
	}
	var body strings.Builder
	for _, k := range keys {
		if k.RevokedAt != nil || k.KeyType == signingkeys.KeyTypeRSA {
			continue
		}
		body.WriteString(strings.TrimSpace(k.PublicKey))
		body.WriteString("\n")
	}
	if body.Len() == 0 {
		c.String(http.StatusNotFound, "no signing key is registered on this repository")
		return
	}
	c.Header("Cache-Control", "private, no-cache")
	api.ServeBuffered(c, "application/pgp-keys", bodyETag([]byte(body.String())), time.Time{}, []byte(body.String()))
}

// indexContentType is the content type of a generated index by its name.
func indexContentType(path string) string {
	switch {
	case strings.HasSuffix(path, ".gz"):
		return "application/gzip"
	case strings.HasSuffix(path, ".xz"):
		return "application/x-xz"
	}
	return "text/plain; charset=utf-8"
}

// serveIndex serves a Packages file by its path, from the active snapshot.
func (h *Handler) serveIndex(c *gin.Context, reg registries.Registry, suite, path string) {
	snap, ok := h.activeSnapshot(c, reg, suite)
	if !ok {
		return
	}
	for _, f := range snap.Files {
		if f.Path == path {
			c.Header("Cache-Control", "private, no-cache")
			h.serveBlob(c, reg, f, indexContentType(path), snapshotTime(snap))
			return
		}
	}
	c.String(http.StatusNotFound, "no such index file")
}

// serveByHash serves an index file by its checksum, from the suite's active
// snapshot or one of the last few it replaced. dir is "<component>/binary-<arch>".
func (h *Handler) serveByHash(c *gin.Context, reg registries.Registry, suite, dir, algorithm, hash string) {
	ctx := c.Request.Context()
	if _, ok := h.activeSnapshot(c, reg, suite); !ok {
		return
	}
	recent, err := h.Store.RecentSnapshots(ctx, reg.TenantID, reg.ID, suite, 4*byHashRetention)
	if err != nil {
		lookupFailed(c, "snapshots", err)
		return
	}
	retired := 0
	for _, s := range recent {
		switch {
		case s.State == aptpackage.SnapshotActive:
		case s.State == aptpackage.SnapshotRetired && s.ActivatedAt != nil && retired < byHashRetention:
			retired++
		default:
			continue
		}
		for _, f := range s.Files {
			sum := f.SHA256
			if algorithm == "SHA512" {
				sum = f.SHA512
			}
			if sum == hash && strings.HasPrefix(f.Path, dir+"/") && !strings.Contains(strings.TrimPrefix(f.Path, dir+"/"), "/") {
				c.Header("Cache-Control", "private, max-age=31536000, immutable")
				h.serveBlob(c, reg, f, indexContentType(f.Path), time.Time{})
				return
			}
		}
	}
	c.String(http.StatusNotFound, "no such index file")
}

// serveBlob serves a generated index file from storage. Its checksum is a
// strong validator, so a conditional request is answered without reading the
// object.
func (h *Handler) serveBlob(c *gin.Context, reg registries.Registry, f aptpackage.IndexFile, contentType string, modTime time.Time) {
	// An index is part of the signed snapshot and is never redirected or
	// held back by a package block.
	api.ServeHostedFile(c, h.Gateway, api.HostedFile{
		Registry: reg, Artifact: registry.Artifact{Ecosystem: aptPublishedEcosystem, Path: f.Path, StorageKey: aptpackage.IndexKey(reg.ID, f.SHA256)},
		Name: "index", Size: f.Size, ETag: `"` + f.SHA256 + `"`, ModTime: modTime,
		ContentType: contentType, Class: registries.RouteMetadata,
	}, api.HostedHooks{
		OwnBlocklistPolicy: true,
		Failed: func(err error) {
			if errors.Is(err, storage.ErrNotFound) {
				slog.ErrorContext(c.Request.Context(), "apt hosted index file missing for a snapshot", "registry_id", reg.ID, "file", f.Path)
				c.String(http.StatusBadGateway, "index file unavailable")
				return
			}
			h.storageFailed(c, "index", f.Path, err)
		},
	})
}

// packageArtifact is the gateway artifact of a package file: its key is derived
// from the content digest, under the registry's storage prefix.
func packageArtifact(reg registries.Registry, p aptpackage.Package) registry.Artifact {
	return registry.Artifact{
		Ecosystem:  aptPublishedEcosystem,
		Name:       p.Name,
		Version:    p.Version + "/" + p.Arch,
		Path:       "apt",
		StorageKey: aptpackage.PoolKey(reg.ID, p.SHA256),
	}
}

// servePool serves a .deb at its pool path. The path must be the one the
// package is listed under, so a package has one URL.
func (h *Handler) servePool(c *gin.Context, reg registries.Registry, path string) {
	file := path[strings.LastIndex(path, "/")+1:]
	m := poolFilename.FindStringSubmatch(file)
	if m == nil {
		c.String(http.StatusNotFound, "unknown package")
		return
	}
	ctx := c.Request.Context()
	pkg, err := h.Store.GetPackage(ctx, reg.TenantID, reg.ID, m[1], m[2], m[3])
	if errors.Is(err, aptpackage.ErrNotFound) || (err == nil && pkg.PoolPath() != path) {
		c.String(http.StatusNotFound, "unknown package")
		return
	}
	if err != nil {
		lookupFailed(c, "package "+file, err)
		return
	}

	if c.Request.Method != http.MethodHead {
		h.flagBlocked(c, reg, pkg)
	}

	// The digest of the bytes is a strong validator: HEAD and conditional
	// requests are answered from the row without reading the object.
	c.Header("Cache-Control", "private")
	api.ServeHostedFile(c, h.Gateway, api.HostedFile{
		Registry: reg, Artifact: packageArtifact(reg, pkg), Name: pkg.Name, Version: pkg.Version,
		Size: pkg.SizeBytes, ETag: `"` + pkg.SHA256 + `"`, ModTime: pkg.CreatedAt,
		ContentType: "application/vnd.debian.binary-package", Class: registries.RouteArtifact,
	}, api.HostedHooks{
		OwnBlocklistPolicy: true,
		Failed:             func(err error) { h.packageUnavailable(c, file, err) },
		Meter:              func(n int64, redirected bool) { h.meterRead(c, reg, pkg, n, redirected) },
	})
}

// meterRead meters a package download through the governance seam, or the
// usage recorder when there is none, under the registry's ecosystem. bytes
// are the bytes streamed, or the package's size when the download was
// redirected to storage. A request that served no bytes is not a download.
func (h *Handler) meterRead(c *gin.Context, reg registries.Registry, pkg aptpackage.Package, bytes int64, redirected bool) {
	if bytes <= 0 {
		return
	}
	ctx := c.Request.Context()
	if h.Governance != nil {
		h.report(ctx, reg, api.PrincipalFrom(c), hosted.Event{Kind: hosted.EventRead, Name: pkg.Name, Version: versionLabel(pkg), Bytes: bytes, Redirected: redirected})
		return
	}
	hosted.MeterRead(ctx, h.Usage, reg, bytes, redirected)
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
func (h *Handler) flagBlocked(c *gin.Context, reg registries.Registry, pkg aptpackage.Package) {
	if h.Gateway == nil || h.Gateway.Blocklist == nil {
		return
	}
	ctx := c.Request.Context()
	art := registry.Artifact{Ecosystem: string(ecosystem.Apt), Name: pkg.Name, Version: pkg.Version}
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
		slog.ErrorContext(c.Request.Context(), "apt hosted package missing for a stored row", "package", filename)
		c.String(http.StatusBadGateway, "package file unavailable")
	default:
		slog.WarnContext(c.Request.Context(), "apt hosted package read failed", "package", filename, "err", err)
		c.String(http.StatusBadGateway, "package file unavailable")
	}
}
