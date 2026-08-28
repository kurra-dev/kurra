// Package oci is a registry.Adapter for the OCI Distribution Spec
// (https://github.com/opencontainers/distribution-spec), used for both
// Docker/container-image and Helm OCI-chart mirrors — a Helm OCI repo and
// a container registry speak the exact same pull API, only the client
// differs. See the product scope doc's ecosystem-grouping table.
//
// Unlike npm/PyPI/NuGet's one fixed public upstream, OCI has no single
// canonical registry — Docker Hub, ghcr.io, a private ECR, etc. are all
// equally valid. cachegate doesn't proxy an arbitrary, client-chosen
// upstream, though: each Adapter has one fixed Upstream, configured by an
// operator as a named mirror (config.OCIMirror) with its own dedicated
// listening port — see internal/api/oci.go and cmd/cachegate/main.go. The
// configured set of mirrors is the allowlist of hosts cachegate will ever
// fetch from; earlier versions took the registry host from the request
// path itself, which let any holder of a valid token make the server fetch
// an arbitrary URL (an SSRF primitive) — see the architecture doc.
package oci

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/therealgambo/cachegate/internal/registry"
)

// Adapter fetches blobs and digest-addressed manifests from one fixed OCI
// distribution-spec registry.
type Adapter struct {
	// ecosystem is the value Name() returns — an operator-chosen mirror
	// name (config.OCIMirror.Name), not necessarily "docker" or "helm".
	ecosystem string
	// Upstream is the registry host, e.g. "registry-1.docker.io" (Docker
	// Hub's actual API host — not "docker.io") or "ghcr.io".
	Upstream string
	// Scheme defaults to "https"; override to "http" only for tests
	// against an httptest.Server standing in for a registry.
	Scheme string
	Client *http.Client
}

// New returns an Adapter for one configured mirror.
func New(ecosystem, upstream string) *Adapter {
	return &Adapter{ecosystem: ecosystem, Upstream: upstream, Client: http.DefaultClient}
}

// Name implements registry.Adapter.
func (a *Adapter) Name() string { return a.ecosystem }

// UpstreamHost implements cache.upstreamHoster: distinct tenants'
// upstreams share Name() ("docker"/"helm"), so the cache gateway keys
// upstream rate limiting off this instead — see internal/cache.
func (a *Adapter) UpstreamHost() string { return a.Upstream }

// Fetch implements registry.Adapter. art.Name is the repository path
// (e.g. "library/alpine"); art.Path is the distribution-spec suffix after
// it, e.g. "blobs/sha256:<hex>" or "manifests/sha256:<hex>" — see
// internal/api/oci.go for how both are built. Fetch is always anonymous:
// it does not attempt the WWW-Authenticate challenge-response flow real
// private (or Docker Hub-hosted) registries require, so upstream fetches
// against those will 401. See internal/api/oci.go's withOCIAuth doc
// comment and tests/docker/README.md.
func (a *Adapter) Fetch(ctx context.Context, art registry.Artifact) (io.ReadCloser, error) {
	return a.fetch(ctx, art, nil)
}

// FetchWithCredential implements registry.CredentialedAdapter. Real
// private registries (and Docker Hub) require the WWW-Authenticate
// challenge-response flow this adapter doesn't implement (see the package
// doc) — a statically-attached credential is a partial improvement over
// always-anonymous, not a substitute for that flow, so this still won't
// complete a real docker-login-gated pull end to end.
func (a *Adapter) FetchWithCredential(ctx context.Context, art registry.Artifact, cred registry.Credential) (io.ReadCloser, error) {
	return a.fetch(ctx, art, &cred)
}

func (a *Adapter) fetch(ctx context.Context, art registry.Artifact, cred *registry.Credential) (io.ReadCloser, error) {
	scheme := a.Scheme
	if scheme == "" {
		scheme = "https"
	}
	url := fmt.Sprintf("%s://%s/v2/%s/%s", scheme, a.Upstream, art.Name, art.Path)

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	if strings.HasPrefix(art.Path, "manifests/") {
		req.Header.Set("Accept", acceptManifests)
	}
	if cred != nil {
		registry.ApplyCredential(req, *cred)
	}

	client := a.Client
	if client == nil {
		client = http.DefaultClient
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	// Reported regardless of status — a 429's headers (Retry-After plus,
	// on Docker Hub, RateLimit-Remaining: 0) are exactly the signal
	// registry.QuotaObserver exists to capture. See internal/quota and
	// the Docker Hub rate-limit design's D6/D7.
	if observer, ok := registry.QuotaObserverFromContext(ctx); ok {
		observer.ObserveQuota(resp.Header)
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		return nil, fmt.Errorf("oci: upstream fetch %s: status %d", url, resp.StatusCode)
	}
	return resp.Body, nil
}

// acceptManifests lists both OCI and legacy Docker manifest media types,
// including the multi-arch index/list types, so single-arch and
// multi-arch repos both resolve.
const acceptManifests = "application/vnd.oci.image.manifest.v1+json, " +
	"application/vnd.oci.image.index.v1+json, " +
	"application/vnd.docker.distribution.manifest.v2+json, " +
	"application/vnd.docker.distribution.manifest.list.v2+json, */*"

var (
	_ registry.Adapter             = (*Adapter)(nil)
	_ registry.CredentialedAdapter = (*Adapter)(nil)
)
