package api

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/therealgambo/cachegate/internal/auth"
	"github.com/therealgambo/cachegate/internal/registry"
	ociregistry "github.com/therealgambo/cachegate/internal/registry/oci"
	"github.com/therealgambo/cachegate/internal/tenancy"
	"github.com/therealgambo/cachegate/internal/upstream"
)

// withOCIAuth accepts either a bearer token (cachegate's own clients) or
// HTTP Basic with the token as the password — `docker login`/`helm
// registry login` both store credentials and send them as Basic once a
// 401 challenges them to, so `docker login -u x -p <cachegate-token>
// <host>` (any non-empty username) makes a real client authenticate
// successfully.
//
// On failure this runs the real OCI distribution-spec challenge —
// `WWW-Authenticate: Bearer realm="…/v2/token",service="…"[,scope="…"]`
// (see ociChallenge) — pointing clients at ociTokenHandler, dispatched
// from ociMirrorHandler as ociKindToken. That endpoint re-verifies
// whatever credential it's given through this same middleware and echoes
// it back rather than minting a new persisted token — see its doc for
// why. cachegate's own *upstream* fetch is still always anonymous
// regardless — see internal/registry/oci's Fetch doc comment for that
// separate, still real limitation.
func withOCIAuth(tokens auth.TokenStore) gin.HandlerFunc {
	return func(c *gin.Context) {
		token, ok := bearerToken(c.Request)
		if !ok || token == "" {
			token, ok = basicPasswordToken(c.Request)
		}
		if !ok || token == "" {
			c.Header("WWW-Authenticate", ociChallenge(c))
			c.String(http.StatusUnauthorized, "missing or malformed Authorization header")
			c.Abort()
			return
		}

		principal, err := tokens.VerifyToken(c.Request.Context(), token)
		if err != nil {
			c.Header("WWW-Authenticate", ociChallenge(c))
			c.String(http.StatusUnauthorized, "invalid or revoked token")
			c.Abort()
			return
		}
		c.Set(principalContextKey, principal)
		c.Next()
	}
}

// ociChallengeActions maps an OCI request method to the distribution-spec
// scope actions a client needs for it — "pull,push" (not bare "push") for
// a write, since Docker Hub's own convention lets a client that can push
// also check for existing blobs/manifests first.
func ociChallengeActions(method string) string {
	switch method {
	case http.MethodPost, http.MethodPut:
		return "pull,push"
	default:
		return "pull"
	}
}

// ociChallenge builds the WWW-Authenticate header value withOCIAuth
// challenges an unauthenticated/invalid request with:
// `Bearer realm="…/v2/token",service="…"[,scope="repository:<repo>:<actions>"]`
// per the OCI distribution-spec token-auth spec
// (distribution.github.io/distribution/spec/auth/token). scope is
// included only when the request names a repository — never on the bare
// /v2/ probe or /v2/token itself — matching real registries.
func ociChallenge(c *gin.Context) string {
	realm := selfBaseURL(c) + "/v2/token"
	service := c.Request.Host
	challenge := fmt.Sprintf(`Bearer realm=%q,service=%q`, realm, service)

	path := strings.TrimPrefix(c.Request.URL.Path, "/v2/")
	parsed, ok := ociParsePath(path)
	if !ok || parsed.repo == "" {
		return challenge
	}
	switch parsed.kind {
	case ociKindManifests, ociKindBlobs, ociKindTags, ociKindUploadInit, ociKindUploadFinalize:
		scope := fmt.Sprintf("repository:%s:%s", parsed.repo, ociChallengeActions(c.Request.Method))
		return challenge + fmt.Sprintf(`,scope=%q`, scope)
	default:
		return challenge
	}
}

// ociAcceptManifests mirrors internal/registry/oci's manifest Accept list,
// for the live-proxied (tag-addressed) manifest path this file owns.
const ociAcceptManifests = "application/vnd.oci.image.manifest.v1+json, " +
	"application/vnd.oci.image.index.v1+json, " +
	"application/vnd.docker.distribution.manifest.v2+json, " +
	"application/vnd.docker.distribution.manifest.list.v2+json, */*"

// upstreamCacheTTL bounds how stale a hostname→upstream lookup can be —
// short enough that a newly created/deleted upstream (internal/api's admin
// endpoints) takes effect quickly, long enough to spare a DB round trip on
// every OCI request. Not a full invalidation design; that isn't needed yet.
const upstreamCacheTTL = 30 * time.Second

