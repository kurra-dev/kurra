// Package cargo is a registry.Adapter for .crate file downloads
// (static.crates.io), plus a registry.MetadataAdapter for the live-proxied
// sparse-index per-crate file (index.crates.io — a different host from the
// download CDN, see IndexUpstream). config.json is handled in
// internal/api's cargo.go instead — it isn't a per-crate document, so it
// doesn't fit registry.Artifact's shape; see docs/refactor/
// 1.2-gateway-standardization.md for why it's out of scope here.
package cargo

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/kurra-dev/kurra/internal/registry"
)

// defaultUpstream is crates.io's download CDN. Its sparse-index config.json
// advertises this as "dl" with no {crate}/{version} markers, which per
// https://doc.rust-lang.org/cargo/reference/registry-index.html means
// cargo (and this adapter) append /{crate}/{version}/download themselves.
// Verified against the live https://index.crates.io/config.json response.
const defaultUpstream = "https://static.crates.io/crates"

// defaultIndexUpstream is crates.io's sparse-index host — see IndexUpstream.
const defaultIndexUpstream = "https://index.crates.io"

// Adapter fetches .crate files from crates.io's download CDN and
// sparse-index files from index.crates.io — two independent upstream
// hosts under real crates.io, unlike npm/Maven/Go's single shared host
// for both.
type Adapter struct {
	Upstream string
	// IndexUpstream is the sparse-index host FetchMetadata calls — see
	// package doc. Independent of Upstream: crates.io serves index
	// metadata and .crate downloads from different hosts by design.
	IndexUpstream string
	Client        *http.Client
}

// New returns an Adapter pointed at the public crates.io download CDN and
// sparse index.
func New() *Adapter {
	return &Adapter{Upstream: defaultUpstream, IndexUpstream: defaultIndexUpstream, Client: http.DefaultClient}
}

// Name implements registry.Adapter.
func (a *Adapter) Name() string { return "cargo" }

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
	url := fmt.Sprintf("%s/%s/%s/download", a.Upstream, art.Name, art.Version)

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
		return nil, fmt.Errorf("cargo: upstream fetch %s: status %d", url, resp.StatusCode)
	}
	return resp.Body, nil
}

// FetchMetadata implements registry.MetadataAdapter, live-proxying
// art.Name's sparse-index file from IndexUpstream (not Upstream — see the
// package doc). Index lines carry no upstream URLs, so unlike npm/pypi/
// nuget there's nothing for the caller to rewrite.
func (a *Adapter) FetchMetadata(ctx context.Context, art registry.Artifact, cred *registry.Credential, etag string) (registry.MetadataResult, error) {
	url := fmt.Sprintf("%s/%s", a.IndexUpstream, IndexPath(art.Name))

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

// IndexPath computes a crate's sparse-index path from its name, per
// https://doc.rust-lang.org/cargo/reference/registry-index.html: 1- and
// 2-character names sit directly under a directory named for their
// length, 3-character names get an extra directory for their first
// character, and longer names nest under their first four characters
// split into two two-character directories. Always lowercase, regardless
// of the crate's own (case-sensitive) name. Verified against real
// index.crates.io paths for "libc" (li/bc/libc), "cfg-if" (cf/g-/cfg-if),
// and "io" (2/io). Exported so internal/api's cargoIndexHandler can
// validate a request path against the same rules FetchMetadata uses to
// build one, without duplicating the length-banding logic.
func IndexPath(name string) string {
	lower := strings.ToLower(name)
	switch len(lower) {
	case 0:
		return ""
	case 1:
		return "1/" + lower
	case 2:
		return "2/" + lower
	case 3:
		return "3/" + lower[:1] + "/" + lower
	default:
		return lower[:2] + "/" + lower[2:4] + "/" + lower
	}
}

var (
	_ registry.Adapter             = (*Adapter)(nil)
	_ registry.CredentialedAdapter = (*Adapter)(nil)
	_ registry.MetadataAdapter     = (*Adapter)(nil)
)
