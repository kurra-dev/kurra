package api

import (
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
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/netguard"
	"github.com/kurra-dev/kurra/internal/policy"
	"github.com/kurra-dev/kurra/internal/rbac"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/registry"
	ociregistry "github.com/kurra-dev/kurra/internal/registry/oci"
	"github.com/kurra-dev/kurra/internal/upstream"
)

// WithOCIAuth accepts either a bearer token (kurra's own clients) or
// HTTP Basic with the token as the password — `docker login`/`helm
// registry login` both store credentials and send them as Basic once a
// 401 challenges them to, so `docker login -u x -p <kurra-token>
// <host>` (any non-empty username) makes a real client authenticate
// successfully.
//
// On failure this runs the real OCI distribution-spec challenge —
// `WWW-Authenticate: Bearer realm="…/v2/token",service="…"[,scope="…"]`
// (see ociChallenge) — pointing clients at OCITokenHandler, dispatched
// from ociMirrorHandler as OCIKindToken. That endpoint re-verifies
// whatever credential it's given through this same middleware and echoes
// it back rather than minting a new persisted token — see its doc for
// why. kurra's own *upstream* fetch is still always anonymous
// regardless — see internal/registry/oci's Fetch doc comment for that
// separate, still real limitation.
func WithOCIAuth(tokens auth.TokenStore, resolver *PermissionResolver) gin.HandlerFunc {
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
		resolvePrincipalPermissions(c.Request.Context(), resolver, &principal)
		setPrincipal(c, principal)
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

// ociChallenge builds the WWW-Authenticate header value WithOCIAuth
// challenges an unauthenticated/invalid request with:
// `Bearer realm="…/v2/token",service="…"[,scope="repository:<repo>:<actions>"]`
// per the OCI distribution-spec token-auth spec
// (distribution.github.io/distribution/spec/auth/token). scope is
// included only when the request names a repository — never on the bare
// /v2/ probe or /v2/token itself — matching real registries.
func ociChallenge(c *gin.Context) string {
	realm := SelfBaseURL(c) + "/v2/token"
	service := c.Request.Host
	challenge := fmt.Sprintf(`Bearer realm=%q,service=%q`, realm, service)

	path := strings.TrimPrefix(c.Request.URL.Path, "/v2/")
	parsed, ok := OCIParsePath(path)
	if !ok || parsed.Repo == "" {
		return challenge
	}
	switch parsed.Kind {
	case OCIKindManifests, OCIKindBlobs, OCIKindTags, OCIKindUploadInit, OCIKindUploadFinalize:
		scope := fmt.Sprintf("repository:%s:%s", parsed.Repo, ociChallengeActions(c.Request.Method))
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

// NewHostRouter wraps fallback with hostname-dispatched Helm OCI routing: a
// request whose Host header matches a tenant-configured upstream.Store
// hostname of a Helm upstream is served the OCI distribution-spec API for
// it directly; failing that, deps.HelmRegistries.ServeHostname gets a try
// (a tenant-hosted virtual Helm registry is an enterprise-only capability,
// see HelmRegistryExtension). Anything else falls through to fallback
// untouched.
//
// Docker registries are not routed here: they are registries of the
// registry model, reached on their registry hostname through the shared
// hostname listener (NewOCIHostHandler), so a Docker upstream row is
// ignored.
func NewHostRouter(deps Deps, fallback http.Handler) http.Handler {
	// nil in a caller/test that doesn't populate the corresponding store —
	// matching cache.Gateway.Buckets' own "nil means this feature isn't
	// wired up" convention (see storageresolver.go) rather than requiring
	// every caller to populate a store it doesn't use.
	var upstreams *upstreamCache
	if deps.Upstreams != nil {
		upstreams = newUpstreamCache(deps.Upstreams)
	}

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host := r.Host
		if h, _, err := net.SplitHostPort(host); err == nil {
			host = h
		}

		if upstreams != nil {
			if up, ok := upstreams.get(r.Context(), host); ok && up.Ecosystem != registries.Docker {
				ociEngine(deps, up).ServeHTTP(w, r)
				return
			}
		}
		// A virtual Helm registry — an enterprise-only capability — is
		// tried next: see HelmRegistryExtension's doc. deps.HelmRegistries
		// is nil by default, so this is a no-op unless configured.
		if deps.HelmRegistries != nil && deps.HelmRegistries.ServeHostname(w, r, host) {
			return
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
	// Same chain/ordering as the main engine (router.go's NewRouter) — OCI-
	// mirrored traffic gets traced/logged the same way as everything else.
	engine.Use(TracingMiddleware(deps.TracerProvider, deps.MeterProvider), TraceIDHeader(), RequestLogger(), gin.Recovery())
	engine.Any("/*rest", WithOCIAuth(deps.Tokens, deps.PermissionResolver), RequireHostTenant(up.TenantID), RequireUpstreamAccess(deps, up.ID), TenantRateLimit(deps),
		ociMirrorHandler(ociMirror{upstreamID: up.ID, ecosystem: up.Ecosystem, host: up.UpstreamHost}, deps))
	return engine
}

// ociMirror is the mirror an OCI mirror handler serves.
type ociMirror struct {
	// upstreamID keys the mirror's cache entries and catalog rows. For a
	// mirror registry it is the registry's id.
	upstreamID string
	ecosystem  string
	// host is the upstream registry's host (and port).
	host string
	// scheme is the upstream's URL scheme; empty picks one from host.
	scheme string
	// registryID and credentialID are set for a mirror registry: its cache
	// scope and the shared upstream credential it references, if any.
	registryID   string
	credentialID string
}

const ociMirrorContextKey = "oci.mirror"

// scopeOCIArtifact adds the mirror registry's cache scope and credential to
// art, for a request served by a mirror registry. It leaves art alone for a
// mirror that is not a registry.
func scopeOCIArtifact(c *gin.Context, art registry.Artifact) registry.Artifact {
	if v, ok := c.Get(ociMirrorContextKey); ok {
		m := v.(ociMirror)
		art.RegistryID = m.registryID
		art.UpstreamCredentialID = m.credentialID
	}
	return art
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
// used the exact same way when kurra itself runs as a container (see
// tests/docker/README.md) — "https" otherwise. A real tenant's upstream
// is never one of these, so this never affects production traffic — it
// exists purely so a local test registry doesn't need a TLS certificate
// kurra's own process trusts: Go's certificate verification on Darwin
// doesn't honor SSL_CERT_FILE the way Linux does, so a self-signed cert
// isn't practical to trust from kurra itself without altering the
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

func ociMirrorHandler(m ociMirror, deps Deps) gin.HandlerFunc {
	upstreamID, ecosystem := m.upstreamID, m.ecosystem
	adapter := ociAdapterFactory(ecosystem, m.host)
	// Built per request (see ociAdapterFactory's own doc), so it doesn't
	// go through cmd/kurra's central adapter-registration loop that sets
	// Client on every ecosystem registered there — set it here instead.
	// The type assertion is nil-safe against a test's fake adapter (see
	// oci_test.go), which just isn't a *ociregistry.Adapter and so is
	// left alone. See the 2026-09-22 performance audit Finding 2.
	if real, ok := adapter.(*ociregistry.Adapter); ok && deps.UpstreamHTTPClient != nil {
		real.Client = deps.UpstreamHTTPClient
	}
	if real, ok := adapter.(*ociregistry.Adapter); ok && m.scheme != "" {
		real.Scheme = m.scheme
	}

	return func(c *gin.Context) {
		c.Set(ociMirrorContextKey, m)
		if !strings.HasPrefix(c.Request.URL.Path, "/v2/") {
			c.AbortWithStatus(http.StatusNotFound)
			return
		}
		path := strings.TrimPrefix(c.Request.URL.Path, "/v2/")

		parsed, ok := OCIParsePath(path)
		if !ok {
			c.String(http.StatusNotFound, "unrecognized OCI distribution path")
			return
		}
		if ociMirrorRefusesWrite(c.Request.Method, parsed.Kind) {
			c.Header("Allow", "GET")
			ociError(c, http.StatusMethodNotAllowed, "UNSUPPORTED", "mirror registries are pull-through only; push to a hosted registry")
			return
		}
		if parsed.Repo != "" && !OCIValidRepoName(parsed.Repo) {
			ociError(c, http.StatusBadRequest, "NAME_INVALID", "invalid repository name")
			return
		}
		if parsed.Kind == OCIKindManifests && !OCIIsDigest(parsed.Ref) && !OCIValidTag(parsed.Ref) {
			ociError(c, http.StatusBadRequest, "TAG_INVALID", "invalid tag")
			return
		}

		switch parsed.Kind {
		case OCIKindProbe:
			// Answered locally, not proxied upstream. By the time this
			// runs, WithOCIAuth + RequireHostTenant have already
			// verified the caller against kurra itself — which is all
			// this endpoint is meant to confirm: "am I, the registry
			// this client is talking to, reachable and did it accept my
			// credential." A real distribution-spec client (docker
			// login, helm registry login) re-probes this exact endpoint
			// right after exchanging its credential for a bearer token,
			// purely to verify that exchange worked — not to check
			// whether the upstream kurra mirrors is itself up. This
			// used to proxy the probe upstream (ociProxyGet) instead,
			// which broke `docker login` against any upstream that
			// gates its own anonymous /v2/ (Docker Hub, GHCR, Quay,
			// registry.k8s.io all do — confirmed live): kurra's own
			// auth would succeed, then this handler would relay
			// upstream's unrelated anonymous 401 right back as if
			// kurra itself had rejected the client. See
			// tests/docker/README.md.
			if c.Request.Method != http.MethodGet {
				c.AbortWithStatus(http.StatusNotFound)
				return
			}
			c.JSON(http.StatusOK, gin.H{})

		case OCIKindTags:
			// Mutable — the tag set changes over time, so never cached.
			if c.Request.Method != http.MethodGet {
				c.AbortWithStatus(http.StatusNotFound)
				return
			}
			ociProxyGetAuthenticated(c, deps, adapter, ecosystem, upstreamID, parsed.Repo, "tags/list")

		case OCIKindManifests:
			if c.Request.Method != http.MethodGet && c.Request.Method != http.MethodHead {
				c.AbortWithStatus(http.StatusNotFound)
				return
			}
			if OCIIsDigest(parsed.Ref) {
				// Digest-addressed manifests are immutable by construction
				// (the digest is a hash of the content), so they're safe to
				// cache like any blob. Manifests reference their blobs by
				// bare digest, not by absolute URL, so nothing in the body
				// needs rewriting to route back through kurra the way
				// npm's tarball URLs do. Never presigned — see
				// ociBlobGetHandler's doc for why blobs are, manifests
				// aren't. Uses ociManifestGetHandler, not the generic
				// serveArtifactWithAdapter — see its doc.
				//
				// OCIIsDigest only checks for a ":" (the tag grammar's own
				// exclusion of it), not that what follows is an actual
				// well-formed digest — a real client never sends anything
				// else here, but this value still flows into
				// registry.Artifact.Path and from there into a storage
				// key (CacheKey never strips ".."), so it's validated for
				// real here rather than assumed, the same way
				// OCIUploadFinalizeHandler already validates a pushed
				// digest.
				if !ociDigestPattern.MatchString(parsed.Ref) {
					c.AbortWithStatus(http.StatusBadRequest)
					return
				}
				ociManifestGetHandler(c, deps, ecosystem, upstreamID, parsed, adapter)
				return
			}
			// Tag-addressed manifests are mutable (a tag can be
			// repointed), so live-proxy uncached rather than cache.
			ociProxyGetAuthenticated(c, deps, adapter, ecosystem, upstreamID, parsed.Repo, "manifests/"+parsed.Ref)

		case OCIKindBlobs:
			// Blobs are always digest-addressed and therefore immutable —
			// unlike OCIKindManifests above, that was previously only a
			// comment, never actually checked, even though parsed.Ref
			// flows into registry.Artifact.Path and from there into a
			// storage key (CacheKey never strips "..") exactly the same
			// way. See the OCIKindManifests case's comment above for why
			// this now matches OCIUploadFinalizeHandler's push-side check.
			if c.Request.Method != http.MethodGet && c.Request.Method != http.MethodHead {
				c.AbortWithStatus(http.StatusNotFound)
				return
			}
			if !ociDigestPattern.MatchString(parsed.Ref) {
				c.AbortWithStatus(http.StatusBadRequest)
				return
			}
			ociBlobGetHandler(c, deps, ecosystem, upstreamID, parsed, adapter)

		case OCIKindToken:
			// GET /v2/token — the distribution-spec token endpoint
			// ociChallenge points clients at. See OCITokenHandler.
			if c.Request.Method != http.MethodGet && c.Request.Method != http.MethodPost {
				c.AbortWithStatus(http.StatusNotFound)
				return
			}
			OCITokenHandler(c)
		}
	}
}

// ociMirrorRefusesWrite reports whether a mirror must refuse this request
// as a push: every write method, and every upload-session
// endpoint whatever its method. The token endpoint's POST is not a write.
func ociMirrorRefusesWrite(method string, kind OCIKind) bool {
	switch kind {
	case OCIKindToken:
		return false
	case OCIKindUploadInit, OCIKindUploadFinalize:
		return true
	}
	switch method {
	case http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
		return true
	}
	return false
}

// OCIRequirePush reports whether c's principal may push (POST/PUT against
// the upload/manifest routes), writing a 403 and returning false
// otherwise. The first (and, deliberately, only) place RBAC gates the
// ecosystem fetch path — see the architecture doc's note on
// RequirePermission's usual admin-API-only scope. Calls HasPermission/
// PrincipalFrom directly rather than RequirePermission's middleware
// form, since this file's single wildcard route can't apply different
// middleware per HTTP method the way router.go's per-route registrations
// can.
func OCIRequirePush(c *gin.Context) bool {
	principal := PrincipalFrom(c)
	if !HasPermission(principal, rbac.PermissionOCIPush) {
		// OCI distribution-spec error body (DENIED), so helm/oras/docker
		// print the reason instead of an opaque 403.
		c.JSON(http.StatusForbidden, gin.H{"errors": []gin.H{{
			"code":    "DENIED",
			"message": "insufficient permission: this token cannot push",
		}}})
		return false
	}
	return true
}

// postResponseContext returns a context for best-effort bookkeeping (usage
// recording, recordOCIManifest/recordOCITag) that runs after a response
// has already been written to the client. c.Request.Context() is tied to
// the client's connection and net/http cancels it the moment that
// connection closes — which can (and, for a multi-arch index's larger
// body, reliably does) race a slower write against a client that
// disconnects as soon as it has read what it needs, silently dropping the
// bookkeeping with a "context canceled" error. Detached via
// context.WithoutCancel so the client's disconnect can't cancel it, but
// still bounded so a write that's genuinely stuck can't leak forever.
func postResponseContext(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
}

// ociBlobGetHandler serves a blob GET: redirected (307) to a presigned URL
// when the resolved store supports presigning (a tenant's own bucket, or
// the operator-configured default S3/rustfs backend), proxied fully through
// kurra otherwise — this is the actual mechanism behind kurra not wanting
// to be financially responsible for a customer's blob egress. See
// the architecture doc. Manifests are deliberately never presigned — see
// the OCIKindManifests case's comment.
//
// Doesn't delegate to the generic serveArtifactWithAdapter once past the
// presign check: a first-time download (!hit) is the one moment kurra
// ever sees a config blob's bytes on the wire, so this inlines that call
// to get at the hit flag and give maybeRecordOCIConfigMetadata a chance to
// intercept before the bytes are streamed out — see its doc comment.
//
// Resolves ecosystem through deps.OCIImages.ResolveEcosystem before
// building its own cache key: a manifest referencing this digest was
// necessarily fetched first (the distribution spec requires it), so if
// that manifest turned out to be a Helm chart served through a
// "docker"-labeled upstream, recordOCIManifest/recordOCITag already
// filed its structure under "helm" — this blob's own cache row, and its
// own history/chart-metadata extraction below, must land in that same
// partition or every read here misses the write those calls made,
// breaking caching for the mislabeled repo. A digest kurra has never
// seen a manifest reference for (ok false) falls back to ecosystem
// unchanged — nothing to resolve against yet.
func ociBlobGetHandler(c *gin.Context, deps Deps, ecosystem, upstreamID string, parsed OCIParsedPath, adapter registry.Adapter) {
	principal := PrincipalFrom(c)
	if deps.OCIImages != nil {
		if resolved, ok, err := deps.OCIImages.ResolveEcosystem(c.Request.Context(), principal.TenantID, upstreamID, ecosystem, parsed.Repo, parsed.Ref); err == nil && ok {
			ecosystem = resolved
		} else if err != nil {
			slog.WarnContext(c.Request.Context(), "oci ecosystem resolution failed", "ecosystem", ecosystem, "name", parsed.Repo, "digest", parsed.Ref, "err", err)
		}
	}
	art := scopeOCIArtifact(c, registry.Artifact{
		Ecosystem:  ecosystem,
		Name:       parsed.Repo,
		Path:       "blobs/" + parsed.Ref,
		UpstreamID: upstreamID,

		ExpectedSHA256: ociExpectedSHA256(parsed.Ref),
	})
	head := c.Request.Method == http.MethodHead
	// A presigned URL is signed for GET, so a HEAD never redirects to one.
	if url, ok, err := deps.Gateway.PresignGet(c.Request.Context(), principal, art, deps.PresignTTL); err == nil && ok && !head {
		c.Header("Location", url)
		c.AbortWithStatus(http.StatusTemporaryRedirect)
		// PresignGet only succeeds when art already exists in storage (see
		// its doc comment), so reaching here is itself a cache hit — record
		// it, or a tenant whose blobs are always presigned (the common
		// case once anything's cached) never shows a hit at all. bytes is
		// 0, not the real transfer size: the whole point of presigning is
		// that kurra never sees these bytes, so it can't count them
		// without paying for a HEAD request purely to make this number
		// right — see the architecture doc. Detached context: the
		// response is already fully written, same reasoning as
		// postResponseContext's other callers in this file.
		usageCtx, cancel := postResponseContext(c.Request.Context())
		defer cancel()
		if err := deps.Usage.RecordRequest(usageCtx, principal.TenantID, ecosystem, 0, true); err != nil {
			slog.WarnContext(usageCtx, "usage record failed", "err", err)
		}
		return
	}

	ctx := c.Request.Context()
	rc, hit, err := deps.Gateway.FetchWithAdapterAndMode(ctx, principal, art, adapter)
	if !handleFetchError(c, deps, art, err) {
		return
	}
	defer func() { _ = rc.Close() }()

	served := false
	var n int64
	if head {
		// Fills the cache like a GET would (the client pulls the blob next).
		n, err = io.Copy(io.Discard, rc)
		if err != nil {
			slog.WarnContext(ctx, "blob head read failed", "ecosystem", ecosystem, "name", parsed.Repo, "err", err)
			c.Status(http.StatusBadGateway)
			c.Writer.WriteHeaderNow()
			return
		}
		c.Header("Content-Type", "application/octet-stream")
		c.Header("Docker-Content-Digest", parsed.Ref)
		c.Header("Content-Length", strconv.FormatInt(n, 10))
		c.Status(http.StatusOK)
		c.Writer.WriteHeaderNow()
		return
	}
	if !hit {
		if body, buffered := maybeRecordOCIConfigMetadata(ctx, deps, principal.TenantID, upstreamID, ecosystem, parsed.Repo, parsed.Ref, rc); buffered {
			c.Data(http.StatusOK, "", body)
			n = int64(len(body))
			served = true
		}
	}
	if !served {
		var copyErr error
		n, copyErr = io.Copy(c.Writer, rc)
		if copyErr != nil {
			slog.WarnContext(ctx, "artifact copy interrupted", "ecosystem", ecosystem, "name", parsed.Repo, "err", copyErr)
		}
	}

	usageCtx, cancel := postResponseContext(ctx)
	defer cancel()
	if err := deps.Usage.RecordRequest(usageCtx, principal.TenantID, ecosystem, n, hit); err != nil {
		slog.WarnContext(usageCtx, "usage record failed", "err", err)
	}
	recordHealthSuccess(c, deps, principal, art, hit)
}

// OCIUploadInitHandler handles POST /v2/<repo>/blobs/uploads/ — the first
// step of a monolithic blob push (see OCIUploadFinalizeHandler for the
// second). Stateless: no upload session is persisted anywhere. The
// returned id only needs to round-trip through the client's follow-up PUT
// — kurra never looks it back up — so a random opaque value is
// sufficient; there's no session state it could fail to find. Chunked
// upload (PATCH against this Location) isn't supported — see
// the architecture doc's scope-boundary note. Hosted registries only:
// mirrors refuse pushes (ociMirrorRefusesWrite).
func OCIUploadInitHandler(c *gin.Context, repo string) {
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

// ociExpectedSHA256 is the hex a digest-addressed fetch must hash to;
// "" for a tag or any non-sha256 digest, which isn't checked.
func ociExpectedSHA256(ref string) string {
	if !ociDigestPattern.MatchString(ref) {
		return ""
	}
	return strings.TrimPrefix(ref, "sha256:")
}

// IsValidOCIDigest reports whether ref is a well-formed "sha256:<hex>"
// digest — the strict check every handler that uses a client-supplied
// ref as a storage-key segment (registry.Artifact.Path/CacheKey never
// strips ".." or "/") must apply, not OCIIsDigest's bare "contains a
// colon" test, which only distinguishes a digest-shaped ref from a
// tag-shaped one and was never meant to double as a safety check.
// Exported so every OCI-distribution-spec-shaped consumer — the OSS
// mirror in this file and enterprise/helmvirtual's virtual registry
// alike — shares one implementation instead of maintaining independent
// copies that can drift out of sync.
func IsValidOCIDigest(ref string) bool {
	return ociDigestPattern.MatchString(ref)
}

// OCIUploadFinalizeHandler handles the monolithic push's completion:
// PUT /v2/<repo>/blobs/uploads/<uuid>?digest=sha256:<hex>. Bytes go
// straight to the tenant's bucket via a 307 redirect on this very PUT when
// the resolved store can presign — the client's HTTP stack has to replay
// the request (method + body) against the redirect target, which not
// every client library does automatically for a non-GET method (needs
// something like Go's Request.GetBody); this needs empirical verification
// against real docker/oras/crane/helm clients — see
// the architecture doc. Falls back to reading the body into kurra
// itself (verifying the digest as it goes) when no presigning store is
// available. See the architecture doc for why chunked upload isn't
// supported. Hosted registries only, like OCIUploadInitHandler.
func OCIUploadFinalizeHandler(c *gin.Context, deps Deps, ecosystem, upstreamID string, parsed OCIParsedPath) {
	digest := c.Query("digest")
	if !ociDigestPattern.MatchString(digest) {
		c.String(http.StatusBadRequest, "digest query parameter (sha256:<hex>) is required")
		return
	}
	principal := PrincipalFrom(c)
	art := registry.Artifact{Ecosystem: ecosystem, Name: parsed.Repo, Path: "blobs/" + digest, UpstreamID: upstreamID}
	sha256Hex := strings.TrimPrefix(digest, "sha256:")

	if url, ok, err := deps.Gateway.PresignPut(c.Request.Context(), principal, art, deps.PresignTTL, sha256Hex); err == nil && ok {
		c.Header("Location", url)
		c.AbortWithStatus(http.StatusTemporaryRedirect)
		return
	}

	// Fallback: no presigning store — kurra reads the body itself,
	// verifying the digest as it goes (free: these bytes are already
	// being read fully into the process), same posture as
	// cache.Gateway.populate.
	h := sha256.New()
	if _, err := deps.Gateway.PutDirect(c.Request.Context(), principal, art, io.TeeReader(c.Request.Body, h)); err != nil {
		if errors.Is(err, cache.ErrBucketNotConfigured) {
			c.String(http.StatusFailedDependency, "kurra: no storage bucket configured for this tenant\n")
			return
		}
		c.String(http.StatusInternalServerError, "upload failed")
		return
	}
	if hex.EncodeToString(h.Sum(nil)) != sha256Hex {
		_ = deps.Gateway.DeleteDirect(c.Request.Context(), principal, art)
		c.String(http.StatusBadRequest, "uploaded bytes do not match digest")
		return
	}

	c.Header("Docker-Content-Digest", digest)
	c.Header("Location", fmt.Sprintf("/v2/%s/blobs/%s", parsed.Repo, digest))
	c.AbortWithStatus(http.StatusCreated)
}

// OCIManifestDigestPattern extracts every blob digest a manifest/index
// references, by scanning for the "digest":"sha256:<hex>" pairs OCI/Docker
// manifest and index JSON schemas both use for layer/config references —
// deliberately not a full typed model of every schema variant (manifest
// v2, OCI manifest, OCI/Docker index, ...), which would need updating
// every time a new one appears. Pragmatic and schema-drift-resistant.
var OCIManifestDigestPattern = regexp.MustCompile(`"digest"\s*:\s*"(sha256:[0-9a-f]{64})"`)

// ociManifestEnvelope decodes only a manifest/index body's own top-level
// fields — never a regex-style "first occurrence" scan of "mediaType"
// the way OCIManifestDigestPattern scans for "digest": a manifest's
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

// OCIManifestMediaType returns body's own declared Content-Type: its
// top-level "mediaType" field if present, else the distribution-spec
// default for a schemaVersion-2 manifest with none (what a real `helm
// push`-generated manifest actually looks like) — "" only for a
// genuinely malformed/unparseable body.
func OCIManifestMediaType(body []byte) string {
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
// first write, so this reads the (always small, KB-sized) manifest into
// memory first, sniffs its mediaType,
// then serves it with the right header plus Docker-Content-Digest.
func ociManifestGetHandler(c *gin.Context, deps Deps, ecosystem, upstreamID string, parsed OCIParsedPath, adapter registry.Adapter) {
	principal := PrincipalFrom(c)
	art := scopeOCIArtifact(c, registry.Artifact{Ecosystem: ecosystem, Name: parsed.Repo, Path: "manifests/" + parsed.Ref, UpstreamID: upstreamID, ExpectedSHA256: ociExpectedSHA256(parsed.Ref)})

	rc, hit, err := deps.Gateway.FetchWithAdapterAndMode(c.Request.Context(), principal, art, adapter)
	if !handleFetchError(c, deps, art, err) {
		return
	}
	defer func() { _ = rc.Close() }()

	body, err := registry.ReadAllBounded(rc, -1, ociMaxManifestBytes)
	if err != nil {
		slog.WarnContext(c.Request.Context(), "manifest read failed", "ecosystem", ecosystem, "name", parsed.Repo, "err", err)
		c.String(http.StatusBadGateway, "manifest read failed")
		return
	}

	if mt := OCIManifestMediaType(body); mt != "" {
		c.Header("Content-Type", mt)
	}
	c.Header("Docker-Content-Digest", parsed.Ref)
	ociWriteBody(c, http.StatusOK, "", body)

	// Response already written — see postResponseContext's doc for why
	// this can't reuse c.Request.Context() below.
	bgCtx, cancel := postResponseContext(c.Request.Context())
	defer cancel()

	// Digest-addressed, so no tag to record — see recordOCIManifest's doc.
	// The manifest's own cache row above stays keyed by ecosystem (the
	// raw upstream label) — unlike a push, fetching is what produces
	// body here, so there's nothing to detect from it until after that
	// row is already written. resolved only affects usage metering below
	// (a rare path in practice — real pulls resolve tag->digest through
	// ociProxyGetAuthenticated first, which does get this right).
	resolved := recordOCIManifest(bgCtx, deps, principal.TenantID, upstreamID, ecosystem, parsed.Repo, parsed.Ref, body)

	if err := deps.Usage.RecordRequest(bgCtx, principal.TenantID, resolved, int64(len(body)), hit); err != nil {
		slog.WarnContext(bgCtx, "usage record failed", "err", err)
	}
	recordHealthSuccess(c, deps, principal, art, hit)
}

// OCIKind is which distribution-spec endpoint a parsed request path hit.
type OCIKind int

const (
	OCIKindProbe OCIKind = iota
	OCIKindManifests
	OCIKindBlobs
	OCIKindTags
	// OCIKindUploadInit and OCIKindUploadFinalize are the two requests a
	// monolithic blob push makes — see OCIUploadInitHandler/
	// OCIUploadFinalizeHandler.
	OCIKindUploadInit
	OCIKindUploadFinalize
	// OCIKindToken is the distribution-spec token endpoint ociChallenge
	// points clients at — see OCITokenHandler.
	OCIKindToken
)

// OCIParsedPath is a request path split into its distribution-spec parts.
// Exported (along with OCIParsePath and everything else in this
// "OCI"-prefixed group) so an enterprise-only virtual registry
// (helmRegistryOCIHandler, moved to enterprise/helmvirtual) can reuse
// kurra's own distribution-spec parsing/upload/token machinery rather
// than duplicating it — see the architecture doc's "Extending kurra"
// section.
type OCIParsedPath struct {
	Kind OCIKind
	Repo string // may itself contain slashes
	Ref  string // tag or digest; empty for probe/tags
}

// OCIParsePath parses the portion of an OCI request path after "/v2/".
// path never has a leading slash. Repo names can contain slashes, so this
// looks for the rightmost "/manifests/" or "/blobs/" separator rather than
// splitting on the first slash.
func OCIParsePath(path string) (OCIParsedPath, bool) {
	if path == "" {
		return OCIParsedPath{Kind: OCIKindProbe}, true
	}
	if path == "token" {
		// No real distribution-spec path is ever a bare "/v2/<name>"
		// with no "/manifests/", "/blobs/", or "/tags/list" suffix, so
		// this can't collide with a repo actually named "token".
		return OCIParsedPath{Kind: OCIKindToken}, true
	}
	// Checked before the "/blobs/" cut below, since "/blobs/uploads/..."
	// is a substring match for "/blobs/" too. ref holds the (opaque)
	// upload id for a finalize request, empty for an init request.
	if repo, ref, ok := ociCutLastSegment(path, "/blobs/uploads/"); ok && repo != "" {
		if ref == "" {
			return OCIParsedPath{Kind: OCIKindUploadInit, Repo: repo}, true
		}
		return OCIParsedPath{Kind: OCIKindUploadFinalize, Repo: repo, Ref: ref}, true
	}
	if repo, ref, ok := ociCutLastSegment(path, "/manifests/"); ok && repo != "" && ref != "" {
		return OCIParsedPath{Kind: OCIKindManifests, Repo: repo, Ref: ref}, true
	}
	if repo, ref, ok := ociCutLastSegment(path, "/blobs/"); ok && repo != "" && ref != "" {
		return OCIParsedPath{Kind: OCIKindBlobs, Repo: repo, Ref: ref}, true
	}
	if repo, ok := strings.CutSuffix(path, "/tags/list"); ok && repo != "" {
		return OCIParsedPath{Kind: OCIKindTags, Repo: repo}, true
	}
	return OCIParsedPath{}, false
}

// ociCutLastSegment splits path on the last occurrence of sep.
func ociCutLastSegment(path, sep string) (before, after string, ok bool) {
	idx := strings.LastIndex(path, sep)
	if idx == -1 {
		return "", "", false
	}
	return path[:idx], path[idx+len(sep):], true
}

// Repository name and tag grammars from the OCI distribution spec v1.1
// ("Pulling manifests"): https://github.com/opencontainers/distribution-spec/blob/v1.1.0/spec.md#pulling-manifests
var (
	ociRepoNamePattern = regexp.MustCompile(`^[a-z0-9]+((\.|_|__|-+)[a-z0-9]+)*(/[a-z0-9]+((\.|_|__|-+)[a-z0-9]+)*)*$`)
	ociTagPattern      = regexp.MustCompile(`^[a-zA-Z0-9_][a-zA-Z0-9._-]{0,127}$`)
)

const (
	// ociMaxManifestBytes is the distribution spec's recommended manifest ceiling (4 MiB).
	ociMaxManifestBytes = 4 << 20
	// ociMaxTagsBytes bounds tags/list and referrers bodies; 1 MiB is a generous ceiling, not measured against a real registry.
	ociMaxTagsBytes = 1 << 20
)

// ociResponseLimit picks the byte cap for a buffered upstream response from its "/v2/" path.
func ociResponseLimit(path string) int64 {
	if strings.HasPrefix(path, "manifests/") || strings.Contains(path, "/manifests/") {
		return ociMaxManifestBytes
	}
	return ociMaxTagsBytes
}

// ociMaxRepoNameLen is the spec's 255-character name limit.
const ociMaxRepoNameLen = 255

// OCIValidRepoName reports whether name matches the distribution-spec
// repository name grammar. That grammar admits no "..", ".", empty
// segments, uppercase, control characters or URL delimiters, so a valid
// name is safe in an upstream URL and a storage key.
func OCIValidRepoName(name string) bool {
	return len(name) <= ociMaxRepoNameLen && ociRepoNamePattern.MatchString(name)
}

// OCIValidTag reports whether tag matches the distribution-spec tag grammar.
func OCIValidTag(tag string) bool {
	return ociTagPattern.MatchString(tag)
}

// ociError writes a distribution-spec error body.
func ociError(c *gin.Context, status int, code, message string) {
	c.AbortWithStatusJSON(status, gin.H{"errors": []gin.H{{"code": code, "message": message}}})
}

// OCIIsDigest reports whether ref is a content digest ("sha256:<hex>")
// rather than a tag. The distribution spec's tag grammar
// ([a-zA-Z0-9_][a-zA-Z0-9._-]{0,127}) excludes ':', while every digest
// algorithm is written "<algorithm>:<hex>", so this is unambiguous.
func OCIIsDigest(ref string) bool {
	return strings.Contains(ref, ":")
}

// ociProxyGet live-proxies a single, anonymous GET to base
// ("<scheme>://<host>"), uncached. path is the portion after "/v2/".
// accept, if non-empty, sets the Accept header — used for manifest
// requests. Only ever safe to use unauthenticated against an upstream
// that itself allows an anonymous request through — see
// ociProxyGetAuthenticated for the distribution-spec-challenge-aware
// version every real registry (Docker Hub, GHCR, Quay, registry.k8s.io)
// actually needs.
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
	defer func() { _ = resp.Body.Close() }()
	relayOCIResponse(c, resp, ociResponseLimit(path))
}

// ociProxyGetAuthenticated live-proxies a single GET for a live,
// never-cached route (tags/list, tag-addressed manifest GET) — unlike
// ociProxyGet, it runs the same challenge-response/credential dance as
// the cached digest-addressed path (via adapter's
// registry.ResponseFetchingAdapter), rather than a bare anonymous
// request. Needed because a real registry 401s an anonymous request even
// against these routes for a public repo — confirmed live against
// Docker Hub, GHCR, Quay, and registry.k8s.io — so the plain
// ociProxyGet used here previously made any tag-based `docker pull`
// fail outright against every one of them, even with a valid kurra
// token: the upstream's own unrelated anonymous 401 got relayed back as
// if kurra itself had rejected the client. See tests/docker/README.md.
// repo/artPath split the same way registry.Artifact.Name/Path do
// everywhere else in this file (e.g. ociManifestGetHandler) — artPath is
// the distribution-spec suffix after repo, e.g. "tags/list" or
// "manifests/latest".
func ociProxyGetAuthenticated(c *gin.Context, deps Deps, adapter registry.Adapter, ecosystem, upstreamID, repo, artPath string) {
	respAdapter, ok := adapter.(registry.ResponseFetchingAdapter)
	if !ok {
		// Every production OCI/Helm adapter (ociAdapterFactory) implements
		// this — only reachable if a test double doesn't, which is a test
		// bug, not a runtime condition to degrade gracefully for.
		c.String(http.StatusInternalServerError, "adapter does not support live-proxied fetch")
		return
	}

	art := scopeOCIArtifact(c, registry.Artifact{Ecosystem: ecosystem, Name: repo, Path: artPath, UpstreamID: upstreamID})
	principal := PrincipalFrom(c)

	// Security-audit follow-up (2026-09-29, on top of Finding 1's
	// 2026-09-28 report): this is a live, never-cached proxy — it never
	// goes through cache.Gateway, so it misses the org-context tagging
	// Gateway.fetchMode/FetchMetadataLive apply as their own single
	// choke point (see netguard.ContextWithOrgID's doc). Without this,
	// an organization's configured private-network allowlist
	// (enterprise/netallowlist) silently has no effect on tag-addressed
	// manifest GETs / tags/list — the *default-deny* SSRF posture is
	// unaffected (registry.NewUpstreamHTTPClient's dial-time check still
	// runs either way), only the opt-in allowlist bypass silently
	// no-ops for this one code path. ctx (not c.Request.Context()) is
	// used for every call below that can reach the upstream.
	ctx := netguard.ContextWithOrgID(c.Request.Context(), principal.OrganizationID)

	// Checked before this ever reaches the upstream, not after — unlike
	// the digest-addressed path (ociManifestGetHandler, via
	// Gateway.FetchWithAdapterAndMode's own checkBlocklist), this
	// function relays the response to the client live as it's read (see
	// relayOCIResponse below), so by the time a tag-addressed manifest's
	// digest is known there is nothing left to refuse — the body's
	// already gone out. Version is always empty for docker/helm (see
	// registry.Artifact.Version's doc), so a manual override only ever
	// exists at this whole-name grain anyway — the same grain
	// Blocklist.Check resolves to for the digest-addressed path too, and
	// the reason this can run before repo's content is even known to be
	// a chart or an image (see recordOCIManifest's doc on ecosystem vs.
	// resolved). handleFetchError gives this the identical 451 response
	// (and logging) a blocked digest-addressed fetch already gets.
	if deps.Blocklist != nil {
		verdict, err := deps.Blocklist.Check(ctx, principal, art)
		if err != nil {
			// Same "degrade to allow" posture as cache.checkBlocklist's own
			// doc: a governance-store hiccup must never turn into "every
			// tag pull fails."
			slog.WarnContext(ctx, "governance check failed, allowing", "ecosystem", ecosystem, "name", repo, "err", err)
		} else if verdict.Decision != policy.Allow {
			handleFetchError(c, deps, art, &cache.ErrArtifactBlocked{Artifact: art, Verdict: verdict})
			return
		}
	}

	cred, err := deps.Gateway.ResolveCredential(ctx, principal, art)
	if err != nil {
		handleFetchError(c, deps, art, err)
		return
	}

	resp, err := respAdapter.FetchResponse(ctx, art, cred)
	if err != nil {
		c.String(http.StatusBadGateway, "upstream unavailable")
		return
	}
	defer func() { _ = resp.Body.Close() }()
	body := relayOCIResponse(c, resp, ociResponseLimit(artPath))

	// This is the *only* place a tag ever resolves to a digest anywhere
	// in kurra — see internal/ociimage's package doc. Guarded to the
	// tag-addressed-manifest case specifically: this same function also
	// serves tags/list (artPath == "tags/list", no digest to record) and
	// can itself be reached for a digest-addressed manifest ref
	// (ociMirrorHandler never actually does that — digests go through
	// the cached path — but nothing else here enforces it).
	if tag, isManifest := strings.CutPrefix(artPath, "manifests/"); isManifest && resp.StatusCode == http.StatusOK && !OCIIsDigest(tag) {
		// Response already relayed to the client above — see
		// postResponseContext's doc for why recording below can't reuse
		// c.Request.Context().
		ctx, cancel := postResponseContext(c.Request.Context())
		defer cancel()
		digest := resp.Header.Get("Docker-Content-Digest")
		sum := sha256.Sum256(body)
		computed := "sha256:" + hex.EncodeToString(sum[:])
		if digest == "" {
			// Not every registry echoes the digest back on a tag-addressed
			// GET; the manifest is content-addressed by its own sha256
			// regardless, so this is exactly the digest a client would
			// compute itself, not a guess.
			digest = computed
		} else if ociDigestPattern.MatchString(digest) && digest != computed {
			// Never file a body under a digest it doesn't hash to.
			slog.ErrorContext(ctx, "tag manifest does not match its Docker-Content-Digest, not recorded",
				"ecosystem", ecosystem, "name", repo, "tag", tag, "claimed", digest, "computed", computed)
			return
		}
		mediaType := OCIManifestMediaType(body)
		// recordOCIManifest first — its return is the ecosystem this tag
		// pointer must be filed under too, not the raw upstream label
		// (see its doc): a chart pulled by tag through a "docker"-labeled
		// upstream must resolve to the same "helm" partition both rows
		// end up in, or a later blob GET's ResolveEcosystem lookup and
		// this repo's own tag listing would disagree with each other.
		resolved := recordOCIManifest(ctx, deps, principal.TenantID, upstreamID, ecosystem, repo, digest, body)
		recordOCITag(ctx, deps, principal.TenantID, upstreamID, resolved, repo, tag, digest, mediaType)

		// Files this exact manifest under its own digest — the same
		// storage key and catalog row a subsequent digest-addressed GET
		// (ociManifestGetHandler) would produce, filed under resolved
		// (not the raw ecosystem param) for the same reason recordOCITag
		// just above is: everything downstream (the console's package
		// browser and artifact-detail lookup) keys off resolved, not the
		// upstream's own label. Without this, a tag-only-resolved
		// manifest is visible in the tags list and Chart-metadata parsing
		// (both ociimage/manifesttag-backed) but 404s on
		// artifacts/lookup — see PopulateFromBytes's doc.
		manifestArt := scopeOCIArtifact(c, registry.Artifact{Ecosystem: resolved, Name: repo, Path: "manifests/" + digest, UpstreamID: upstreamID, ExpectedSHA256: ociExpectedSHA256(digest)})
		if err := deps.Gateway.PopulateFromBytes(ctx, principal, manifestArt, body); err != nil {
			slog.WarnContext(ctx, "populate tag-resolved manifest failed", "ecosystem", resolved, "name", repo, "digest", digest, "err", err)
		}
	}
}

// relayOCIResponse copies resp's status, the handful of headers a
// distribution-spec client actually reads, and its body onto c — shared
// by ociProxyGet and ociProxyGetAuthenticated, whose only difference is
// how resp was obtained. Buffers the body into memory first rather than
// io.Copy-ing it straight through: both routes this serves (tags/list,
// a tag-addressed manifest) are always small JSON documents, never a
// blob (blobs have their own presigned/proxied path — ociBlobGetHandler),
// and a real `docker pull` hard-fails ("missing or empty Content-Length
// header") against a chunked response with no Content-Length — which is
// exactly what c.AbortWithStatus followed by io.Copy produces, since
// Go's server can't compute one once headers are already flushed before
// the body's written. Same buffer-then-c.Data shape
// ociManifestGetHandler already uses for the cached digest-addressed
// path, for the same reason. Returns the body it relayed (nil on a read
// failure, having already written the error response) — ociProxyGet
// discards it, but ociProxyGetAuthenticated's manifest-tag branch needs
// it to record the manifest's structure (see recordOCIManifest).
//
// An upstream 401/403 is never relayed as-is: containerd answers a
// relayed challenge by sending the client's kurra credentials to the
// upstream's realm. It becomes kurra's own 403 DENIED, and
// no upstream WWW-Authenticate is ever copied.
//
// The body is read through registry.ReadAllBounded with limit; past it
// the client gets a 502 and nothing of the body.
func relayOCIResponse(c *gin.Context, resp *http.Response, limit int64) []byte {
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		c.JSON(http.StatusForbidden, gin.H{"errors": []gin.H{{
			"code":    "DENIED",
			"message": "upstream registry denied access; check this mirror's upstream credential",
		}}})
		return nil
	}
	digest := resp.Header.Get("Docker-Content-Digest")

	body, err := registry.ReadAllBounded(resp.Body, resp.ContentLength, limit)
	if err != nil {
		slog.WarnContext(c.Request.Context(), "upstream read failed", "err", err)
		c.String(http.StatusBadGateway, "upstream read failed")
		return nil
	}
	if digest == "" && c.Request.Method == http.MethodHead && resp.StatusCode == http.StatusOK && strings.Contains(c.Request.URL.Path, "/manifests/") {
		sum := sha256.Sum256(body)
		digest = "sha256:" + hex.EncodeToString(sum[:])
	}
	if digest != "" {
		c.Header("Docker-Content-Digest", digest)
	}
	ociWriteBody(c, resp.StatusCode, resp.Header.Get("Content-Type"), body)
	return body
}

// ociWriteBody is c.Data, except HEAD gets the headers (with the Content-Length
// the GET would carry) and no body.
func ociWriteBody(c *gin.Context, status int, contentType string, body []byte) {
	if c.Request.Method != http.MethodHead {
		c.Data(status, contentType, body)
		return
	}
	if contentType != "" {
		c.Header("Content-Type", contentType)
	}
	c.Header("Content-Length", strconv.Itoa(len(body)))
	c.Status(status)
	c.Writer.WriteHeaderNow()
}
