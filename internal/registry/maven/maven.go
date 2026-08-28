// Package maven is a registry.Adapter for the Maven 2 repository layout
// (repo1.maven.org). Unlike npm/PyPI/NuGet there's no registry API to
// speak — the layout itself is the protocol, so Fetch just requests
// art.Path verbatim. maven-metadata.xml handling lives in internal/api's
// maven.go instead, since it's live-proxied rather than cached.
package maven

import (
	"context"
	"fmt"
	"io"
	"net/http"

	"github.com/therealgambo/cachegate/internal/registry"
)

const defaultUpstream = "https://repo1.maven.org/maven2"

// Adapter fetches artifact files from a Maven 2 layout repository.
type Adapter struct {
	Upstream string
	Client   *http.Client
}

// New returns an Adapter pointed at Maven Central.
func New() *Adapter {
	return &Adapter{Upstream: defaultUpstream, Client: http.DefaultClient}
}

// Name implements registry.Adapter.
func (a *Adapter) Name() string { return "maven" }

// Fetch implements registry.Adapter. art.Path is the full repo-relative
// path (groupPath/artifactId/version/filename) — the caller has already
// done the Maven-layout parsing, so this is a plain GET.
func (a *Adapter) Fetch(ctx context.Context, art registry.Artifact) (io.ReadCloser, error) {
	return a.fetch(ctx, art, nil)
}

// FetchWithCredential implements registry.CredentialedAdapter, attaching a
// tenant-supplied credential instead of fetching anonymously.
func (a *Adapter) FetchWithCredential(ctx context.Context, art registry.Artifact, cred registry.Credential) (io.ReadCloser, error) {
	return a.fetch(ctx, art, &cred)
}

func (a *Adapter) fetch(ctx context.Context, art registry.Artifact, cred *registry.Credential) (io.ReadCloser, error) {
	url := fmt.Sprintf("%s/%s", a.Upstream, art.Path)

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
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
		resp.Body.Close()
		return nil, fmt.Errorf("maven: upstream fetch %s: status %d", url, resp.StatusCode)
	}
	return resp.Body, nil
}

var (
	_ registry.Adapter             = (*Adapter)(nil)
	_ registry.CredentialedAdapter = (*Adapter)(nil)
)
