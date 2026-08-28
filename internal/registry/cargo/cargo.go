// Package cargo is a registry.Adapter for .crate file downloads
// (static.crates.io). Sparse-index metadata (config.json, per-crate index
// files) is handled in internal/api's cargo.go instead.
package cargo

import (
	"context"
	"fmt"
	"io"
	"net/http"

	"github.com/therealgambo/cachegate/internal/registry"
)

// defaultUpstream is crates.io's download CDN. Its sparse-index config.json
// advertises this as "dl" with no {crate}/{version} markers, which per
// https://doc.rust-lang.org/cargo/reference/registry-index.html means
// cargo (and this adapter) append /{crate}/{version}/download themselves.
// Verified against the live https://index.crates.io/config.json response.
const defaultUpstream = "https://static.crates.io/crates"

// Adapter fetches .crate files from crates.io's download CDN.
type Adapter struct {
	Upstream string
	Client   *http.Client
}

// New returns an Adapter pointed at the public crates.io download CDN.
func New() *Adapter {
	return &Adapter{Upstream: defaultUpstream, Client: http.DefaultClient}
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
		resp.Body.Close()
		return nil, fmt.Errorf("cargo: upstream fetch %s: status %d", url, resp.StatusCode)
	}
	return resp.Body, nil
}

var (
	_ registry.Adapter             = (*Adapter)(nil)
	_ registry.CredentialedAdapter = (*Adapter)(nil)
)