// upstreamCache is a short-TTL read-through cache over upstream.Store.
type upstreamCache struct {
	store upstream.Store

	mu      sync.Mutex
	entries map[string]cachedUpstream
}

type cachedUpstream struct {
	upstream  upstream.Upstream
	found     bool
	expiresAt time.Time
}

func newUpstreamCache(store upstream.Store) *upstreamCache {
	return &upstreamCache{store: store, entries: make(map[string]cachedUpstream)}
}

func (c *upstreamCache) get(ctx context.Context, hostname string) (upstream.Upstream, bool) {
	c.mu.Lock()
	entry, ok := c.entries[hostname]
	c.mu.Unlock()
	if ok && time.Now().Before(entry.expiresAt) {
		return entry.upstream, entry.found
	}

	up, err := c.store.GetUpstreamByHostname(ctx, hostname)
	found := err == nil
	if err != nil && !errors.Is(err, upstream.ErrNotFound) {
		slog.ErrorContext(ctx, "upstream lookup failed", "hostname", hostname, "err", err)
	}

	c.mu.Lock()
	c.entries[hostname] = cachedUpstream{upstream: up, found: found, expiresAt: time.Now().Add(upstreamCacheTTL)}
	c.mu.Unlock()

	return up, found
}

// NewHostRouter wraps fallback with hostname-dispatched OCI mirror and
// virtual-Helm-registry routing: a request whose Host header matches a
// tenant-configured upstream.Store hostname is served the OCI
// distribution-spec API for that tenant's upstream directly; failing
// that, a Host matching a tenant-hosted helmregistry.Store registry is
// served that registry's OCI + classic protocols (see
// helmregistry_oci.go/helmregistry_classic.go); anything else falls
// through to fallback untouched. These two lookups can never both hit —
// registry_hostname_claims enforces that hostname belongs to exactly one
// of the two tables — so there's no ordering/precedence concern beyond
// try-then-try. One listener, same TLS cert as everything else — real
// docker/helm clients only ever address "<host>/v2/..." literally, with
// no concept of a path prefix before "/v2/", so each hostname needs its
// own dispatch rather than a route on the shared engine. See
// the architecture doc for why this replaced the earlier port-per-mirror
// design.
func NewHostRouter(deps Deps, fallback http.Handler) http.Handler {
	// Both caches are nil in a caller/test that doesn't populate the
	// corresponding store — matching cache.Gateway.Buckets' own "nil
	// means this feature isn't wired up" convention (see
	// storageresolver.go) rather than requiring every caller to populate
	// a store it doesn't use.
	var upstreams *upstreamCache
	if deps.Upstreams != nil {
		upstreams = newUpstreamCache(deps.Upstreams)
	}
	var helmRegistries *helmRegistryCache
	if deps.HelmRegistries != nil {
		helmRegistries = newHelmRegistryCache(deps.HelmRegistries)
	}
	// One indexCache shared by every virtual registry this router serves
	// — see helmregistry_oci.go's indexCache doc.
	idx := newIndexCache()

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host := r.Host
		if h, _, err := net.SplitHostPort(host); err == nil {
			host = h
		}

		if upstreams != nil {
			if up, ok := upstreams.get(r.Context(), host); ok {
				ociEngine(deps, up).ServeHTTP(w, r)
				return
			}
		}
		if helmRegistries != nil {
			if reg, ok := helmRegistries.get(r.Context(), host); ok {
				helmRegistryEngine(deps, reg, idx).ServeHTTP(w, r)
				return
			}
		}
		fallback.ServeHTTP(w, r)
	})
}

// ociEngine builds a throwaway gin engine serving exactly one resolved
// upstream's OCI mirror route. Built fresh per request because the
// resolved upstream (and therefore the handler closure) varies by Host,
// unlike every route on the main engine, which is fixed at startup — gin
// has no public API for handing an already-built *gin.Context a handler
// chain directly, so routing it through a real (if disposable) engine is
// the straightforward way to get gin's normal request lifecycle, header
// flush included, without duplicating that plumbing here.
func ociEngine(deps Deps, up upstream.Upstream) *gin.Engine {
	engine := gin.New()
	engine.Use(requestLogger(), gin.Recovery())
	engine.Any("/*rest", withOCIAuth(deps.Tokens), requireHostTenant(up.TenantID), tenantRateLimit(deps), ociMirrorHandler(up.ID, up.Ecosystem, up.UpstreamHost, deps))
	return engine
}

