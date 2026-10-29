package api

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"path"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/debfile"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/registry"
	aptregistry "github.com/kurra-dev/kurra/internal/registry/apt"
)

// aptDeniedMessage is the reason a denied package is refused with. It does not
// say which registry or tenant reserved the name.
var aptDeniedMessage = reservedMessage("this package, or a name it provides,")

// aptMirrorArtifact is the artifact a mirror fetches through: scoped to the
// registry for the cache key, stored under the registry's prefix and carrying
// the registry's own upstream credential.
func aptMirrorArtifact(reg registries.Registry, name, version, path string) registry.Artifact {
	return aptregistry.MirrorArtifact(reg, name, version, path)
}

// serveAptMirror serves rest, the path after the slug, from the mirror reg.
// The path is the one a client builds from its sources.list line, so every
// file name in a signed index (Filename: pool/...) already resolves under
// /apt/<slug>/ and nothing in the upstream's bytes is rewritten.
//
//   - Release, InRelease, Release.gpg and the other files of dists/ (and the
//     index files of a flat repository) are live-proxied: credentialed,
//     rate-limited, coalesced, relayed byte for byte, served stale when the
//     upstream is down;
//   - an index file named by its checksum (by-hash) is cached under the
//     registry's own prefix only after its bytes hash to that name;
//   - a package or source file is checked against the deny list, then cached
//     under the registry's own prefix.
func serveAptMirror(c *gin.Context, deps Deps, reg registries.Registry, rest string) {
	if strings.TrimSpace(reg.UpstreamURL) == "" {
		c.String(http.StatusBadGateway, "mirror has no upstream")
		return
	}
	// A flat repository is addressed with a leading "./".
	rest = path.Clean(rest)
	if !aptregistry.ValidPath(rest) {
		c.String(http.StatusBadRequest, "invalid apt path")
		return
	}
	adapter := aptregistry.NewForUpstream(reg.UpstreamURL, deps.UpstreamHTTPClient)
	bindAptVerification(deps, PrincipalFrom(c), reg, adapter)

	switch aptregistry.Classify(rest) {
	case aptregistry.KindMetadata:
		aptMirrorMetadata(c, deps, adapter, aptMirrorArtifact(reg, "", "", rest))
	case aptregistry.KindByHash:
		sum256, sum512, ok := aptregistry.VerifiableByHash(rest)
		if !ok {
			c.String(http.StatusNotFound, "unsupported by-hash path: only SHA256 and SHA512 are served")
			return
		}
		if aptRefuseHead(c) {
			return
		}
		art := aptMirrorArtifact(reg, "", "", rest)
		art.ExpectedSHA256, art.ExpectedSHA512 = sum256, sum512
		serveArtifactWithAdapter(c, deps, art, adapter, registries.RouteMetadata, http.StatusNotFound, http.StatusGone)
	case aptregistry.KindBinary:
		if aptRefuseHead(c) {
			return
		}
		serveAptMirrorBinary(c, deps, reg, adapter, rest)
	case aptregistry.KindSource:
		if aptRefuseHead(c) {
			return
		}
		serveAptMirrorSource(c, deps, reg, adapter, rest)
	default:
		c.String(http.StatusNotFound, "unknown apt route")
	}
}

// aptRefuseHead answers a HEAD for a file the mirror caches with a 405,
// because answering it would mean fetching the file into the cache. It
// reports whether it did. apt downloads with GET, and a mirror ignores Range
// for these files, which HTTP allows: the whole file is sent with a 200.
func aptRefuseHead(c *gin.Context) bool {
	if c.Request.Method != http.MethodHead {
		return false
	}
	c.Header("Allow", "GET")
	c.String(http.StatusMethodNotAllowed, "a mirror serves package and by-hash files to GET requests only")
	return true
}

