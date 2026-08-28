package api

import (
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/therealgambo/cachegate/internal/auth"
	"github.com/therealgambo/cachegate/internal/registry"
)

// withOCIAuth requires a bearer token — the only scheme cachegate's own
// clients (whatever verifies against auth.TokenStore) are asked to send.
//
// This is NOT the OCI distribution-spec auth flow. Real docker/helm CLIs
// expect a 401 challenge (WWW-Authenticate: Bearer realm="...",
// service="...",scope="...") on an unauthenticated request, then fetch a
// short-lived token from realm and retry with it. Implementing that would
// mean cachegate running its own token-issuing endpoint, which is out of
// scope for this pass — see tests/docker/README.md and tests/helm/README.md
// for what this gap means in practice, and internal/registry/oci's Fetch
// doc comment for the upstream side of the same limitation.
func withOCIAuth(tokens auth.TokenStore, h http.HandlerFunc) http.HandlerFunc {
	return withToken(tokens, bearerToken, h)
}

// ociAcceptManifests mirrors internal/registry/oci's manifest Accept list,
// for the live-proxied (tag-addressed) manifest path this file owns.
const ociAcceptManifests = "application/vnd.oci.image.manifest.v1+json, " +
	"application/vnd.oci.image.index.v1+json, " +
	"application/vnd.docker.distribution.manifest.v2+json, " +
	"application/vnd.docker.distribution.manifest.list.v2+json, */*"

// NewOCIMirrorRouter builds the HTTP handler for one configured OCI
// mirror (config.OCIMirror), serving the distribution-spec API at its own
// root — "/v2/...", with no path prefix. This is not a stylistic choice:
// real docker/helm clients only ever address "<host>/v2/..." literally,
// with no concept of a path prefix before "/v2/", so a mirror's routes
// have to live at that mirror's own dedicated address (cmd/cachegate
// gives each configured mirror its own listening port) rather than
// sharing the main router the way every other ecosystem does. See
// the architecture doc's design decisions for what the previous
// path-prefixed design got wrong (both unreachable by real clients, and
// an SSRF hole — the registry host came from the request path itself).
//
// ecosystem is both the registry.Adapter name this mirror's cache-through
// fetches route to and the label usage is recorded under (an operator's
// own choice — see config.OCIMirror.Name). upstream is the fixed registry
// host live-proxied (tag-addressed manifest, tags/list) requests go to.
func NewOCIMirrorRouter(ecosystem, upstream string, deps Deps) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v2/{path...}", withOCIAuth(deps.Tokens, ociMirrorHandler(ecosystem, upstream, deps)))
	return mux
}

func ociMirrorHandler(ecosystem, upstream string, deps Deps) http.HandlerFunc {
	base := "https://" + upstream

	return func(w http.ResponseWriter, r *http.Request) {
		path := r.PathValue("path")

		parsed, ok := ociParsePath(path)
		if !ok {
			http.Error(w, "unrecognized OCI distribution path", http.StatusNotFound)
			return
		}

		switch parsed.kind {
		case ociKindProbe:
			// Live, uncached — just a reachability/version check.
			ociProxyGet(w, r, base, "", "")

		case ociKindTags:
			// Mutable — the tag set changes over time, so never cached.
			ociProxyGet(w, r, base, parsed.repo+"/tags/list", "")

		case ociKindManifests:
			if ociIsDigest(parsed.ref) {
				// Digest-addressed manifests are immutable by construction
				// (the digest is a hash of the content), so they're safe to
				// cache like any blob. Manifests reference their blobs by
				// bare digest, not by absolute URL, so nothing in the body
				// needs rewriting to route back through cachegate the way
				// npm's tarball URLs do.
				serveArtifact(w, r, deps, registry.Artifact{
					Ecosystem: ecosystem,
					Name:      parsed.repo,
					Path:      "manifests/" + parsed.ref,
				})
				return
			}
			// Tag-addressed manifests are mutable (a tag can be
			// repointed), so live-proxy uncached rather than cache.
			ociProxyGet(w, r, base, parsed.repo+"/manifests/"+parsed.ref, ociAcceptManifests)

		case ociKindBlobs:
			// Blobs are always digest-addressed and therefore immutable.
			serveArtifact(w, r, deps, registry.Artifact{
				Ecosystem: ecosystem,
				Name:      parsed.repo,
				Path:      "blobs/" + parsed.ref,
			})
		}
	}
}

// ociKind is which distribution-spec endpoint a parsed request path hit.
type ociKind int

const (
	ociKindProbe ociKind = iota
	ociKindManifests
	ociKindBlobs
	ociKindTags
)

// ociParsedPath is a request path split into its distribution-spec parts.
type ociParsedPath struct {
	kind ociKind
	repo string // may itself contain slashes
	ref  string // tag or digest; empty for probe/tags
}

// ociParsePath parses the portion of an OCI request path after "/v2/".
// path never has a leading slash (it comes from an {...} wildcard
// PathValue). Repo names can contain slashes, so this looks for the
// rightmost "/manifests/" or "/blobs/" separator rather than splitting on
// the first slash.
func ociParsePath(path string) (ociParsedPath, bool) {
	if path == "" {
		return ociParsedPath{kind: ociKindProbe}, true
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
func ociProxyGet(w http.ResponseWriter, r *http.Request, base, path, accept string) {
	url := fmt.Sprintf("%s/v2/%s", base, path)

	req, err := http.NewRequestWithContext(r.Context(), http.MethodGet, url, nil)
	if err != nil {
		http.Error(w, "bad upstream request", http.StatusInternalServerError)
		return
	}
	if accept != "" {
		req.Header.Set("Accept", accept)
	}

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		http.Error(w, "upstream unavailable", http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()

	// No body rewriting needed here — see the manifests case above.
	if ct := resp.Header.Get("Content-Type"); ct != "" {
		w.Header().Set("Content-Type", ct)
	}
	if digest := resp.Header.Get("Docker-Content-Digest"); digest != "" {
		w.Header().Set("Docker-Content-Digest", digest)
	}
	if wa := resp.Header.Get("WWW-Authenticate"); wa != "" {
		w.Header().Set("WWW-Authenticate", wa)
	}
	w.WriteHeader(resp.StatusCode)
	io.Copy(w, resp.Body)
}