// ociAdapterFactory constructs the registry.Adapter used for the cached
// (digest-addressed) path. A package-level var so tests can substitute a
// fake without a network dependency — see oci_test.go.
var ociAdapterFactory = func(ecosystem, upstreamHost string) registry.Adapter {
	adapter := ociregistry.New(ecosystem, upstreamHost)
	adapter.Scheme = ociUpstreamScheme(upstreamHost)
	return adapter
}

// ociUpstreamScheme returns "http" for a loopback upstream host — or
// Docker Desktop's own conventional host-alias, "host.docker.internal",
// used the exact same way when cachegate itself runs as a container (see
// tests/docker/README.md) — "https" otherwise. A real tenant's upstream
// is never one of these, so this never affects production traffic — it
// exists purely so a local test registry doesn't need a TLS certificate
// cachegate's own process trusts: Go's certificate verification on Darwin
// doesn't honor SSL_CERT_FILE the way Linux does, so a self-signed cert
// isn't practical to trust from cachegate itself without altering the
// host's system trust store. Mirrors Docker's own CLI, which applies the
// exact same loopback-is-insecure exemption for the exact same
// local-registry testing reason.
func ociUpstreamScheme(upstreamHost string) string {
	host := upstreamHost
	if h, _, err := net.SplitHostPort(upstreamHost); err == nil {
		host = h
	}
	switch host {
	case "localhost", "127.0.0.1", "::1", "host.docker.internal":
		return "http"
	default:
		return "https"
	}
}

func ociMirrorHandler(upstreamID, ecosystem, upstreamHost string, deps Deps) gin.HandlerFunc {
	base := ociUpstreamScheme(upstreamHost) + "://" + upstreamHost
	adapter := ociAdapterFactory(ecosystem, upstreamHost)

	return func(c *gin.Context) {
		if !strings.HasPrefix(c.Request.URL.Path, "/v2/") {
			c.AbortWithStatus(http.StatusNotFound)
			return
		}
		path := strings.TrimPrefix(c.Request.URL.Path, "/v2/")

		parsed, ok := ociParsePath(path)
		if !ok {
			c.String(http.StatusNotFound, "unrecognized OCI distribution path")
			return
		}

		switch parsed.kind {
		case ociKindProbe:
			// Live, uncached — just a reachability/version check.
			if c.Request.Method != http.MethodGet {
				c.AbortWithStatus(http.StatusNotFound)
				return
			}
			ociProxyGet(c, base, "", "")

		case ociKindTags:
			// Mutable — the tag set changes over time, so never cached.
			if c.Request.Method != http.MethodGet {
				c.AbortWithStatus(http.StatusNotFound)
				return
			}
			ociProxyGet(c, base, parsed.repo+"/tags/list", "")

		case ociKindManifests:
			if c.Request.Method == http.MethodPut {
				// Push — see ociManifestPutHandler's doc for the
				// digest-addressed-only scope boundary.
				if !ociRequirePush(c) {
					return
				}
				ociManifestPutHandler(c, deps, ecosystem, upstreamID, parsed)
				return
			}
			if c.Request.Method != http.MethodGet {
				c.AbortWithStatus(http.StatusNotFound)
				return
			}
			if ociIsDigest(parsed.ref) {
				// Digest-addressed manifests are immutable by construction
				// (the digest is a hash of the content), so they're safe to
				// cache like any blob. Manifests reference their blobs by
				// bare digest, not by absolute URL, so nothing in the body
				// needs rewriting to route back through cachegate the way
				// npm's tarball URLs do. Never presigned — see
				// ociBlobGetHandler's doc for why blobs are, manifests
				// aren't. Uses ociManifestGetHandler, not the generic
				// serveArtifactWithAdapter — see its doc.
				ociManifestGetHandler(c, deps, ecosystem, upstreamID, parsed, adapter)
				return
			}
			// Tag-addressed manifests are mutable (a tag can be
			// repointed), so live-proxy uncached rather than cache.
			ociProxyGet(c, base, parsed.repo+"/manifests/"+parsed.ref, ociAcceptManifests)

		case ociKindBlobs:
			// Blobs are always digest-addressed and therefore immutable.
			if c.Request.Method != http.MethodGet {
				c.AbortWithStatus(http.StatusNotFound)
				return
			}
			ociBlobGetHandler(c, deps, ecosystem, upstreamID, parsed, adapter)

		case ociKindUploadInit:
			// POST /v2/<repo>/blobs/uploads/ — push, see
			// ociUploadInitHandler's doc.
			if c.Request.Method != http.MethodPost {
				c.AbortWithStatus(http.StatusNotFound)
				return
			}
			if !ociRequirePush(c) {
				return
			}
			ociUploadInitHandler(c, parsed.repo)

		case ociKindUploadFinalize:
			// PUT /v2/<repo>/blobs/uploads/<uuid>?digest=... — push, see
			// ociUploadFinalizeHandler's doc.
			if c.Request.Method != http.MethodPut {
				c.AbortWithStatus(http.StatusNotFound)
				return
			}
			if !ociRequirePush(c) {
				return
			}
			ociUploadFinalizeHandler(c, deps, ecosystem, upstreamID, parsed)

		case ociKindToken:
			// GET /v2/token — the distribution-spec token endpoint
			// ociChallenge points clients at. See ociTokenHandler.
			if c.Request.Method != http.MethodGet && c.Request.Method != http.MethodPost {
				c.AbortWithStatus(http.StatusNotFound)
				return
			}
			ociTokenHandler(c)
		}
	}
}