// aptMirrorMetadata live-proxies a mutable file through the gateway:
// credentialed with the registry's own upstream credential, rate-limited
// against the upstream's own budget, coalesced, and served stale when the
// upstream fails or throttles. The bytes are relayed exactly as sent:
// InRelease and Release.gpg are signatures over the exact bytes, so a client
// verifies them itself.
func aptMirrorMetadata(c *gin.Context, deps Deps, adapter registry.Adapter, art registry.Artifact) {
	principal := PrincipalFrom(c)
	if !checkEcosystemEnabled(c, deps, principal, art) || !checkReputationGate(c, deps, principal, art) {
		return
	}
	res, err := deps.Gateway.FetchMetadataLiveThrottled(c.Request.Context(), principal, art, adapter)
	if err != nil {
		aptMetadataFailed(c, art, err)
		return
	}
	switch res.StatusCode {
	case http.StatusOK:
		aptNoteServed(art.RegistryID, art.Path)
		setStaleHeaders(c, res)
		ct := res.ContentType
		if ct == "" {
			ct = "application/octet-stream"
		}
		// An ETag of the bytes lets a client revalidate with If-None-Match and
		// a 304; Range and HEAD are answered from the fetched copy.
		c.Header("Cache-Control", "private, no-cache")
		sum := sha256.Sum256(res.Body)
		serveBuffered(c, ct, responseValidators{ETag: `"` + hex.EncodeToString(sum[:]) + `"`}, res.Body)
	case http.StatusNotFound, http.StatusGone:
		c.String(res.StatusCode, "not found")
	case http.StatusUnauthorized, http.StatusForbidden:
		// kurra's own credential was refused: relaying it would tell the
		// client its own token is bad.
		slog.ErrorContext(c.Request.Context(), "apt upstream refused the request",
			"path", art.Path, "tenant_id", principal.TenantID, "status", res.StatusCode)
		c.String(http.StatusBadGateway, "upstream refused the request")
	default:
		slog.WarnContext(c.Request.Context(), "apt upstream answered unexpectedly", "path", art.Path, "status", res.StatusCode)
		c.String(http.StatusBadGateway, "upstream unavailable")
	}
}

// aptMetadataFailed answers a metadata fetch that produced no response: a
// credential that cannot be resolved is a 502 before any request is made, an
// upstream that is throttling is its 429 or 503 with Retry-After, anything
// else a 502.
func aptMetadataFailed(c *gin.Context, art registry.Artifact, err error) {
	var backoff *cache.ErrUpstreamBackoff
	var upstream *registry.ErrUpstreamStatus
	switch {
	case errors.Is(err, cache.ErrCredentialUnavailable):
		logCredentialUnavailable(c, art, err)
		c.String(http.StatusBadGateway, "upstream credential unavailable")
	case errors.As(err, &backoff):
		writeUpstreamThrottled(c, backoff.StatusCode, backoff.RetryAfter)
	case errors.As(err, &upstream) && (upstream.StatusCode == http.StatusTooManyRequests || upstream.StatusCode == http.StatusServiceUnavailable):
		writeUpstreamThrottled(c, upstream.StatusCode, upstream.RetryAfter)
	default:
		slog.WarnContext(c.Request.Context(), "apt metadata fetch failed", "path", art.Path, "err", err)
		c.String(http.StatusBadGateway, "upstream unavailable")
	}
}

// aptDenyPredicate returns the tenant's name predicate, nil when no name is
// denied, and a function reporting the first lookup that failed while the
// predicate ran. A denier that can decide a whole list at once is asked once
// and cannot fail later; others are asked per distinct name.
func aptDenyPredicate(ctx context.Context, deps Deps, tenantID string, reg registries.Registry) (denied func(string) bool, failed func() error, err error) {
	if f, ok := deps.MirrorDenier.(mirrorDenyFilter); ok {
		denied, err = f.MirrorDenyFilter(ctx, tenantID, ecosystem.Apt, reg.Addressing)
		return denied, func() error { return nil }, err
	}
	seen := map[string]bool{}
	var firstErr error
	return func(name string) bool {
			if d, ok := seen[name]; ok {
				return d
			}
			den, err := deps.MirrorDenier.MirrorDenied(ctx, tenantID, ecosystem.Apt, name, reg.Addressing)
			if err != nil && firstErr == nil {
				firstErr = err
			}
			seen[name] = den.Denied
			return den.Denied
		},
		func() error { return firstErr }, nil
}

