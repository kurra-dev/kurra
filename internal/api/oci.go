package api

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/homebrewpackage"
	"github.com/kurra-dev/kurra/internal/ocimirror"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/registry"
	ociregistry "github.com/kurra-dev/kurra/internal/registry/oci"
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
	if !ok {
		if repo, digest, isReferrers := ociParseReferrers(path); isReferrers {
			parsed, ok = OCIParsedPath{Kind: ociKindReferrers, Repo: repo, Ref: digest}, true
		}
	}
	if !ok || parsed.Repo == "" {
		return challenge
	}
	switch parsed.Kind {
	case OCIKindManifests, OCIKindBlobs, OCIKindTags, ociKindReferrers, OCIKindUploadInit, OCIKindUploadFinalize:
		scope := fmt.Sprintf("repository:%s:%s", parsed.Repo, ociChallengeActions(c.Request.Method))
		return challenge + fmt.Sprintf(`,scope=%q`, scope)
	default:
		return challenge
	}
}

// ociMirror is the mirror an OCI mirror handler serves.
type ociMirror struct {
	// upstreamID keys the mirror's cache entries and catalog rows. For a
	// mirror registry it is the registry's id.
	upstreamID string
	// Mirror is the upstream. Its RegistryID, TenantID and CredentialID are
	// set for a mirror registry: its cache scope, its tenant (whose registered
	// keys judge a chart's provenance) and the shared upstream credential it
	// references, if any.
	ocimirror.Mirror
}

const ociMirrorContextKey = "oci.mirror"

// isDockerRegistry reports a Docker mirror registry, as opposed to a Helm
// upstream served by the same handler.
func (m ociMirror) isDockerRegistry() bool {
	return m.RegistryID != "" && m.Ecosystem == ecosystem.Docker
}

// anonymousHub reports a Docker Hub mirror with no credential, whose pulls
// draw on the limit shared by every anonymous caller of the egress address.
func (m ociMirror) anonymousHub() bool {
	return m.isDockerRegistry() && m.CredentialID == "" && registries.IsDockerHubHost(m.Host)
}

// ociMirrorFrom is the mirror the request is being served for.
func ociMirrorFrom(c *gin.Context) (ociMirror, bool) {
	v, ok := c.Get(ociMirrorContextKey)
	if !ok {
		return ociMirror{}, false
	}
	m, ok := v.(ociMirror)
	return m, ok
}

// ociHubRepo is the name Docker Hub stores a repository under: a name with a
// single segment ("alpine") lives in the library namespace.
func ociHubRepo(m ociMirror, repo string) string {
	if m.isDockerRegistry() && registries.IsDockerHubHost(m.Host) && repo != "" && !strings.Contains(repo, "/") {
		return "library/" + repo
	}
	return repo
}

// scopeOCIArtifact adds the mirror registry's cache scope and credential to
// art, for a request served by a mirror registry. It leaves art alone for a
// mirror that is not a registry.
func scopeOCIArtifact(c *gin.Context, art registry.Artifact) registry.Artifact {
	if v, ok := c.Get(ociMirrorContextKey); ok {
		art = v.(ociMirror).Scope(art)
	}
	return art
}

// ociAdapterFactory constructs the registry.Adapter used for the cached
// (digest-addressed) path. A package-level var so tests can substitute a
// fake without a network dependency — see oci_test.go.
var ociAdapterFactory = func(eco ecosystem.Ecosystem, upstreamHost string) registry.Adapter {
	return ocimirror.Mirror{Ecosystem: eco, Host: upstreamHost}.Adapter(nil)
}