// ociRequirePush reports whether c's principal may push (POST/PUT against
// the upload/manifest routes), writing a 403 and returning false
// otherwise. The first (and, deliberately, only) place RBAC gates the
// ecosystem fetch path — see the architecture doc's note on
// requireRole's usual admin-API-only scope. Reuses roleRank/
// principalFrom directly (internal/api/rbac.go) rather than
// requireRole's middleware form, since this file's single wildcard route
// can't apply different middleware per HTTP method the way router.go's
// per-route registrations can.
func ociRequirePush(c *gin.Context) bool {
	if roleRank[principalFrom(c).Role] < roleRank[tenancy.RoleMember] {
		c.String(http.StatusForbidden, "read-only token cannot push")
		return false
	}
	return true
}

// ociBlobGetHandler serves a blob GET: redirected (307) to a presigned URL
// when the resolved store supports presigning (a tenant's own bucket, or
// an operator-configured default S3/minio backend), proxied fully through
// cachegate otherwise (localfs, or a tenant with no bucket configured) —
// this is the actual mechanism behind cachegate not wanting to be
// financially responsible for a customer's blob egress. See
// the architecture doc. Manifests are deliberately never presigned — see
// the ociKindManifests case's comment.
func ociBlobGetHandler(c *gin.Context, deps Deps, ecosystem, upstreamID string, parsed ociParsedPath, adapter registry.Adapter) {
	art := registry.Artifact{
		Ecosystem:  ecosystem,
		Name:       parsed.repo,
		Path:       "blobs/" + parsed.ref,
		UpstreamID: upstreamID,
	}
	if url, ok, err := deps.Gateway.PresignGet(c.Request.Context(), principalFrom(c), art, deps.PresignTTL); err == nil && ok {
		c.Header("Location", url)
		c.AbortWithStatus(http.StatusTemporaryRedirect)
		return
	}
	serveArtifactWithAdapter(c, deps, art, adapter)
}

// ociUploadInitHandler handles POST /v2/<repo>/blobs/uploads/ — the first
// step of a monolithic blob push (see ociUploadFinalizeHandler for the
// second). Stateless: no upload session is persisted anywhere. The
// returned id only needs to round-trip through the client's follow-up PUT
// — cachegate never looks it back up — so a random opaque value is
// sufficient; there's no session state it could fail to find. Chunked
// upload (PATCH against this Location) isn't supported — see
// the architecture doc's scope-boundary note.
func ociUploadInitHandler(c *gin.Context, repo string) {
	id := randomUploadID()
	c.Header("Location", fmt.Sprintf("/v2/%s/blobs/uploads/%s", repo, id))
	c.Header("Docker-Upload-Uuid", id)
	c.Header("Range", "0-0")
	c.AbortWithStatus(http.StatusAccepted)
}

func randomUploadID() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

// ociDigestPattern matches a "sha256:<hex>" digest.
var ociDigestPattern = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)

