// Package rpm is a registry.Adapter for the yum/dnf repository format
// (https://linux.die.net/man/8/createrepo — the "repodata" convention
// used by RPM-based distros). Like internal/registry/apt (and unlike
// npm/PyPI/Maven/NuGet/Cargo/Go modules), RPM/yum has no single
// canonical public upstream — EPEL, Fedora, CentOS/RHEL, and countless
// vendor repos all speak the same protocol from different hosts — so
// (like internal/registry/apt) each Adapter is bound to one
// tenant-configured host rather than a fixed package-level default. See
// internal/rpmupstream.
//
// Two path shapes, dispatched by internal/api/rpm.go based on route, not
// by anything this package inspects itself:
//   - repodata/repomd.xml (and repomd.xml.asc, its detached GPG
//     signature, when present) — the small, mutable index a real
//     dnf/yum client verifies everything else against
//     (FetchMetadata/FetchMetadataLive, same never-durably-cached
//     posture as apt's Release/InRelease). This adapter (and everything
//     above it) passes those bytes through unmodified — kurra is not a
//     party to that trust chain and must never try to be, same
//     reasoning as apt's own package doc.
//   - every other repodata/{checksum}-{primary,filelists,other}.xml.gz
//     file repomd.xml names by checksum (content-addressed, immutable
//     once published — createrepo's default unique_md_filenames
//     behavior, the same convention apt's by-hash/ files follow) and
//     every actual .rpm package file repomd.xml's primary.xml.gz in turn
//     names by a repo-defined relative path (Fetch/FetchWithCredential,
//     cached through cache.Gateway same as any other ecosystem's
//     versioned artifact).
package rpm

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"

	"github.com/kurra-dev/kurra/internal/registry"
)

// Adapter fetches from one tenant-configured yum/dnf repository.
type Adapter struct {
	// Upstream is the repository's base URL, e.g.
	// "https://download.fedoraproject.org/pub/epel/9/Everything/x86_64"
	// — repodata/ and package paths are resolved relative to this, same
	// as internal/registry/apt's Upstream field.
	Upstream string
	Client   *http.Client
}

// New returns an Adapter bound to one tenant's configured RPM upstream.
func New(upstreamBase string) *Adapter {
	return &Adapter{Upstream: upstreamBase, Client: http.DefaultClient}
}

// Name implements registry.Adapter. Shared across every tenant's
// independently configured RPM upstream — same posture as
// internal/registry/apt's Name(), which is why UpstreamHost below
// exists.
func (a *Adapter) Name() string { return "rpm" }

// UpstreamHost implements cache.upstreamHoster: distinct tenants' (and
// one tenant's distinct) RPM upstreams all share Name() ("rpm"), so the
// cache gateway keys upstream rate limiting off the real resolved host
// instead — see internal/registry/apt's identical UpstreamHost.
func (a *Adapter) UpstreamHost() string {
	u, err := url.Parse(a.Upstream)
	if err != nil || u.Host == "" {
		return a.Upstream
	}
	return u.Host
}

// Fetch implements registry.Adapter. art.Path is the full repo-relative
// path (a checksum-named repodata/ file or a package's relative path) —
// the caller has already done the route parsing, so this is a plain
// GET, same shape as internal/registry/apt's Fetch.
func (a *Adapter) Fetch(ctx context.Context, art registry.Artifact) (io.ReadCloser, error) {
	return a.fetch(ctx, art, nil)
}

// FetchWithCredential implements registry.CredentialedAdapter, attaching
// a tenant-supplied credential instead of fetching anonymously — a
// public EPEL/Fedora mirror needs none; a private vendor repo might.
func (a *Adapter) FetchWithCredential(ctx context.Context, art registry.Artifact, cred registry.Credential) (io.ReadCloser, error) {
	return a.fetch(ctx, art, &cred)
}

// FetchMetadata implements registry.MetadataAdapter, live-proxying
// repodata/repomd.xml and repodata/repomd.xml.asc — art.Path is
// whichever of those internal/api/rpm.go's route parsing resolved, same
// single-shape-keyed-by-Path convention as apt's own FetchMetadata.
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
		return nil, &registry.ErrUpstreamStatus{Artifact: art, StatusCode: resp.StatusCode}
	}
	return resp.Body, nil
}

var (
	_ registry.Adapter             = (*Adapter)(nil)
	_ registry.CredentialedAdapter = (*Adapter)(nil)
	_ registry.MetadataAdapter     = (*Adapter)(nil)
)