// checkAptFilenameDenied refuses a file whose name carries a denied package
// name, before any cache or upstream access, and reports whether the request
// may continue. A failed lookup refuses too (502).
func checkAptFilenameDenied(c *gin.Context, deps Deps, principal auth.Principal, reg registries.Registry, name string) bool {
	if deps.MirrorDenier == nil || name == "" {
		return true
	}
	den, err := deps.MirrorDenier.MirrorDenied(c.Request.Context(), principal.TenantID, ecosystem.Apt, name, reg.Addressing)
	if err != nil {
		slog.WarnContext(c.Request.Context(), "apt mirror deny lookup failed", "name", name, "err", err)
		c.String(http.StatusBadGateway, "could not check whether this package name is reserved")
		return false
	}
	if den.Denied {
		writeRefusal(c, registry.Artifact{Ecosystem: string(ecosystem.Apt)}, den.Status, aptDeniedMessage)
		return false
	}
	return true
}

// serveAptMirrorSource serves a source file after checking the source package
// name its file name carries against the deny list.
func serveAptMirrorSource(c *gin.Context, deps Deps, reg registries.Registry, adapter *aptregistry.Adapter, rest string) {
	principal := PrincipalFrom(c)
	if !checkAptFilenameDenied(c, deps, principal, reg, aptregistry.SourceName(rest)) {
		return
	}
	// Source files stream: only pool .deb files redirect.
	serveArtifactWithAdapter(c, deps, aptMirrorArtifact(reg, aptregistry.SourceName(rest), "", rest), adapter, registries.RouteMetadata, http.StatusNotFound, http.StatusGone)
}

// serveAptMirrorBinary serves a .deb after checking it against the deny list.
//
// The name in the file name is checked first, with no cache or upstream
// access. A file name proves little, though: a package can be filed under any
// name, and dpkg goes by the package's own control data. So when any name is
// denied the package's control file is read too, and the package is refused
// when its Package or any name it Provides is denied. A package that is
// already cached is read from the cache; one that is not is peeked at on the
// upstream (the first few kilobytes) and only fetched into the cache when it is
// allowed, so a denied package is never stored. With nothing denied there is
// no extra read at all.
//
// The repository's indexes are signed upstream bytes kurra cannot edit, so a
// denied package stays listed in them: a client that has the listing gets the
// refusal when it downloads the file, and apt aborts the install. A client-side
// pin that keeps apt from asking this repository for the name is the defence
// that prevents it.
func serveAptMirrorBinary(c *gin.Context, deps Deps, reg registries.Registry, adapter *aptregistry.Adapter, rest string) {
	principal := PrincipalFrom(c)
	name, version, _ := aptregistry.PackageFilename(rest)
	if !checkAptFilenameDenied(c, deps, principal, reg, name) {
		return
	}
	art := aptMirrorArtifact(reg, name, version, rest)
	if deps.MirrorDenier == nil {
		serveArtifactWithAdapter(c, deps, art, adapter, registries.RouteArtifact, http.StatusNotFound, http.StatusGone)
		return
	}
	ctx := c.Request.Context()
	denied, failed, err := aptDenyPredicate(ctx, deps, principal.TenantID, reg)
	if err != nil {
		slog.WarnContext(ctx, "apt mirror deny list unavailable", "registry_id", reg.ID, "err", err)
		c.String(http.StatusBadGateway, "could not check whether this package is reserved")
		return
	}
	if denied == nil {
		serveArtifactWithAdapter(c, deps, art, adapter, registries.RouteArtifact, http.StatusNotFound, http.StatusGone)
		return
	}
	if !checkEcosystemEnabled(c, deps, principal, art) || !checkReputationGate(c, deps, principal, art) {
		return
	}

	store, err := deps.Gateway.TenantStorage(ctx, principal.TenantID)
	if err != nil {
		handleFetchError(c, deps, art, err)
		return
	}
	cached, err := store.Exists(ctx, art.StorageKey)
	if err != nil {
		handleFetchError(c, deps, art, err)
		return
	}

	if !cached {
		control, err := aptPeekControl(ctx, deps, principal, art, adapter)
		if err != nil {
			aptControlFailed(c, deps, art, err)
			return
		}
		if !aptControlAllowed(c, control, denied, failed) {
			return
		}
	}

	// The fetch is its own upstream read, so what it returns is checked again:
	// an upstream must not answer the peek with one package and the fetch
	// with another. With a deny list the package always streams.
	d, err := deps.Gateway.Deliver(ctx, principal, art, adapter, cache.DeliverOptions{})
	noteOpenFailure(c, err, artifactStream(art, false))
	if !handleFetchError(c, deps, art, err, http.StatusNotFound, http.StatusGone) {
		return
	}
	rc := d.Body
	defer func() { _ = rc.Close() }()
	var head bytes.Buffer
	control, err := debfile.ReadControlFile(io.TeeReader(rc, &head))
	if err != nil {
		aptControlFailed(c, deps, art, err)
		return
	}
	if !aptControlAllowed(c, control, denied, failed) {
		if !cached {
			_ = rc.Close()
			if err := deps.Gateway.DeleteDirect(ctx, principal, art); err != nil {
				slog.WarnContext(ctx, "apt mirror: removing a refused package from the cache failed", "path", art.Path, "err", err)
			}
		}
		return
	}
	streamFetched(c, deps, principal, art, io.MultiReader(&head, rc), d)
}

