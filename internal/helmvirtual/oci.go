package helmvirtual

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/entitlement"
	"github.com/kurra-dev/kurra/internal/helmregistry"
	"github.com/kurra-dev/kurra/internal/manifesttag"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/storage"
)

// requireHostedRegistryLicensedForProtocol is
// requireHostedRegistryLicensed's (admin.go) counterpart for the actual
// OCI/classic wire traffic — rendered as a plain c.String 404, not the
// admin API's JSON api.WriteError/403, matching this file's own
// plaintext-error convention throughout (real Helm/OCI clients don't
// parse JSON error bodies). 404 rather than 403 deliberately: an
// unlicensed organization's registry should look like "no such
// registry" to a probing client, not confirm it exists but is locked.
// Only ever called from the *push* dispatch branches in
// helmRegistryOCIHandler below — pulls (manifest/blob GET, tags list)
// stay ungated so a downgraded organization's already-pushed charts keep
// serving.
func requireHostedRegistryLicensedForProtocol(c *gin.Context, entitlementChecker entitlement.Checker) bool {
	orgID := api.PrincipalFrom(c).OrganizationID
	licensed, err := entitlementChecker.HasFeature(c.Request.Context(), orgID, entitlement.FeatureHostedRegistry)
	if err != nil {
		c.String(http.StatusInternalServerError, "entitlement lookup failed")
		return false
	}
	if !licensed {
		c.String(http.StatusNotFound, "not found")
		return false
	}
	return true
}

// helmRegistryCacheTTL mirrors kurra's own upstream-hostname-cache
// tradeoff — see its doc in internal/api/oci.go.
const helmRegistryCacheTTL = 30 * time.Second

// helmRegistryCache is a short-TTL read-through cache over
// helmregistry.Store, the same shape as kurra's own upstreamCache.
type helmRegistryCache struct {
	store helmregistry.Store

	mu      sync.Mutex
	entries map[string]cachedHelmRegistry
}

type cachedHelmRegistry struct {
	registry  helmregistry.Registry
	found     bool
	expiresAt time.Time
}

func newHelmRegistryCache(store helmregistry.Store) *helmRegistryCache {
	return &helmRegistryCache{store: store, entries: make(map[string]cachedHelmRegistry)}
}

func (c *helmRegistryCache) get(ctx context.Context, hostname string) (helmregistry.Registry, bool) {
	c.mu.Lock()
	entry, ok := c.entries[hostname]
	c.mu.Unlock()
	if ok && time.Now().Before(entry.expiresAt) {
		return entry.registry, entry.found
	}

	reg, err := c.store.GetRegistryByHostname(ctx, hostname)
	found := err == nil
	if err != nil && !errors.Is(err, helmregistry.ErrNotFound) {
		slog.ErrorContext(ctx, "helm registry lookup failed", "hostname", hostname, "err", err)
	}

	c.mu.Lock()
	c.entries[hostname] = cachedHelmRegistry{registry: reg, found: found, expiresAt: time.Now().Add(helmRegistryCacheTTL)}
	c.mu.Unlock()

	return reg, found
}

// indexCacheTTL bounds how stale a generated index.yaml can be — short
// enough that a chart upload (admin.go's UploadChartHandler) is visible
// via `helm repo update` promptly, long enough to spare a full helm_charts
// table scan on every request. Not a full invalidation design — the
// upload handler doesn't reach into this cache to invalidate it eagerly —
// same tradeoff kurra's own upstreamCacheTTL doc comment accepts for
// hostname lookups.
const indexCacheTTL = 10 * time.Second

// indexCache is a short-TTL cache of generated index.yaml bytes, keyed by
// registry ID — shares helmRegistryCache's shape.
type indexCache struct {
	mu      sync.Mutex
	entries map[string]cachedIndex
}

type cachedIndex struct {
	body      []byte
	expiresAt time.Time
}

func newIndexCache() *indexCache {
	return &indexCache{entries: make(map[string]cachedIndex)}
}

func (c *indexCache) get(registryID string) ([]byte, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	entry, ok := c.entries[registryID]
	if !ok || time.Now().After(entry.expiresAt) {
		return nil, false
	}
	return entry.body, true
}

func (c *indexCache) set(registryID string, body []byte) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.entries[registryID] = cachedIndex{body: body, expiresAt: time.Now().Add(indexCacheTTL)}
}

