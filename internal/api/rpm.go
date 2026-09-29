package api

import (
	"errors"
	"log/slog"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/registry"
	rpmregistry "github.com/kurra-dev/kurra/internal/registry/rpm"
	"github.com/kurra-dev/kurra/internal/rpmupstream"
)

// withRPMAuth requires a token as the HTTP Basic password — the
// baseurl=https://user:pass@host/... convention a real dnf/yum client
// sends for a private repository (the same embedded-userinfo convention
// apt's own sources.list uses). Unverified against a real `dnf update`
// in this environment — see tests/rpm/README.md's caveat, same posture
// as apt.go's/maven.go's own.
func withRPMAuth(tokens auth.TokenStore, resolver *PermissionResolver) gin.HandlerFunc {
	return withToken(tokens, resolver, basicPasswordToken)
}

// rpmIsRepomd reports whether a repodata/-relative path is repomd.xml or
// its detached GPG signature repomd.xml.asc — the small, mutable index
// a real dnf/yum client verifies everything else against, unlike every
// other file under repodata/ (createrepo's checksum-named
// primary.xml.gz/filelists.xml.gz/other.xml.gz), which are
// content-addressed and immutable. See rpmHandler's doc.
func rpmIsRepomd(path string) bool {
	return path == "repodata/repomd.xml" || path == "repodata/repomd.xml.asc"
}

// rpmParsePackageFilename splits a package filename
// (name-version-release.arch.rpm) into Name/Version for
// registry.Artifact. Unlike apt's pkg_version_arch.deb (where Debian
// policy forbids "_" in the name or version, making an underscore split
// unambiguous — see aptParsePoolFilename's doc), RPM's separator is "-"
// throughout, and Name may itself contain "-". RPM packaging policy
// forbids "-" in Version and Release instead (Name is the only field
// allowed to have it), so splitting from the right on "-" twice — once
// for Release, once for Version — unambiguously recovers Name, the same
// "policy makes an otherwise ambiguous separator unambiguous" trick, just
// anchored from the opposite end. ok is false for anything that isn't a
// plain .rpm with at least name-version-release (a v1 gap — see
// the RPM ecosystem design's "documented, deliberate gaps": source
// packages aren't given a parsed Name/Version in v1), in which case the
// caller still proxies the file, just without one.
func rpmParsePackageFilename(path string) (name, version string, ok bool) {
	filename := path
	if i := strings.LastIndex(path, "/"); i >= 0 {
		filename = path[i+1:]
	}
	if !strings.HasSuffix(filename, ".rpm") {
		return "", "", false
	}

	// Strip the arch segment (the last "."-separated component, e.g.
	// "x86_64", "noarch", "src").
	nvr := strings.TrimSuffix(filename, ".rpm")
	dot := strings.LastIndex(nvr, ".")
	if dot <= 0 {
		return "", "", false
	}
	nvr = nvr[:dot]

	dash := strings.LastIndex(nvr, "-")
	if dash <= 0 {
		return "", "", false
	}
	release := nvr[dash+1:]
	nvr = nvr[:dash]

	dash = strings.LastIndex(nvr, "-")
	if dash <= 0 {
		return "", "", false
	}
	nvrName, ver := nvr[:dash], nvr[dash+1:]
	if nvrName == "" || ver == "" || release == "" {
		return "", "", false
	}
	return nvrName, ver + "-" + release, true
}