// aptPeekControl reads the control file of the package on the upstream,
// spending the same upstream budget and credential as a fetch would.
func aptPeekControl(ctx context.Context, deps Deps, principal auth.Principal, art registry.Artifact, adapter *aptregistry.Adapter) ([]byte, error) {
	call := cache.UpstreamCall{Principal: principal, Artifact: art, Adapter: adapter, Throttled: true}
	return cache.CallUpstream(ctx, deps.Gateway, call, func(ctx context.Context, cred *registry.Credential) ([]byte, error) {
		return adapter.PeekControl(ctx, art, cred)
	})
}

// aptControlFailed answers a package whose control file could not be read:
// refused, since it could be one the deny list covers.
func aptControlFailed(c *gin.Context, deps Deps, art registry.Artifact, err error) {
	if errors.Is(err, debfile.ErrInvalid) {
		slog.WarnContext(c.Request.Context(), "apt package unreadable while names are denied", "path", art.Path, "err", err)
		c.String(http.StatusBadGateway, "could not read the package to check whether it is reserved")
		return
	}
	handleFetchError(c, deps, art, err, http.StatusNotFound, http.StatusGone)
}

// aptControlAllowed checks the names in a control file against the deny
// predicate and answers the 403 or 502 itself, reporting whether the package
// may be served.
func aptControlAllowed(c *gin.Context, control []byte, denied func(string) bool, failed func() error) bool {
	names, err := debfile.ControlNames(control)
	if err != nil {
		slog.WarnContext(c.Request.Context(), "apt package control file has no name", "err", err)
		c.String(http.StatusBadGateway, "could not read the package to check whether it is reserved")
		return false
	}
	for _, n := range names {
		if denied(n) {
			writeRefusal(c, registry.Artifact{Ecosystem: string(ecosystem.Apt)}, http.StatusForbidden, aptDeniedMessage)
			return false
		}
	}
	if err := failed(); err != nil {
		slog.WarnContext(c.Request.Context(), "apt mirror deny lookup failed", "err", err)
		c.String(http.StatusBadGateway, "could not check whether this package is reserved")
		return false
	}
	return true
}
