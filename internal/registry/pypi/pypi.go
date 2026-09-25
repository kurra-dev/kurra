// Package pypi is a registry.Adapter for PyPI package files
// (files.pythonhosted.org), plus a registry.MetadataAdapter for the
// live-proxied PEP 691 simple-index document (pypi.org — a different host
// entirely from the file CDN, see IndexUpstream). Request parsing lives in
// internal/api's pypi.go instead.
package pypi

import (
	"context"
	"fmt"
	"io"
	"net/http"

	"github.com/kurra-dev/kurra/internal/registry"
)

const (
	defaultUpstream      = "https://files.pythonhosted.org"
	defaultIndexUpstream = "https://pypi.org"
)

// Adapter fetches package files from files.pythonhosted.org and simple-index
// documents from pypi.org — two independent upstream hosts under real
// PyPI, unlike npm/Maven/Go's single shared host for both.
type Adapter struct {
	Upstream string
	// IndexUpstream is the simple-index host FetchMetadata calls — see
	// package doc. Independent of Upstream: PyPI serves index metadata
	// and package files from different hosts by design.
	IndexUpstream string
	Client        *http.Client
}

// New returns an Adapter pointed at the public PyPI file host and index.
func New() *Adapter {
	return &Adapter{Upstream: defaultUpstream, IndexUpstream: defaultIndexUpstream, Client: http.DefaultClient}
}

// Name implements registry.Adapter.
func (a *Adapter) Name() string { return "pypi" }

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
		_ = resp.Body.Close()
		return nil, &registry.ErrUpstreamStatus{Artifact: art, StatusCode: resp.StatusCode}
	}
	return resp.Body, nil
}

// FetchMetadata implements registry.MetadataAdapter, live-proxying art.Name's
// PEP 691 JSON simple-index document from IndexUpstream (not Upstream —
// see the package doc). HTML-only clients aren't supported, matching
// pypiSimpleHandler's existing behavior, which this replaces: only
// application/vnd.pypi.simple.v1+json is requested.
func (a *Adapter) FetchMetadata(ctx context.Context, art registry.Artifact, cred *registry.Credential, etag string) (registry.MetadataResult, error) {
	url := fmt.Sprintf("%s/simple/%s/", a.IndexUpstream, art.Name)

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return registry.MetadataResult{}, err
	}
	req.Header.Set("Accept", "application/vnd.pypi.simple.v1+json")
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