// rpmHandler serves a tenant-configured yum/dnf repository: the first
// path segment is the upstream's slug (see internal/rpmupstream), the
// rest is the repository-relative path a real client's baseurl produces
// verbatim. repodata/repomd.xml[.asc] resolves to live-proxied metadata;
// every other repodata/ file, and every package file outside repodata/,
// is cache-through, immutable once published. A resolved upstream with
// Kind=="published" (see rpmupstream.Upstream.Kind's doc) skips all of
// that and dispatches unconditionally to Deps.RPMPublish.ServePath
// instead — there's no mirror to proxy for that row at all. See
// the RPM ecosystem design.
//
// @Summary		yum/dnf repository protocol
// @Description	path is "{upstream_slug}/{rest}", where rest is an ordinary
// @Description	repository-relative path: repodata/repomd.xml[.asc] is live-proxied,
// @Description	mutable, and never cached; every other repodata/ file and every package
// @Description	file is cache-through, immutable once published.
// @Tags			rpm
// @Security		BasicAuth
// @Param			path	path	string	true	"{upstream_slug}/{repository-relative path}"
// @Success		200	{object}	object	"repomd.xml bytes, or the requested repodata/package file"
// @Failure		400	{string}	string	"invalid rpm path"
// @Failure		404	{string}	string	"unknown rpm upstream, or unrecognized route"
// @Failure		502	{string}	string	"upstream unavailable"
// @Router			/rpm/{path} [get]
func rpmHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		raw := strings.Trim(c.Param("path"), "/")
		if raw == "" || strings.Contains(raw, "..") {
			c.String(http.StatusBadRequest, "invalid rpm path")
			return
		}
		slug, rest, ok := strings.Cut(raw, "/")
		if !ok || slug == "" || rest == "" {
			c.String(http.StatusBadRequest, "invalid rpm path")
			return
		}

		principal := PrincipalFrom(c)
		up, err := deps.RPMUpstreams.GetUpstreamBySlug(c.Request.Context(), principal.TenantID, slug)
		if errors.Is(err, rpmupstream.ErrNotFound) {
			c.String(http.StatusNotFound, "unknown rpm upstream")
			return
		}
		if err != nil {
			WriteInternalError(c, err, "rpm upstream lookup")
			return
		}

		if up.Kind == rpmupstream.KindPublished {
			if deps.RPMPublish == nil || !deps.RPMPublish.ServePath(c, principal, up.ID, slug, rest) {
				c.String(http.StatusNotFound, "unknown rpm route")
			}
			return
		}

		adapter := rpmregistry.New(up.UpstreamBase)
		// Built per request, unlike every centrally-registered ecosystem
		// (cmd/kurra sets Client on those directly) — see apt.go's
		// aptHandler's identical comment and
		// the 2026-09-22 performance audit Finding 2.
		if deps.UpstreamHTTPClient != nil {
			adapter.Client = deps.UpstreamHTTPClient
		}

		switch {
		case rpmIsRepomd(rest):
			rpmProxyMetadata(c, deps, adapter, registry.Artifact{Ecosystem: "rpm", UpstreamID: up.ID, Path: rest})
		case rest == "repodata" || strings.HasPrefix(rest, "repodata/"):
			serveArtifactWithAdapter(c, deps, registry.Artifact{Ecosystem: "rpm", UpstreamID: up.ID, Path: rest}, adapter)
		default:
			name, version, _ := rpmParsePackageFilename(rest)
			serveArtifactWithAdapter(c, deps, registry.Artifact{
				Ecosystem:  "rpm",
				UpstreamID: up.ID,
				Name:       name,
				Version:    version,
				Path:       rest,
			}, adapter)
		}
	}
}

// rpmProxyMetadata live-proxies repodata/repomd.xml[.asc] through
// cache.Gateway.FetchMetadataLive — credentialed, rate-limited against
// the same per-upstream budget as a package download, coalesced — with
// no caching, same never-durably-cached posture as apt's Release/
// InRelease (see aptProxyMetadata). This is the one path in this handler
// carrying a real trust root a client verifies (repomd.xml's GPG
// signature, and every other repodata/ file against the checksums it
// names): kurra passes these bytes through exactly as upstream sent them
// and is not a party to that verification — see
// the RPM ecosystem design.
func rpmProxyMetadata(c *gin.Context, deps Deps, adapter registry.Adapter, art registry.Artifact) {
	principal := PrincipalFrom(c)
	if !checkReputationGate(c, deps, principal, art) {
		return
	}

	statusCode, body, contentType, err := deps.Gateway.FetchMetadataLive(c.Request.Context(), principal, art, adapter)
	if err != nil {
		slog.WarnContext(c.Request.Context(), "rpm metadata fetch failed", "path", art.Path, "err", err)
		c.String(http.StatusBadGateway, "upstream unavailable")
		return
	}

	c.Data(statusCode, contentType, body)
}
