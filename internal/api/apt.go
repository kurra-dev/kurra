package api

import (
	"errors"
	"log/slog"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/aptupstream"
	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/registry"
	aptregistry "github.com/kurra-dev/kurra/internal/registry/apt"
)

// withAptAuth requires a token as the HTTP Basic password — the
// auth.conf(.d)/embedded user:pass@host convention a real apt client
// sends for a private repository (see
// https://manpages.debian.org/bookworm/apt/apt_auth.conf.5.en.html).
// Unverified against a real `apt-get update` in this environment — see
// tests/apt/README.md's caveat, same posture as maven.go's own.
func withAptAuth(tokens auth.TokenStore, resolver *PermissionResolver) gin.HandlerFunc {
	return withToken(tokens, resolver, basicPasswordToken)
}

// aptIsByHash reports whether path (a dists/-relative apt path) is a
// by-hash index file — dists/{suite}/{component}/binary-{arch}/by-hash/
// {algo}/{hash} — content-addressed and immutable, unlike every other
// path under dists/ (Release/InRelease/Release.gpg, and the logical
// Packages[.gz|.xz] the by-hash path is a content-addressed twin of),
// which are live, mutable metadata. See the apt ecosystem design's
// "by-hash is a third category" section.
func aptIsByHash(path string) bool {
	return strings.Contains(path, "/by-hash/")
}

// aptParsePoolFilename splits a pool/-relative path's filename
// (pkg_version_arch.deb — Debian policy forbids "_" in the package name
// or version, so splitting on it is unambiguous) into Name/Version for
// registry.Artifact, same "encode version in the filename" convention
// npm/PyPI's own adapters already parse — see registry.Artifact.Version's
// doc. ok is false for anything that isn't a plain .deb (a v1 gap — see
// the apt ecosystem design's "documented, deliberate gaps": source
// packages aren't served in v1), in which case the caller still proxies
// the file, just without a parsed Name/Version.
func aptParsePoolFilename(path string) (name, version string, ok bool) {
	filename := path
	if i := strings.LastIndex(path, "/"); i >= 0 {
		filename = path[i+1:]
	}
	if !strings.HasSuffix(filename, ".deb") {
		return "", "", false
	}
	parts := strings.SplitN(strings.TrimSuffix(filename, ".deb"), "_", 3)
	if len(parts) != 3 || parts[0] == "" || parts[1] == "" {
		return "", "", false
	}
	return parts[0], parts[1], true
}

// aptHandler serves a tenant-configured apt repository: the first path
// segment is the upstream's slug (see internal/aptupstream), the rest is
// the apt repository-relative path a real client's sources.list entry
// (deb https://.../apt/{slug} {suite} {component}) produces verbatim.
// dists/... resolves to either live-proxied metadata (Release/InRelease/
// Release.gpg, the logical Packages[.gz|.xz]) or a cached by-hash index
// file; pool/... is always cached, immutable once published. See
// the apt ecosystem design.
//
// @Summary		apt repository protocol
// @Description	path is "{upstream_slug}/{rest}", where rest is an ordinary apt
// @Description	repository-relative path (dists/... or pool/...): see
// @Description	https://wiki.debian.org/DebianRepository/Format. Release/InRelease/
// @Description	Release.gpg and the logical Packages[.gz|.xz] path are live-proxied,
// @Description	mutable, and never cached; pool/ files and by-hash/ index files are
// @Description	cache-through, immutable once published.
// @Tags			apt
// @Security		BasicAuth
// @Param			path	path	string	true	"{upstream_slug}/{apt repository-relative path}"
// @Success		200	{object}	object	"Release/Packages bytes, or the requested .deb"
// @Failure		400	{string}	string	"invalid apt path"
// @Failure		404	{string}	string	"unknown apt upstream, or unrecognized route"
// @Failure		502	{string}	string	"upstream unavailable"
// @Router			/apt/{path} [get]
func aptHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		raw := strings.Trim(c.Param("path"), "/")
		if raw == "" || strings.Contains(raw, "..") {
			c.String(http.StatusBadRequest, "invalid apt path")
			return
		}
		slug, rest, ok := strings.Cut(raw, "/")
		if !ok || slug == "" || rest == "" {
			c.String(http.StatusBadRequest, "invalid apt path")
			return
		}

		principal := PrincipalFrom(c)
		up, err := deps.AptUpstreams.GetUpstreamBySlug(c.Request.Context(), principal.TenantID, slug)
		if errors.Is(err, aptupstream.ErrNotFound) {
			c.String(http.StatusNotFound, "unknown apt upstream")
			return
		}
		if err != nil {
			WriteInternalError(c, err, "apt upstream lookup")
			return
		}
		adapter := aptregistry.New(up.UpstreamBase)
		// Built per request, unlike every centrally-registered ecosystem
		// (cmd/kurra sets Client on those directly) — see
		// the 2026-09-22 performance audit Finding 2.
		if deps.UpstreamHTTPClient != nil {
			adapter.Client = deps.UpstreamHTTPClient
		}

		switch {
		case rest == "dists" || strings.HasPrefix(rest, "dists/"):
			art := registry.Artifact{Ecosystem: "apt", UpstreamID: up.ID, Path: rest}
			if aptIsByHash(rest) {
				serveArtifactWithAdapter(c, deps, art, adapter)
				return
			}
			aptProxyMetadata(c, deps, adapter, art)
		case rest == "pool" || strings.HasPrefix(rest, "pool/"):
			name, version, _ := aptParsePoolFilename(rest)
			serveArtifactWithAdapter(c, deps, registry.Artifact{
				Ecosystem:  "apt",
				UpstreamID: up.ID,
				Name:       name,
				Version:    version,
				Path:       rest,
			}, adapter)
		default:
			c.String(http.StatusNotFound, "unknown apt route")
		}
	}
}

// aptProxyMetadata live-proxies Release/InRelease/Release.gpg and the
// logical Packages[.gz|.xz] path through cache.Gateway.FetchMetadataLive
// — credentialed, rate-limited against the same per-upstream budget as a
// pool download, coalesced — with no caching, same never-durably-cached
// posture as Maven's maven-metadata.xml (see mavenProxyMetadata). This is
// the one path in this handler carrying a real trust root a client
// verifies (Release/InRelease's GPG signature, and Packages against it):
// kurra passes these bytes through exactly as upstream sent them and is
// not a party to that verification — see
// the apt ecosystem design.
func aptProxyMetadata(c *gin.Context, deps Deps, adapter registry.Adapter, art registry.Artifact) {
	principal := PrincipalFrom(c)
	if !checkReputationGate(c, deps, principal, art) {
		return
	}

	res, err := deps.Gateway.FetchMetadataLiveStale(c.Request.Context(), principal, art, adapter)
	if err != nil {
		slog.WarnContext(c.Request.Context(), "apt metadata fetch failed", "path", art.Path, "err", err)
		c.String(http.StatusBadGateway, "upstream unavailable")
		return
	}

	setStaleHeaders(c, res)
	c.Data(res.StatusCode, res.ContentType, res.Body)
}
