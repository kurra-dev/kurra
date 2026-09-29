// Package composer is a registry.Adapter for the Composer/Packagist
// repository protocol (https://getcomposer.org/doc/05-repositories.md#
// composer). Like internal/registry/apt (and unlike npm/PyPI/Maven/
// NuGet/Cargo/Go modules), Composer has no single canonical public
// upstream a tenant must use — a real repo can be Packagist itself, a
// private Packagist instance, or a Satis-generated static repo — so
// (like internal/registry/apt) each Adapter is bound to one
// tenant-configured host rather than a fixed package-level default. See
// internal/composerupstream.
//
// Two, structurally different, protocol shapes:
//   - packages.json (the repo root) and p2/{vendor}/{package}[~dev].json
//     (Packagist's "provider v2" per-package metadata) — small, mutable
//     documents, live-proxied via FetchMetadata/FetchMetadataLive, never
//     cached, same posture as apt's Release/InRelease.
//   - the actual dist archive a p2 document's dist.url points at. Unlike
//     every ecosystem above, that URL is frequently NOT on the same host
//     as the metadata at all — Packagist itself is mostly an index;
//     real package code for open-source projects typically lives on
//     GitHub/GitLab. internal/api/composer.go rewrites every dist.url to
//     kurra's own opaque-fetch route (registry.EncodeOpaqueUpstreamURL,
//     the same mechanism internal/registry/terraform uses for its own
//     opaque download_url/go-getter source), and Fetch below trusts the
//     already-decoded plain URL it's handed — never a's own Upstream
//     field, which only ever applies to the metadata fetch.
//
// Deliberately does NOT implement registry.CredentialedAdapter for Fetch
// (the dist download): the URL it requests can legitimately point at a
// third-party host unrelated to the tenant's configured Composer
// upstream, and attaching that upstream's credential to an unrelated
// host would hand it away — the exact same reasoning
// internal/registry/terraform's package doc gives for its own Fetch.
// FetchMetadata (the packages.json/p2 fetch, which IS against the
// tenant's own configured host) still accepts a credential directly, no
// CredentialedAdapter needed for that since it's parameterized already.
package composer

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"

	"github.com/kurra-dev/kurra/internal/registry"
)

// Adapter fetches from one tenant-configured Composer repository.
type Adapter struct {
	// Upstream is the repository's base URL, e.g.
	// "https://repo.packagist.org" — packages.json and p2/... are
	// resolved relative to this. Never consulted by Fetch (the dist
	// download) — see the package doc.
	Upstream string
	Client   *http.Client
}

// New returns an Adapter bound to one tenant's configured Composer
// upstream.
func New(upstreamBase string) *Adapter {
	return &Adapter{Upstream: upstreamBase, Client: http.DefaultClient}
}

// Name implements registry.Adapter. Shared across every tenant's
// independently configured Composer upstream — same posture as
// internal/registry/apt's Name(), which is why UpstreamHost below
// exists.
func (a *Adapter) Name() string { return "composer" }

// UpstreamHost implements cache.upstreamHoster: distinct tenants' (and
// one tenant's distinct) Composer upstreams all share Name()
// ("composer"), so the cache gateway keys upstream rate limiting off the
// real resolved host instead — see internal/registry/apt's identical
// UpstreamHost.
func (a *Adapter) UpstreamHost() string {
	u, err := url.Parse(a.Upstream)
	if err != nil || u.Host == "" {
		return a.Upstream
	}
	return u.Host
}

// Fetch implements registry.Adapter for a dist archive download.
// art.Path is expected to be the plain dist URL a p2 document named —
// internal/api/composer.go's dist-download handler has already called
// registry.DecodeOpaqueUpstreamURL once (authenticating the request off
// the signed token embedded in its own route) before constructing art,
// so Fetch trusts it directly rather than decoding again. Deliberately
// NOT the signed token itself: that embeds an expiry, which would make
// every independent request for the same dist URL mint a different Path
// — and therefore a different registry.Artifact.CacheKey() — defeating
// the whole point of caching it (same reasoning as
// internal/registry/terraform.Adapter.Fetch).
//
// a.Upstream is never consulted here — see the package doc.
func (a *Adapter) Fetch(ctx context.Context, art registry.Artifact) (io.ReadCloser, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, art.Path, nil)
	if err != nil {
		return nil, err
	}

	resp, err := a.Client.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		_ = resp.Body.Close()
		return nil, &registry.ErrUpstreamStatus{Artifact: art, StatusCode: resp.StatusCode}
	}
	return resp.Body, nil
}

// FetchMetadata implements registry.MetadataAdapter, live-proxying
// packages.json and p2/{vendor}/{package}[~dev].json — art.Path is
// whichever of those internal/api/composer.go's route parsing resolved,
// same single-shape-keyed-by-Path convention as apt's own FetchMetadata.
// Unlike Fetch above, this DOES resolve against a.Upstream and DOES
// accept a credential: it's a request against the tenant's own
// configured host, not an opaque third-party dist URL.
func (a *Adapter) FetchMetadata(ctx context.Context, art registry.Artifact, cred *registry.Credential, etag string) (registry.MetadataResult, error) {
	reqURL := fmt.Sprintf("%s/%s", a.Upstream, art.Path)

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, reqURL, nil)
	if err != nil {
		return registry.MetadataResult{}, err
	}
	if cred != nil {
		registry.ApplyCredential(req, *cred)
	}
	if etag != "" {
		req.Header.Set("If-None-Match", etag)
	}

	resp, err := a.Client.Do(req)
	if err != nil {
		return registry.MetadataResult{}, err
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode == http.StatusNotModified {
		return registry.MetadataResult{StatusCode: http.StatusNotModified, NotModified: true}, nil
	}

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return registry.MetadataResult{}, err
	}
	return registry.MetadataResult{StatusCode: resp.StatusCode, Body: body, ContentType: resp.Header.Get("Content-Type"), ETag: resp.Header.Get("ETag")}, nil
}

var (
	_ registry.Adapter         = (*Adapter)(nil)
	_ registry.MetadataAdapter = (*Adapter)(nil)
)
