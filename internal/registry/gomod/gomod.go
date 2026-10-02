// Package gomod is a registry.Adapter for a specific module version's
// content (proxy.golang.org), plus a registry.MetadataAdapter for the
// live-proxied @latest/@v/list listing endpoints. @latest and @v/list are
// mutable — new versions get published — so they're never cached; only
// .info/.mod/.zip for an already-known version are immutable per the
// GOPROXY protocol (https://go.dev/ref/mod#goproxy-protocol) and safe to
// cache. Request parsing (which of @latest/@v/list/@v/{version}.{ext} a
// path is) lives in internal/api's gomod.go instead.
package gomod

import (
	"context"
	"io"
	"net/http"
	"net/url"

	"github.com/kurra-dev/kurra/internal/registry"
)

const defaultUpstream = "https://proxy.golang.org"

// Adapter fetches a module version's .info/.mod/.zip content from an
// upstream Go module proxy.
type Adapter struct {
	Upstream string
	Client   *http.Client
}

// New returns an Adapter pointed at the public Go module proxy.
func New() *Adapter {
	return &Adapter{Upstream: defaultUpstream, Client: http.DefaultClient}
}

// Name implements registry.Adapter.
func (a *Adapter) Name() string { return "go" }

// Fetch implements registry.Adapter. art.Name is the module path, already
// escaped by the go tool (uppercase letters as "!"+lowercase) — passed
// through as-is, never re-escaped. art.Path is one of "info", "mod", "zip".
func (a *Adapter) Fetch(ctx context.Context, art registry.Artifact) (io.ReadCloser, error) {
	return a.fetch(ctx, art, nil)
}

// FetchWithCredential implements registry.CredentialedAdapter, attaching a
// tenant-supplied credential instead of fetching anonymously.
func (a *Adapter) FetchWithCredential(ctx context.Context, art registry.Artifact, cred registry.Credential) (io.ReadCloser, error) {
	return a.fetch(ctx, art, &cred)
}

// FetchMetadata implements registry.MetadataAdapter, live-proxying
// art.Name's @latest or @v/list document. Unlike Fetch (a specific
// version's .info/.mod/.zip, always under @v/), @latest and @v/list
// aren't distinguishable from Name/Version alone — art.Path carries which
// one this call is for ("@latest" or "@v/list", matching goModHandler's
// own suffix check that routes here in the first place). Same upstream
// host as versioned-content downloads (a.Upstream).
func (a *Adapter) FetchMetadata(ctx context.Context, art registry.Artifact, cred *registry.Credential, etag string) (registry.MetadataResult, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, a.upstreamURL(art.Name+"/"+art.Path), nil)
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
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, a.upstreamURL(art.Name+"/@v/"+art.Version+"."+art.Path), nil)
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

// upstreamURL percent-encodes p onto a.Upstream, so a "#", "?" or "%" in
// a version stays part of the path (UP-GO-06).
func (a *Adapter) upstreamURL(p string) string {
	return a.Upstream + "/" + (&url.URL{Path: p}).EscapedPath()
}

var (
	_ registry.Adapter             = (*Adapter)(nil)
	_ registry.CredentialedAdapter = (*Adapter)(nil)
	_ registry.MetadataAdapter     = (*Adapter)(nil)
)