// ociUploadFinalizeHandler handles the monolithic push's completion:
// PUT /v2/<repo>/blobs/uploads/<uuid>?digest=sha256:<hex>. Bytes go
// straight to the tenant's bucket via a 307 redirect on this very PUT when
// the resolved store can presign — the client's HTTP stack has to replay
// the request (method + body) against the redirect target, which not
// every client library does automatically for a non-GET method (needs
// something like Go's Request.GetBody); this needs empirical verification
// against real docker/oras/crane/helm clients — see
// the architecture doc. Falls back to reading the body into cachegate
// itself (verifying the digest as it goes) when no presigning store is
// available. See the architecture doc for why chunked upload isn't
// supported.
func ociUploadFinalizeHandler(c *gin.Context, deps Deps, ecosystem, upstreamID string, parsed ociParsedPath) {
	digest := c.Query("digest")
	if !ociDigestPattern.MatchString(digest) {
		c.String(http.StatusBadRequest, "digest query parameter (sha256:<hex>) is required")
		return
	}
	principal := principalFrom(c)
	art := registry.Artifact{Ecosystem: ecosystem, Name: parsed.repo, Path: "blobs/" + digest, UpstreamID: upstreamID}
	sha256Hex := strings.TrimPrefix(digest, "sha256:")

	if url, ok, err := deps.Gateway.PresignPut(c.Request.Context(), principal, art, deps.PresignTTL, sha256Hex); err == nil && ok {
		c.Header("Location", url)
		c.AbortWithStatus(http.StatusTemporaryRedirect)
		return
	}

	// Fallback: no presigning store (localfs, or a tenant with no
	// bucket) — cachegate reads the body itself, verifying the digest as
	// it goes (free: these bytes are already being read fully into the
	// process), same posture as cache.Gateway.populate.
	h := sha256.New()
	if _, err := deps.Gateway.PutDirect(c.Request.Context(), principal, art, io.TeeReader(c.Request.Body, h)); err != nil {
		c.String(http.StatusInternalServerError, "upload failed")
		return
	}
	if hex.EncodeToString(h.Sum(nil)) != sha256Hex {
		_ = deps.Gateway.DeleteDirect(c.Request.Context(), principal, art)
		c.String(http.StatusBadRequest, "uploaded bytes do not match digest")
		return
	}

	c.Header("Docker-Content-Digest", digest)
	c.Header("Location", fmt.Sprintf("/v2/%s/blobs/%s", parsed.repo, digest))
	c.AbortWithStatus(http.StatusCreated)
}

// ociMaxManifestBytes bounds a pushed manifest's body — real manifests are
// KB-sized; this is generous headroom, not a real limit.
const ociMaxManifestBytes = 4 << 20

// ociManifestDigestPattern extracts every blob digest a manifest/index
// references, by scanning for the "digest":"sha256:<hex>" pairs OCI/Docker
// manifest and index JSON schemas both use for layer/config references —
// deliberately not a full typed model of every schema variant (manifest
// v2, OCI manifest, OCI/Docker index, ...), which would need updating
// every time a new one appears. Pragmatic and schema-drift-resistant.
var ociManifestDigestPattern = regexp.MustCompile(`"digest"\s*:\s*"(sha256:[0-9a-f]{64})"`)

// ociManifestEnvelope decodes only a manifest/index body's own top-level
// fields — never a regex-style "first occurrence" scan of "mediaType"
// the way ociManifestDigestPattern scans for "digest": a manifest's
// "config" and each "layers"/"manifests" entry has its own nested
// mediaType, and a real client (confirmed empirically against `helm
// push`'s actual wire output — see the architecture doc) can omit the
// top-level "mediaType" entirely, in which case the first (and only)
// "mediaType" a naive scan finds is the nested config's, not the
// envelope's — silently wrong, not just imprecise. encoding/json's
// partial-struct decode ignores every field it doesn't name, so this
// stays schema-drift-resistant (new manifest/index variants need no
// changes here) without that ambiguity.
type ociManifestEnvelope struct {
	SchemaVersion int    `json:"schemaVersion"`
	MediaType     string `json:"mediaType"`
}

// ociManifestMediaType returns body's own declared Content-Type: its
// top-level "mediaType" field if present, else the distribution-spec
// default for a schemaVersion-2 manifest with none (what a real `helm
// push`-generated manifest actually looks like) — "" only for a
// genuinely malformed/unparseable body.
func ociManifestMediaType(body []byte) string {
	var env ociManifestEnvelope
	if err := json.Unmarshal(body, &env); err != nil {
		return ""
	}
	if env.MediaType != "" {
		return env.MediaType
	}
	if env.SchemaVersion == 2 {
		return "application/vnd.oci.image.manifest.v1+json"
	}
	return ""
}