// helmRegistryEngine builds a throwaway gin engine serving exactly one
// resolved virtual Helm registry — both the OCI (/v2/...) wire protocol
// (this file) and the classic index.yaml protocol (classic.go) on the one
// hostname. Mirrors kurra's own ociEngine shape and its doc comment's
// rationale for being built fresh per request; idx is NOT rebuilt per
// request the way the engine itself is — it's threaded down from
// Hosted's own longer-lived scope.
func helmRegistryEngine(deps Deps, reg helmregistry.Registry, idx *indexCache) *gin.Engine {
	engine := gin.New()
	engine.Use(api.RequestLogger(), gin.Recovery())
	engine.Any("/v2/*rest", api.WithOCIAuth(deps.Tokens, deps.PermissionResolver), api.RequireHostTenant(reg.TenantID), api.TenantRateLimit(deps.Deps), helmRegistryOCIHandler(reg.ID, deps))
	registerHelmClassicRoutes(engine, deps, reg, idx)
	return engine
}

// helmRegistryOCIHandler is helmRegistryEngine's OCI dispatcher — a
// separate implementation from kurra's own OCI mirror handler, not a mode
// flag bolted onto it, so nothing here can affect the mirror path real
// tenant traffic depends on today, and there's no path where a nil/absent
// upstream adapter could get called: a virtual registry never has one.
// Reuses api.OCIParsePath/OCIIsDigest/OCIRequirePush/OCIUploadInitHandler/
// OCIUploadFinalizeHandler/OCITokenHandler directly — all already
// upstream-agnostic, exported from internal/api specifically for this
// reuse.
func helmRegistryOCIHandler(registryID string, deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		if !strings.HasPrefix(c.Request.URL.Path, "/v2/") {
			c.AbortWithStatus(http.StatusNotFound)
			return
		}
		path := strings.TrimPrefix(c.Request.URL.Path, "/v2/")

		parsed, ok := api.OCIParsePath(path)
		if !ok {
			c.String(http.StatusNotFound, "unrecognized OCI distribution path")
			return
		}

		switch parsed.Kind {
		case api.OCIKindProbe:
			if c.Request.Method != http.MethodGet {
				c.AbortWithStatus(http.StatusNotFound)
				return
			}
			c.Status(http.StatusOK)

		case api.OCIKindTags:
			if c.Request.Method != http.MethodGet {
				c.AbortWithStatus(http.StatusNotFound)
				return
			}
			helmVirtualTagsHandler(c, deps, registryID, parsed)

		case api.OCIKindManifests:
			if c.Request.Method == http.MethodPut {
				if !api.OCIRequirePush(c) {
					return
				}
				if !requireHostedRegistryLicensedForProtocol(c, deps.Entitlement) {
					return
				}
				helmVirtualManifestPutHandler(c, deps, registryID, parsed)
				return
			}
			if c.Request.Method != http.MethodGet {
				c.AbortWithStatus(http.StatusNotFound)
				return
			}
			helmVirtualManifestGetHandler(c, deps, registryID, parsed)

		case api.OCIKindBlobs:
			if c.Request.Method != http.MethodGet {
				c.AbortWithStatus(http.StatusNotFound)
				return
			}
			helmVirtualBlobGetHandler(c, deps, registryID, parsed)

		case api.OCIKindUploadInit:
			if c.Request.Method != http.MethodPost {
				c.AbortWithStatus(http.StatusNotFound)
				return
			}
			if !api.OCIRequirePush(c) {
				return
			}
			if !requireHostedRegistryLicensedForProtocol(c, deps.Entitlement) {
				return
			}
			api.OCIUploadInitHandler(c, parsed.Repo)

		case api.OCIKindUploadFinalize:
			if c.Request.Method != http.MethodPut {
				c.AbortWithStatus(http.StatusNotFound)
				return
			}
			if !api.OCIRequirePush(c) {
				return
			}
			if !requireHostedRegistryLicensedForProtocol(c, deps.Entitlement) {
				return
			}
			api.OCIUploadFinalizeHandler(c, api.Deps{Gateway: deps.Gateway, PresignTTL: deps.PresignTTL}, "helm", registryID, parsed)

		case api.OCIKindToken:
			if c.Request.Method != http.MethodGet && c.Request.Method != http.MethodPost {
				c.AbortWithStatus(http.StatusNotFound)
				return
			}
			api.OCITokenHandler(c)
		}
	}
}

