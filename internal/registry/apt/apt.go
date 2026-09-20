// Package apt is a registry.Adapter for the Debian repository format
// (https://wiki.debian.org/DebianRepository/Format) — Debian, Ubuntu,
// PPAs, and vendor repos (download.docker.com, ...) all speak the same
// protocol, just from different hosts. Unlike npm/PyPI/Maven/NuGet/
// Cargo/Go modules, apt has no single canonical public upstream, so
// (like internal/registry/oci) each Adapter is bound to one tenant-
// configured host rather than a fixed package-level default — see
// internal/aptupstream and the apt ecosystem design.
//
// Two path shapes, dispatched by internal/api/apt.go based on route, not
// by anything this package inspects itself:
//   - dists/{suite}/{InRelease,Release,Release.gpg} and the logical
//     dists/{suite}/{component}/binary-{arch}/Packages[.gz|.xz] — live,
//     mutable metadata (FetchMetadata/FetchMetadataLive, same
//     never-durably-cached posture as Maven's maven-metadata.xml).
//     Release/InRelease/Release.gpg carry the GPG trust root a real apt
//     client verifies Packages against; this adapter (and everything
//     above it) passes their bytes through unmodified — kurra is not a
//     party to that trust chain and must never try to be.
//   - dists/.../by-hash/SHA256/{hash} and pool/{component}/{a}/{pkg}/
//     {pkg}_{version}_{arch}.deb — content-addressed, immutable once
//     published (Fetch/FetchWithCredential, cached through
//     cache.Gateway same as any other ecosystem's versioned artifact).
package apt

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"

	"github.com/kurra-dev/kurra/internal/registry"
)

// Adapter fetches from one tenant-configured apt repository.
type Adapter struct {
	// Upstream is the repository's base URL, e.g.
	// "https://deb.debian.org/debian" — dists/ and pool/ paths are
	// resolved relative to this, same as internal/registry/maven's
	// Upstream field, but tenant-configured rather than fixed.
	Upstream string
	Client   *http.Client
}

// New returns an Adapter bound to one tenant's configured apt upstream.
func New(upstreamBase string) *Adapter {
	return &Adapter{Upstream: upstreamBase, Client: http.DefaultClient}
}

// Name implements registry.Adapter. Shared across every tenant's
// independently configured apt upstream — same posture as
// internal/registry/oci's Name(), which is why UpstreamHost below exists.
func (a *Adapter) Name() string { return "apt" }

// UpstreamHost implements cache.upstreamHoster: distinct tenants'
// (and one tenant's distinct) apt upstreams all share Name() ("apt"), so
// the cache gateway keys upstream rate limiting off the real resolved
// host instead — see internal/registry/oci's identical UpstreamHost and
// the architecture doc's rate-limiting design decision.
func (a *Adapter) UpstreamHost() string {
	u, err := url.Parse(a.Upstream)
	if err != nil || u.Host == "" {
		return a.Upstream
	}
	return u.Host
}

// Fetch implements registry.Adapter. art.Path is the full repo-relative
// path (a pool/... filename or a dists/.../by-hash/SHA256/<hash> path) —
// the caller has already done the route parsing, so this is a plain GET,
// same shape as internal/registry/maven's Fetch.
func (a *Adapter) Fetch(ctx context.Context, art registry.Artifact) (io.ReadCloser, error) {
	return a.fetch(ctx, art, nil)
}

// FetchWithCredential implements registry.CredentialedAdapter, attaching
// a tenant-supplied credential instead of fetching anonymously — a
// public Debian/Ubuntu mirror needs none; a private vendor repo might.
func (a *Adapter) FetchWithCredential(ctx context.Context, art registry.Artifact, cred registry.Credential) (io.ReadCloser, error) {
	return a.fetch(ctx, art, &cred)
}

// FetchMetadata implements registry.MetadataAdapter, live-proxying
// Release/InRelease/Release.gpg and the logical Packages[.gz|.xz] path —
// art.Path is whichever of those internal/api/apt.go's route parsing
// resolved, same single-shape-keyed-by-Path convention as Maven's
// FetchMetadata.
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

func (a *Adapter) fetch(ctx context.Context, art registry.Artifact, cred *registry.Credential) (io.ReadCloser, error) {
	reqURL := fmt.Sprintf("%s/%s", a.Upstream, art.Path)

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, reqURL, nil)
	if err != nil {
		return nil, err
	}
	if cred != nil {
		registry.ApplyCredential(req, *cred)
	}

	resp, err := a.Client.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		_ = resp.Body.Close()
		return nil, fmt.Errorf("apt: upstream fetch %s: status %d", reqURL, resp.StatusCode)
	}
	return resp.Body, nil
}

var (
	_ registry.Adapter             = (*Adapter)(nil)
	_ registry.CredentialedAdapter = (*Adapter)(nil)
	_ registry.MetadataAdapter     = (*Adapter)(nil)
)
