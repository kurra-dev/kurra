// Package npm is a registry.Adapter for npm tarballs (registry.npmjs.org).
// Metadata is handled in internal/api's npm.go instead.
package npm

import (
	"context"
	"fmt"
	"io"
	"net/http"

	"github.com/therealgambo/cachegate/internal/registry"
)

const defaultUpstream = "https://registry.npmjs.org"

// Adapter fetches tarballs from an upstream npm registry.
type Adapter struct {
	Upstream string
	Client   *http.Client
}

// New returns an Adapter pointed at the public npm registry.
func New() *Adapter {
	return &Adapter{Upstream: defaultUpstream, Client: http.DefaultClient}
}

// Name implements registry.Adapter.
func (a *Adapter) Name() string { return "npm" }

// Fetch implements registry.Adapter.
func (a *Adapter) Fetch(ctx context.Context, art registry.Artifact) (io.ReadCloser, error) {
	url := fmt.Sprintf("%s/%s/-/%s", a.Upstream, art.Name, art.Path)

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}

	resp, err := a.Client.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		return nil, fmt.Errorf("npm: upstream fetch %s: status %d", url, resp.StatusCode)
	}
	return resp.Body, nil
}

var _ registry.Adapter = (*Adapter)(nil)