// helmVirtualTagsHandler serves GET /v2/<repo>/tags/list from
// manifesttag.Store — a virtual registry has no upstream to live-proxy
// this to, unlike kurra's own OCI mirror tags case.
func helmVirtualTagsHandler(c *gin.Context, deps Deps, registryID string, parsed api.OCIParsedPath) {
	tags, err := deps.ManifestTags.ListTags(c.Request.Context(), registryID)
	if err != nil {
		c.String(http.StatusInternalServerError, "list tags failed")
		return
	}

	names := make([]string, 0, len(tags))
	for _, t := range tags {
		if t.Repository == parsed.Repo {
			names = append(names, t.TagName)
		}
	}
	c.JSON(http.StatusOK, gin.H{"name": parsed.Repo, "tags": names})
}

// helmVirtualManifestGetHandler serves a manifest GET, digest- or
// tag-addressed. Uses Gateway.GetDirect rather than a mirror-fallback
// fetch since a virtual registry has no upstream adapter to fall back to
// on a miss — GetDirect returns storage.ErrNotFound cleanly instead.
func helmVirtualManifestGetHandler(c *gin.Context, deps Deps, registryID string, parsed api.OCIParsedPath) {
	principal := api.PrincipalFrom(c)
	ctx := c.Request.Context()

	digest := parsed.Ref
	if !api.OCIIsDigest(digest) {
		tag, err := deps.ManifestTags.ResolveTag(ctx, registryID, parsed.Repo, parsed.Ref)
		if errors.Is(err, manifesttag.ErrNotFound) {
			c.String(http.StatusNotFound, "tag not found")
			return
		}
		if err != nil {
			c.String(http.StatusInternalServerError, "tag resolve failed")
			return
		}
		digest = tag.Digest
	}
	// digest is either the client-supplied ref itself (when it looked
	// digest-shaped) or a tag resolved from our own store — either way it
	// becomes a storage-key segment below (registry.Artifact.Path never
	// strips ".."), so it must be validated as a real digest regardless
	// of which branch produced it, same as internal/api/oci.go's own
	// mirror handlers already do.
	if !api.IsValidOCIDigest(digest) {
		c.String(http.StatusBadRequest, "invalid digest")
		return
	}

	art := registry.Artifact{Ecosystem: "helm", Name: parsed.Repo, Path: "manifests/" + digest, UpstreamID: registryID}
	rc, err := deps.Gateway.GetDirect(ctx, principal, art)
	if errors.Is(err, storage.ErrNotFound) {
		c.String(http.StatusNotFound, "manifest not found")
		return
	}
	if err != nil {
		c.String(http.StatusInternalServerError, "manifest read failed")
		return
	}
	defer func() { _ = rc.Close() }()

	body, err := io.ReadAll(rc)
	if err != nil {
		slog.WarnContext(ctx, "manifest read failed", "name", parsed.Repo, "err", err)
		c.String(http.StatusInternalServerError, "manifest read failed")
		return
	}

	if mt := api.OCIManifestMediaType(body); mt != "" {
		c.Header("Content-Type", mt)
	}
	c.Header("Docker-Content-Digest", digest)
	c.Data(http.StatusOK, "", body)

	if err := deps.Usage.RecordRequest(ctx, principal.TenantID, "helm", int64(len(body)), true); err != nil {
		slog.WarnContext(ctx, "usage record failed", "err", err)
	}
}

