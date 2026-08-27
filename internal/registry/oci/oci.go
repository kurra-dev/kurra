// Package oci is a registry.Adapter for the OCI Distribution Spec
// (https://github.com/opencontainers/distribution-spec), shared by the
// "docker" and "helm" ecosystems since a Helm OCI repo and a container
// registry speak the exact same pull API — only the client differs. See
// the product scope doc's ecosystem-grouping table.
//
// Unlike npm/PyPI/NuGet there is no single upstream host: callers embed
// the target registry (e.g. "registry-1.docker.io", "ghcr.io") into
// Artifact.Name themselves, using JoinName. internal/api's oci.go is the
// one that parses a registry host out of the request path and builds
// Artifact values this adapter understands.
package oci

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/therealgambo/cachegate/internal/registry"
)

// Adapter fetches blobs and digest-addressed manifests from an OCI
// distribution-spec registry named per-request via Artifact.Name (see
// JoinName). One Adapter value is registered per ecosystem name ("docker",
// "helm") since Manager keys adapters by Name(); both behave identically —
// the OCI wire protocol doesn't distinguish container images from Helm
// charts, only the client requesting them does.
type Adapter struct {
	// ecosystem is the value Name() returns — "docker" or "helm".
	ecosystem string
	// Scheme defaults to "https"; override to "http" only for tests
	// against an httptest.Server standing in for a registry.
	Scheme string
	Client *http.Client
}

// NewDocker returns an Adapter registered as the "docker" ecosystem.
func NewDocker() *Adapter { return &Adapter{ecosystem: "docker", Client: http.DefaultClient} }

// NewHelm returns an Adapter registered as the "helm" ecosystem, for
// Helm's OCI-based chart repositories.
func NewHelm() *Adapter { return &Adapter{ecosystem: "helm", Client: http.DefaultClient} }

// JoinName builds the Artifact.Name convention this adapter expects:
// the target registry host followed by the repository path, e.g.
// JoinName("ghcr.io", "homebrew/core/curl") -> "ghcr.io/homebrew/core/curl".
func JoinName(registryHost, repo string) string {
	return registryHost + "/" + repo
}

// SplitName reverses JoinName. ok is false if name has no "/", i.e. it
// wasn't built by JoinName.
func SplitName(name string) (registryHost, repo string, ok bool) {
	return strings.Cut(name, "/")
}

// Name implements registry.Adapter.
func (a *Adapter) Name() string { return a.ecosystem }

// Fetch implements registry.Adapter. art.Path is the distribution-spec
// suffix after the repo name, e.g. "blobs/sha256:<hex>" or
// "manifests/sha256:<hex>" — see internal/api/oci.go for how it's built.
// Fetch is always anonymous: it does not attempt the WWW-Authenticate
// challenge-response flow real private (or Docker Hub-hosted) registries
// require, so upstream fetches against those will 401. See
// internal/api/oci.go's withOCIAuth doc comment and tests/docker/README.md.
func (a *Adapter) Fetch(ctx context.Context, art registry.Artifact) (io.ReadCloser, error) {
	registryHost, repo, ok := SplitName(art.Name)
	if !ok {
		return nil, fmt.Errorf("oci: artifact name %q missing a registry host (want JoinName output)", art.Name)
	}

	scheme := a.Scheme
	if scheme == "" {
		scheme = "https"
	}
	url := fmt.Sprintf("%s://%s/v2/%s/%s", scheme, registryHost, repo, art.Path)

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	if strings.HasPrefix(art.Path, "manifests/") {
		req.Header.Set("Accept", acceptManifests)
	}

	client := a.Client
	if client == nil {
		client = http.DefaultClient
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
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

var _ registry.Adapter = (*Adapter)(nil)