func ociMirrorHandler(m ociMirror, deps Deps) gin.HandlerFunc {
	upstreamID, ecosystem := m.upstreamID, m.Ecosystem
	adapter := ociAdapterFactory(ecosystem, m.Host)
	// Built per request (see ociAdapterFactory's own doc), so it doesn't
	// go through cmd/kurra's central adapter-registration loop that sets
	// Client on every ecosystem registered there — set it here instead.
	// The type assertion is nil-safe against a test's fake adapter (see
	// oci_test.go), which just isn't a *ociregistry.Adapter and so is
	// left alone. See the 2026-09-22 performance audit Finding 2.
	if real, ok := adapter.(*ociregistry.Adapter); ok && deps.UpstreamHTTPClient != nil {
		real.Client = deps.UpstreamHTTPClient
	}
	if real, ok := adapter.(*ociregistry.Adapter); ok && m.Scheme != "" {
		real.Scheme = m.Scheme
	}
	if real, ok := adapter.(*ociregistry.Adapter); ok {
		real.Lineage = deps.OCILineage
		if m.RegistryID != "" {
			real.Keys = registryKeyProvider(deps, m.TenantID, m.RegistryID)
		}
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
			if repo, digest, isReferrers := ociParseReferrers(path); isReferrers {
				parsed, ok = OCIParsedPath{Kind: ociKindReferrers, Repo: repo, Ref: digest}, true
			}
		}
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
		// Docker Hub files "alpine" as library/alpine; the upstream URL, the
		// token scope, the cache key and the reservation check all use that
		// one name.
		parsed.Repo = ociHubRepo(m, parsed.Repo)
		switch parsed.Kind {
		case OCIKindManifests, OCIKindBlobs, OCIKindTags, ociKindReferrers:
			// Before any cache or upstream access, so a copy cached earlier is
			// not served for a reserved name either.
			if ociHomebrewRepository(parsed.Repo) {
				ociError(c, http.StatusForbidden, "DENIED", ociHomebrewRefusal)
				return
			}
			if ociMirrorDenied(c, deps, m, parsed.Repo) {
				return
			}
		}

		switch parsed.Kind {
		case OCIKindProbe:
			// Answered locally, not proxied upstream. By the time this
			// runs, WithOCIAuth + ociSameTenant have already
			// verified the caller against kurra itself — which is all
			// this endpoint is meant to confirm: "am I, the registry
			// this client is talking to, reachable and did it accept my
			// credential." A real distribution-spec client (docker
			// login, helm registry login) re-probes this exact endpoint
			// right after exchanging its credential for a bearer token,
			// purely to verify that exchange worked — not to check
			// whether the upstream kurra mirrors is itself up. This
			// used to proxy the probe upstream instead,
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
			artPath, ok := ociTagsPath(c, parsed.Repo)
			if !ok {
				return
			}
			ociProxyGetAuthenticated(c, deps, adapter, ecosystem, upstreamID, parsed.Repo, artPath)

		case ociKindReferrers:
			if c.Request.Method != http.MethodGet {
				c.AbortWithStatus(http.StatusNotFound)
				return
			}
			artPath, ok := ociReferrersPath(c, parsed.Ref)
			if !ok {
				return
			}
			ociProxyGetAuthenticated(c, deps, adapter, ecosystem, upstreamID, parsed.Repo, artPath)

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
func ociBlobGetHandler(c *gin.Context, deps Deps, eco ecosystem.Ecosystem, upstreamID string, parsed OCIParsedPath, adapter registry.Adapter) {
	principal := PrincipalFrom(c)
	if deps.OCIImages != nil {
		if resolved, ok, err := deps.OCIImages.ResolveEcosystem(c.Request.Context(), principal.TenantID, upstreamID, string(eco), parsed.Repo, parsed.Ref); err == nil && ok {
			eco = ecosystem.Ecosystem(resolved)
		} else if err != nil {
			slog.WarnContext(c.Request.Context(), "oci ecosystem resolution failed", "ecosystem", eco, "name", parsed.Repo, "digest", parsed.Ref, "err", err)
		}
	}
	art := scopeOCIArtifact(c, registry.Artifact{
		Ecosystem:  string(eco),
		Name:       parsed.Repo,
		Path:       "blobs/" + parsed.Ref,
		UpstreamID: upstreamID,

		ExpectedSHA256: ociExpectedSHA256(parsed.Ref),
	})
	serveBlob(c, deps, art, adapter, parsed.Ref, func(ctx context.Context, rc io.Reader) ([]byte, bool, error) {
		return maybeRecordOCIConfigMetadata(ctx, deps, principal.TenantID, upstreamID, eco, parsed.Repo, parsed.Ref, rc)
	})
}

// ociHomebrewRepository reports whether repo holds Homebrew bottles. Every OCI
// mirror refuses them, whatever its upstream: they are served by homebrew
// registries, which gate them as formulae. A Docker mirror would serve them
// under the repository's name, past every homebrew control.
func ociHomebrewRepository(repo string) bool {
	return strings.HasPrefix(repo, homebrewpackage.CorePrefix) || strings.HasPrefix(repo, "homebrew/portable-ruby/")
}

const ociHomebrewRefusal = "Homebrew bottles are served by a homebrew registry, not an OCI mirror; point HOMEBREW_ARTIFACT_DOMAIN at one"

// blobMissHook may read a blob fetched cold before it is streamed, buffering
// it whole (buffered true) to serve from body instead.
type blobMissHook func(ctx context.Context, rc io.Reader) (body []byte, buffered bool, err error)

// serveBlob serves the blob art names by digest, GET or HEAD, through the
// gateway: the name gates first, then a HEAD answered from the cache's
// metadata, a redirect to storage, a range of a cached blob, or the stream.
// onMiss, when set, sees a cold fetch's body first.
func serveBlob(c *gin.Context, deps Deps, art registry.Artifact, adapter registry.Adapter, digest string, onMiss blobMissHook) {
	principal := PrincipalFrom(c)
	eco := art.Ecosystem
	if !checkEcosystemEnabled(c, deps, principal, art) || !checkReputationGate(c, deps, principal, art) {
		return
	}
	ctx := c.Request.Context()
	head := c.Request.Method == http.MethodHead
	if head {
		// A cached blob's HEAD is answered from its metadata.
		size, found, err := deps.Gateway.StatHit(ctx, principal, art, adapter)
		if err != nil {
			ociFetchError(c, deps, art, err)
			return
		}
		if found && size >= 0 {
			writeOCIBlobHead(c, digest, size)
			return
		}
	}

	// A HEAD never redirects: a presigned URL is signed for GET.
	opts := cache.DeliverOptions{NoTail: true}
	if !head {
		opts = deliverOptions(c, deps, principal, art, registries.RouteArtifact)
	}
	// A redirect hands the Range header to storage with the client; only a
	// stream is ranged here.
	var br *cachedRange
	if !head && !opts.Redirect && c.GetHeader("Range") != "" {
		var done bool
		if br, done = cachedBlobRange(c, deps, principal, art, adapter); done {
			return
		}
		if br != nil {
			opts.Offset = br.start
		}
	}
	d, err := deps.Gateway.Deliver(ctx, principal, art, adapter, opts)
	if err != nil {
		noteOpenFailure(c, err, artifactStream(art, false))
		ociFetchError(c, deps, art, err)
		return
	}
	if d.Redirect != nil {
		writeRedirect(c, deps, principal, art, d)
		return
	}
	rc, hit := d.Body, d.Hit
	defer func() { _ = rc.Close() }()
	if !head {
		setArtifactCacheStatus(c, hit)
		if hit {
			c.Header("Accept-Ranges", "bytes")
		}
	}
	// The body starts where the client asked only when the blob was a hit that
	// storage could read from there; otherwise the whole blob goes out as a 200,
	// which a resuming client starts over from.
	var body io.Reader = rc
	if br != nil && hit && d.Offset == br.start {
		body = io.LimitReader(rc, br.length)
		br.writeHeaders(c)
	} else if !head {
		setContentLength(c, d)
	}

	served := false
	var n int64
	if head {
		// Fills the cache like a GET would (the client pulls the blob next).
		n, err = io.Copy(io.Discard, rc)
		if err != nil {
			slog.WarnContext(ctx, "blob head read failed", "ecosystem", eco, "name", art.Name, "err", err)
			c.Status(http.StatusBadGateway)
			c.Writer.WriteHeaderNow()
			return
		}
		writeOCIBlobHead(c, digest, n)
		return
	}
	if !hit && onMiss != nil {
		body, buffered, err := onMiss(ctx, rc)
		if err != nil {
			slog.WarnContext(ctx, "oci config blob refused", "ecosystem", eco, "name", art.Name, "err", err)
			c.Status(http.StatusBadGateway)
			return
		}
		if buffered {
			c.Data(http.StatusOK, "", body)
			n = int64(max(c.Writer.Size(), 0))
			served = true
		}
	}
	if !served {
		// See streamFetched: a refusal verified at EOF cuts the connection.
		var copyErr error
		n, copyErr = StreamBody(c, body, deliveredStream(art, d))
		if copyErr != nil {
			recordStreamUsage(c, deps, principal.TenantID, eco, n, hit)
			slog.WarnContext(ctx, "artifact copy interrupted", "ecosystem", eco, "name", art.Name, "err", copyErr)
			return
		}
	}

	recordStreamUsage(c, deps, principal.TenantID, eco, n, hit)
	recordHealthSuccess(c, deps, principal, art, hit || d.HealthReported)
}

// writeOCIBlobHead answers a blob HEAD with its size and digest and no body.
func writeOCIBlobHead(c *gin.Context, digest string, size int64) {
	c.Header("Content-Type", "application/octet-stream")
	c.Header("Docker-Content-Digest", digest)
	c.Header("Content-Length", strconv.FormatInt(size, 10))
	c.Header("Accept-Ranges", "bytes")
	c.Status(http.StatusOK)
	c.Writer.WriteHeaderNow()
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

// ociVerdictStorageKey is the storage key the gateway would scope a manifest's
// verdict to, computed with the artifact's version empty so a tag carried for
// the verification decision does not move the verdict off the key the
// digest-addressed GET reads it back from. It mirrors the gateway's own
// scoping: a registry's artifact lives under the registry id, else the tenant.
func ociVerdictStorageKey(principal auth.Principal, art registry.Artifact) string {
	art.Version = ""
	if art.RegistryID != "" {
		return art.RegistryID + "/" + art.CacheKey()
	}
	return principal.TenantID + "/" + art.CacheKey()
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
	SchemaVersion int               `json:"schemaVersion"`
	MediaType     string            `json:"mediaType"`
	Manifests     []json.RawMessage `json:"manifests"`
}

// OCIManifestMediaType returns body's own declared Content-Type: its
// top-level "mediaType" field if present, else the OCI type its shape
// implies for a schemaVersion-2 body with none — an index when it lists
// child manifests (Homebrew's bottle indexes on ghcr.io), otherwise an
// image manifest (what a real `helm push`-generated manifest looks like).
// "" only for a genuinely malformed/unparseable body.
func OCIManifestMediaType(body []byte) string {
	var env ociManifestEnvelope
	if err := json.Unmarshal(body, &env); err != nil {
		return ""
	}
	if env.MediaType != "" {
		return env.MediaType
	}
	if env.SchemaVersion != 2 {
		return ""
	}
	if env.Manifests != nil {
		return "application/vnd.oci.image.index.v1+json"
	}
	return "application/vnd.oci.image.manifest.v1+json"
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
func ociManifestGetHandler(c *gin.Context, deps Deps, ecosystem ecosystem.Ecosystem, upstreamID string, parsed OCIParsedPath, adapter registry.Adapter) {
	principal := PrincipalFrom(c)
	art := scopeOCIArtifact(c, registry.Artifact{Ecosystem: string(ecosystem), Name: parsed.Repo, Path: "manifests/" + parsed.Ref, UpstreamID: upstreamID, ExpectedSHA256: ociExpectedSHA256(parsed.Ref)})

	rc, hit, err := deps.Gateway.FetchWithAdapter(c.Request.Context(), principal, art, adapter)
	if err != nil {
		ociFetchError(c, deps, art, err)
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
	setArtifactCacheStatus(c, hit)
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
	recordOCIBuildInfo(bgCtx, c, deps, principal.TenantID, upstreamID, resolved, parsed.Repo, parsed.Ref, body)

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
// "OCI"-prefixed group) for the consumers outside this package that share
// kurra's distribution-spec parsing.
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

// ociMaxManifestBytes is the distribution spec's recommended manifest ceiling (4 MiB).
const ociMaxManifestBytes = 4 << 20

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

// ociProxyGetAuthenticated serves a live, mutable route (a tag-addressed
// manifest, tags/list, referrers) through cache.Gateway.FetchMetadataLiveThrottled:
// the same challenge-response/credential dance as the cached digest-addressed
// path (a real registry 401s an anonymous request even for a public repo),
// metered against the mirror's credential or the shared anonymous budget,
// kept away from the upstream while it asks for time, and answered with the
// last good copy (Warning and Age headers) when it is down or throttling.
// repo/artPath split the same way registry.Artifact.Name/Path do everywhere
// else in this file — artPath is the distribution-spec suffix after repo, e.g.
// "tags/list?n=10" or "manifests/latest". Nothing of the upstream's response
// reaches the client but the body, its content type and a pagination Link
// rewritten to kurra.
func ociProxyGetAuthenticated(c *gin.Context, deps Deps, adapter registry.Adapter, ecosystem ecosystem.Ecosystem, upstreamID, repo, artPath string) {
	art := scopeOCIArtifact(c, registry.Artifact{Ecosystem: string(ecosystem), Name: repo, Path: artPath, UpstreamID: upstreamID})
	principal := PrincipalFrom(c)

	// Checked before the upstream is contacted: the digest-addressed path
	// gets this from the gateway's own checkBlocklist, but a live route never
	// reaches that. Version is always empty for docker/helm (see
	// registry.Artifact.Version's doc), so a manual override only ever exists
	// at this whole-name grain anyway, which is also the grain Blocklist.Check
	// resolves to for the digest-addressed path. handleFetchError gives this
	// the identical 451 response a blocked digest-addressed fetch gets.
	// The gateway's own check also indexes the refusal, so a tag pull that is
	// turned away shows in the blocked-artifacts index like a digest pull.
	// The name gates a blob or digest pull runs come first, so a tag, tag
	// list or referrers index of a refused repository is not served either.
	ctx := c.Request.Context()
	if !checkEcosystemEnabled(c, deps, principal, art) || !checkReputationGate(c, deps, principal, art) {
		return
	}
	if err := deps.Gateway.CheckBlocklist(ctx, principal, art); err != nil {
		handleFetchError(c, deps, art, err)
		return
	}

	tag, isManifest := strings.CutPrefix(artPath, "manifests/")
	fetchLive := deps.Gateway.FetchMetadataLiveThrottled
	if isManifest && c.Request.Method == http.MethodHead {
		// Answered by the upstream's HEAD and the copy held of the digest it
		// names, when there is one.
		fetchLive = deps.Gateway.FetchMetadataLiveHead
	}
	res, err := fetchLive(c.Request.Context(), principal, art, adapter)
	if err != nil {
		ociFetchError(c, deps, art, err)
		return
	}
	switch res.StatusCode {
	case http.StatusOK:
	case http.StatusNotFound:
		// Relayed as the upstream's own answer: for referrers it is what
		// tells the client to fall back to the referrers tag schema, and
		// no index is ever made up.
		if len(res.Body) == 0 {
			ociError(c, http.StatusNotFound, ociNotFoundCode(artPath), "not found")
			return
		}
		ociWriteBody(c, http.StatusNotFound, res.ContentType, res.Body)
		c.Abort()
		return
	case http.StatusUnauthorized, http.StatusForbidden:
		ociFetchError(c, deps, art, &registry.ErrUpstreamStatus{Artifact: art, StatusCode: res.StatusCode})
		return
	default:
		ociFetchError(c, deps, art, &registry.ErrUpstreamStatus{Artifact: art, StatusCode: http.StatusBadGateway})
		return
	}

	body := res.Body
	sum := sha256.Sum256(body)
	digest := "sha256:" + hex.EncodeToString(sum[:])
	contentType := res.ContentType
	// The manifest a tag resolves to is judged by the blocklist and by the registry
	// signature and build attestation policies before it is relayed, as the same manifest
	// pulled by digest would be: a client that pulls by tag never asks for it by
	// digest, so this is the only place those policies reach it. When the
	// upstream only confirmed the tag still names a manifest held here, the
	// verdict kept for it is used.
	var judged registry.Artifact
	recorded := false
	if isManifest && !OCIIsDigest(tag) {
		judged = scopeOCIArtifact(c, registry.Artifact{Ecosystem: string(ecosystem), Name: repo, Path: "manifests/" + digest, UpstreamID: upstreamID, ExpectedSHA256: ociExpectedSHA256(digest)})
		// The check above saw only the tag; a block can name the manifest.
		if err := deps.Gateway.CheckBlocklist(ctx, principal, judged); err != nil {
			ociFetchError(c, deps, judged, err)
			return
		}
		// The verdict is read back by the digest-addressed manifest GET, which
		// has no tag, so pin it to the version-less storage key (computed as
		// the gateway computes it) before carrying the tag on the artifact for
		// the verification decision. Without the pin, binding the tag would key
		// the verdict under a tag path nothing else reads.
		judged.StorageKey = ociVerdictStorageKey(principal, judged)
		judged.Version = tag
		check := deps.Gateway.CheckPoliciesForBytes
		if res.Confirmed {
			check = deps.Gateway.CheckPoliciesForResolved
		}
		var err error
		if recorded, err = check(ctx, principal, judged, adapter, body); err != nil {
			ociFetchError(c, deps, judged, err)
			return
		}
	}
	if isManifest {
		if mt := OCIManifestMediaType(body); mt != "" {
			contentType = mt
		}
		c.Header("Docker-Content-Digest", digest)
	} else if contentType == "" {
		contentType = "application/json"
	}
	if link := ociRewriteLink(res.Link); link != "" {
		c.Header("Link", link)
	}
	setStaleHeaders(c, res)
	ociWriteBody(c, http.StatusOK, contentType, body)

	// This is the *only* place a tag ever resolves to a digest anywhere
	// in kurra — see internal/ociimage's package doc. Guarded to the
	// tag-addressed-manifest case specifically: this same function also
	// serves tags/list and referrers (no digest to record). A copy served
	// stale was recorded when it was fresh.
	if isManifest && !res.Stale && !OCIIsDigest(tag) {
		// Response already written above — see postResponseContext's doc
		// for why recording below can't reuse c.Request.Context().
		ctx, cancel := postResponseContext(c.Request.Context())
		defer cancel()
		mediaType := OCIManifestMediaType(body)
		// recordOCIManifest first — its return is the ecosystem this tag
		// pointer must be filed under too, not the raw upstream label
		// (see its doc): a chart pulled by tag through a "docker"-labeled
		// upstream must resolve to the same "helm" partition both rows
		// end up in, or a later blob GET's ResolveEcosystem lookup and
		// this repo's own tag listing would disagree with each other.
		resolved := recordOCIManifest(ctx, deps, principal.TenantID, upstreamID, ecosystem, repo, digest, body)
		recordOCITag(ctx, deps, principal.TenantID, upstreamID, resolved, repo, tag, digest, mediaType)
		recordOCIBuildInfo(ctx, c, deps, principal.TenantID, upstreamID, resolved, repo, digest, body)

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
		} else {
			// Recorded here because this is the one place an index pulled by
			// tag is seen: the manifests it lists are then pulled by digest.
			// Not verified again when it was just judged, under the ecosystem
			// it was pulled through: that verdict was judged before the file
			// was stored, so it is written to the file's record now.
			if !recorded || manifestArt.Ecosystem != judged.Ecosystem {
				deps.Gateway.VerifyPopulated(ctx, principal, manifestArt, adapter, body)
			} else {
				deps.Gateway.KeepJudged(ctx, principal, manifestArt)
			}
		}
	}
}

// ociWriteBody is c.Data, except HEAD gets the headers (with the Content-Length
// the GET would carry) and no body. A buffered body always carries its
// Content-Length: a real `docker pull` hard-fails ("missing or empty
// Content-Length header") against a chunked response without one.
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