// helmVirtualManifestPutHandler handles a manifest push: PUT
// /v2/<repo>/manifests/<ref>, where ref may be a digest OR a tag — unlike
// kurra's own OCI mirror manifest push, which rejects tag-addressed push
// (a mirror has no tag->digest index of its own to update). Otherwise the
// same body-read/blob-verify/sha256/store sequence.
func helmVirtualManifestPutHandler(c *gin.Context, deps Deps, registryID string, parsed api.OCIParsedPath) {
	body, err := io.ReadAll(http.MaxBytesReader(c.Writer, c.Request.Body, ociMaxManifestBytes))
	if err != nil {
		c.String(http.StatusBadRequest, "manifest body too large or unreadable")
		return
	}

	principal := api.PrincipalFrom(c)
	ctx := c.Request.Context()
	for _, match := range api.OCIManifestDigestPattern.FindAllStringSubmatch(string(body), -1) {
		digest := match[1]
		blobArt := registry.Artifact{Ecosystem: "helm", Name: parsed.Repo, Path: "blobs/" + digest, UpstreamID: registryID}
		exists, err := deps.Gateway.ExistsDirect(ctx, principal, blobArt)
		if api.IsBucketNotConfigured(err) {
			c.String(api.BucketNotConfiguredStatus, api.BucketNotConfiguredMessage)
			return
		}
		if err != nil {
			c.String(http.StatusInternalServerError, "blob existence check failed")
			return
		}
		if !exists {
			c.String(http.StatusBadRequest, "referenced blob %s does not exist", digest)
			return
		}
	}

	sum := sha256.Sum256(body)
	digest := "sha256:" + hex.EncodeToString(sum[:])
	art := registry.Artifact{Ecosystem: "helm", Name: parsed.Repo, Path: "manifests/" + digest, UpstreamID: registryID}
	if _, err := deps.Gateway.PutDirect(ctx, principal, art, bytes.NewReader(body)); err != nil {
		if api.IsBucketNotConfigured(err) {
			c.String(api.BucketNotConfiguredStatus, api.BucketNotConfiguredMessage)
			return
		}
		c.String(http.StatusInternalServerError, "manifest write failed")
		return
	}

	if !api.OCIIsDigest(parsed.Ref) {
		// Captured before the upsert below overwrites it — this is the
		// only chance to know what the tag used to point at.
		var oldDigest string
		if old, err := deps.ManifestTags.ResolveTag(ctx, registryID, parsed.Repo, parsed.Ref); err == nil {
			oldDigest = old.Digest
		}

		mediaType := api.OCIManifestMediaType(body)
		if _, err := deps.ManifestTags.UpsertTag(ctx, registryID, parsed.Repo, parsed.Ref, digest, mediaType, int64(len(body))); err != nil {
			c.String(http.StatusInternalServerError, "tag index write failed")
			return
		}

		// Best-effort, detached from the request — see gc.go. Only when
		// the tag actually repointed to different content; re-pushing
		// identical bytes is a no-op here.
		gcCtx := context.WithoutCancel(ctx)
		if oldDigest != "" && oldDigest != digest {
			go gcOrphanedOCIManifest(gcCtx, deps, principal, registryID, parsed.Repo, oldDigest)
		}

		// Makes this chart show up in GET /index.yaml too — see sync.go.
		go syncClassicCatalogFromOCIPush(gcCtx, deps, principal, registryID, parsed.Repo, body)
	}

	c.Header("Docker-Content-Digest", digest)
	c.Header("Location", "/v2/"+parsed.Repo+"/manifests/"+digest)
	c.AbortWithStatus(http.StatusCreated)
}

// helmVirtualBlobGetHandler mirrors kurra's own OCI blob GET's
// presign-first posture, falling back to Gateway.GetDirect (streamed
// directly) — the same "no upstream adapter to fall back to" reasoning as
// helmVirtualManifestGetHandler.
func helmVirtualBlobGetHandler(c *gin.Context, deps Deps, registryID string, parsed api.OCIParsedPath) {
	// Blobs are always digest-addressed per the OCI distribution spec —
	// never a tag — and parsed.Ref becomes a storage-key segment below
	// (registry.Artifact.Path never strips ".."), so it must be a real
	// digest, same guard internal/api/oci.go's own blob GET applies.
	if !api.IsValidOCIDigest(parsed.Ref) {
		c.String(http.StatusBadRequest, "invalid digest")
		return
	}
	principal := api.PrincipalFrom(c)
	art := registry.Artifact{Ecosystem: "helm", Name: parsed.Repo, Path: "blobs/" + parsed.Ref, UpstreamID: registryID}

	if url, ok, err := deps.Gateway.PresignGet(c.Request.Context(), principal, art, deps.PresignTTL); err == nil && ok {
		c.Header("Location", url)
		c.AbortWithStatus(http.StatusTemporaryRedirect)
		return
	}

	rc, err := deps.Gateway.GetDirect(c.Request.Context(), principal, art)
	if errors.Is(err, storage.ErrNotFound) {
		c.String(http.StatusNotFound, "blob not found")
		return
	}
	if err != nil {
		c.String(http.StatusInternalServerError, "blob read failed")
		return
	}
	defer func() { _ = rc.Close() }()

	n, copyErr := io.Copy(c.Writer, rc)
	if copyErr != nil {
		slog.WarnContext(c.Request.Context(), "blob copy interrupted", "name", parsed.Repo, "err", copyErr)
	}
	if err := deps.Usage.RecordRequest(c.Request.Context(), principal.TenantID, "helm", n, true); err != nil {
		slog.WarnContext(c.Request.Context(), "usage record failed", "err", err)
	}
}

// ociMaxManifestBytes mirrors kurra's own OCI mirror's limit — real
// manifests are KB-sized; this is generous headroom, not a real limit.
const ociMaxManifestBytes = 4 << 20