// ociManifestGetHandler serves a digest-addressed manifest GET. Doesn't
// use the generic serveArtifactWithAdapter (io.Copy straight to the
// response, unbuffered) because a real docker/OCI client strictly
// validates the manifest's Content-Type against its own declared
// mediaType — a generic or missing Content-Type gets the pull rejected
// ("unsupported manifest media type"). Headers have to be set before the
// first write, so this reads the (always small — see
// ociMaxManifestBytes) manifest into memory first, sniffs its mediaType,
// then serves it with the right header plus Docker-Content-Digest.
func ociManifestGetHandler(c *gin.Context, deps Deps, ecosystem, upstreamID string, parsed ociParsedPath, adapter registry.Adapter) {
	principal := principalFrom(c)
	art := registry.Artifact{Ecosystem: ecosystem, Name: parsed.repo, Path: "manifests/" + parsed.ref, UpstreamID: upstreamID}

	rc, hit, err := deps.Gateway.FetchWithAdapterAndMode(c.Request.Context(), principal, art, adapter)
	if !handleFetchError(c, art, err) {
		return
	}
	defer rc.Close()

	body, err := io.ReadAll(rc)
	if err != nil {
		slog.WarnContext(c.Request.Context(), "manifest read failed", "ecosystem", ecosystem, "name", parsed.repo, "err", err)
		c.String(http.StatusBadGateway, "manifest read failed")
		return
	}

	if mt := ociManifestMediaType(body); mt != "" {
		c.Header("Content-Type", mt)
	}
	c.Header("Docker-Content-Digest", parsed.ref)
	c.Data(http.StatusOK, "", body)

	if err := deps.Usage.RecordRequest(c.Request.Context(), principal.TenantID, principal.ProjectID, ecosystem, int64(len(body)), hit); err != nil {
		slog.WarnContext(c.Request.Context(), "usage record failed", "err", err)
	}
}

