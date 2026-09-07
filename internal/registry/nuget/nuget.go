// Package nuget is a registry.Adapter for NuGet package content via the
// v3-flatcontainer protocol, plus a registry.MetadataAdapter for two live
// endpoints: the per-package flat-container version list (same host as
// package content) and the v3 service index (a different host, and — since
// it's one fixed document, not per-package — no package name at all; see
// FetchMetadata). Request parsing is in internal/api's nuget.go instead.
package nuget

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/kurra-dev/kurra/internal/registry"
)

const (
	defaultUpstream      = "https://api.nuget.org/v3-flatcontainer"
	defaultIndexUpstream = "https://api.nuget.org/v3/index.json"
)

// Adapter fetches .nupkg files and flat-container version lists from the
// v3-flatcontainer API, and the v3 service index from IndexUpstream — a
// different host+path entirely (real NuGet's discovery document, not part
// of the flat-container API).
type Adapter struct {
	Upstream string
	// IndexUpstream is the v3 service-index document's URL — see package
	// doc. Independent of Upstream: it's one fixed document (api.nuget.org/
	// v3/index.json), not a per-package flat-container path.
	IndexUpstream string
	Client        *http.Client
}

// New returns an Adapter pointed at the public NuGet flat-container host
// and service index.
func New() *Adapter {
	return &Adapter{Upstream: defaultUpstream, IndexUpstream: defaultIndexUpstream, Client: http.DefaultClient}
}

// Name implements registry.Adapter.
func (a *Adapter) Name() string { return "nuget" }

// Fetch implements registry.Adapter.
func (a *Adapter) Fetch(ctx context.Context, art registry.Artifact) (io.ReadCloser, error) {
	return a.fetch(ctx, art, nil)
}

// FetchWithCredential implements registry.CredentialedAdapter, attaching a
// tenant-supplied credential instead of fetching anonymously.
func (a *Adapter) FetchWithCredential(ctx context.Context, art registry.Artifact, cred registry.Credential) (io.ReadCloser, error) {
	return a.fetch(ctx, art, &cred)
}

func (a *Adapter) fetch(ctx context.Context, art registry.Artifact, cred *registry.Credential) (io.ReadCloser, error) {
	url := fmt.Sprintf("%s/%s/%s", a.Upstream, art.Name, art.Path)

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
		_ = resp.Body.Close()
		return nil, fmt.Errorf("nuget: upstream fetch %s: status %d", url, resp.StatusCode)
	}
	return resp.Body, nil
}

// FetchMetadata implements registry.MetadataAdapter, live-proxying one of
// two documents depending on art.Name:
//   - art.Name == "" fetches the v3 service index from IndexUpstream — a
//     single, tenant-global document with no package identity, so the
//     convention here is that the caller (nugetIndexHandler) always builds
//     an Artifact with an empty Name for this call — see
//     the gateway standardisation plan for why this shape,
//     not a new Artifact field, was chosen.
//   - any other art.Name fetches that package's flat-container version
//     list from Upstream (same host as Fetch/fetch), lowercased per the
//     flat-container protocol's requirement.
func (a *Adapter) FetchMetadata(ctx context.Context, art registry.Artifact, cred *registry.Credential, etag string) (registry.MetadataResult, error) {
	url := a.IndexUpstream
	if art.Name != "" {
		url = fmt.Sprintf("%s/%s/index.json", a.Upstream, strings.ToLower(art.Name))
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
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
	_ registry.Adapter             = (*Adapter)(nil)
	_ registry.CredentialedAdapter = (*Adapter)(nil)
	_ registry.MetadataAdapter     = (*Adapter)(nil)
)