// ociManifestPutHandler handles a manifest push: PUT
// /v2/<repo>/manifests/sha256:<hex>. Digest-addressed only — tag-addressed
// push (what `docker push repo:tag` actually names) isn't supported yet,
// since it would need cachegate to become the origin of truth for a
// tag->digest mapping it has no equivalent of today (a pulled tag defers
// resolution to the real upstream; a pushed tag has no upstream to defer
// to) — see the architecture doc. Always proxied through cachegate, never
// presigned: manifests are small, and this is the point where cachegate
// wants to actually read them (referenced-blob verification here; the
// scan/policy seam in a later phase).
func ociManifestPutHandler(c *gin.Context, deps Deps, ecosystem, upstreamID string, parsed ociParsedPath) {
	if !ociIsDigest(parsed.ref) {
		c.String(http.StatusBadRequest, "manifest push must be digest-addressed (PUT .../manifests/sha256:<hex>) — tag-addressed push isn't supported")
		return
	}

	body, err := io.ReadAll(http.MaxBytesReader(c.Writer, c.Request.Body, ociMaxManifestBytes))
	if err != nil {
		c.String(http.StatusBadRequest, "manifest body too large or unreadable")
		return
	}

	principal := principalFrom(c)
	ctx := c.Request.Context()
	for _, match := range ociManifestDigestPattern.FindAllStringSubmatch(string(body), -1) {
		digest := match[1]
		blobArt := registry.Artifact{Ecosystem: ecosystem, Name: parsed.repo, Path: "blobs/" + digest, UpstreamID: upstreamID}
		exists, err := deps.Gateway.ExistsDirect(ctx, principal, blobArt)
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
	art := registry.Artifact{Ecosystem: ecosystem, Name: parsed.repo, Path: "manifests/" + digest, UpstreamID: upstreamID}
	if _, err := deps.Gateway.PutDirect(ctx, principal, art, bytes.NewReader(body)); err != nil {
		c.String(http.StatusInternalServerError, "manifest write failed")
		return
	}

	c.Header("Docker-Content-Digest", digest)
	c.Header("Location", fmt.Sprintf("/v2/%s/manifests/%s", parsed.repo, digest))
	c.AbortWithStatus(http.StatusCreated)
}

// ociKind is which distribution-spec endpoint a parsed request path hit.
type ociKind int

const (
	ociKindProbe ociKind = iota
	ociKindManifests
	ociKindBlobs
	ociKindTags
	// ociKindUploadInit and ociKindUploadFinalize are the two requests a
	// monolithic blob push makes — see ociUploadInitHandler/
	// ociUploadFinalizeHandler.
	ociKindUploadInit
	ociKindUploadFinalize
	// ociKindToken is the distribution-spec token endpoint ociChallenge
	// points clients at — see ociTokenHandler.
	ociKindToken
)

// ociParsedPath is a request path split into its distribution-spec parts.
type ociParsedPath struct {
	kind ociKind
	repo string // may itself contain slashes
	ref  string // tag or digest; empty for probe/tags
}

// ociParsePath parses the portion of an OCI request path after "/v2/".
// path never has a leading slash. Repo names can contain slashes, so this
// looks for the rightmost "/manifests/" or "/blobs/" separator rather than
// splitting on the first slash.
func ociParsePath(path string) (ociParsedPath, bool) {
	if path == "" {
		return ociParsedPath{kind: ociKindProbe}, true
	}
	if path == "token" {
		// No real distribution-spec path is ever a bare "/v2/<name>"
		// with no "/manifests/", "/blobs/", or "/tags/list" suffix, so
		// this can't collide with a repo actually named "token".
		return ociParsedPath{kind: ociKindToken}, true
	}
	// Checked before the "/blobs/" cut below, since "/blobs/uploads/..."
	// is a substring match for "/blobs/" too. ref holds the (opaque)
	// upload id for a finalize request, empty for an init request.
	if repo, ref, ok := ociCutLastSegment(path, "/blobs/uploads/"); ok && repo != "" {
		if ref == "" {
			return ociParsedPath{kind: ociKindUploadInit, repo: repo}, true
		}
		return ociParsedPath{kind: ociKindUploadFinalize, repo: repo, ref: ref}, true
	}
	if repo, ref, ok := ociCutLastSegment(path, "/manifests/"); ok && repo != "" && ref != "" {
		return ociParsedPath{kind: ociKindManifests, repo: repo, ref: ref}, true
	}
	if repo, ref, ok := ociCutLastSegment(path, "/blobs/"); ok && repo != "" && ref != "" {
		return ociParsedPath{kind: ociKindBlobs, repo: repo, ref: ref}, true
	}
	if repo, ok := strings.CutSuffix(path, "/tags/list"); ok && repo != "" {
		return ociParsedPath{kind: ociKindTags, repo: repo}, true
	}
	return ociParsedPath{}, false
}

// ociCutLastSegment splits path on the last occurrence of sep.
func ociCutLastSegment(path, sep string) (before, after string, ok bool) {
	idx := strings.LastIndex(path, sep)
	if idx == -1 {
		return "", "", false
	}
	return path[:idx], path[idx+len(sep):], true
}

// ociIsDigest reports whether ref is a content digest ("sha256:<hex>")
// rather than a tag. The distribution spec's tag grammar
// ([a-zA-Z0-9_][a-zA-Z0-9._-]{0,127}) excludes ':', while every digest
// algorithm is written "<algorithm>:<hex>", so this is unambiguous.
func ociIsDigest(ref string) bool {
	return strings.Contains(ref, ":")
}

// ociProxyGet live-proxies a single GET to base ("<scheme>://<host>"),
// uncached. path is the portion after "/v2/" (empty for the version
// probe). accept, if non-empty, sets the Accept header — used for
// manifest requests.
func ociProxyGet(c *gin.Context, base, path, accept string) {
	url := fmt.Sprintf("%s/v2/%s", base, path)

	req, err := http.NewRequestWithContext(c.Request.Context(), http.MethodGet, url, nil)
	if err != nil {
		c.String(http.StatusInternalServerError, "bad upstream request")
		return
	}
	if accept != "" {
		req.Header.Set("Accept", accept)
	}

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		c.String(http.StatusBadGateway, "upstream unavailable")
		return
	}
	defer resp.Body.Close()

	// No body rewriting needed here — see the manifests case above.
	if ct := resp.Header.Get("Content-Type"); ct != "" {
		c.Header("Content-Type", ct)
	}
	if digest := resp.Header.Get("Docker-Content-Digest"); digest != "" {
		c.Header("Docker-Content-Digest", digest)
	}
	if wa := resp.Header.Get("WWW-Authenticate"); wa != "" {
		c.Header("WWW-Authenticate", wa)
	}
	c.AbortWithStatus(resp.StatusCode)
	io.Copy(c.Writer, resp.Body)
}
