// Package pypi implements a registry.Adapter for PyPI package files
// (files.pythonhosted.org). It only fetches the actual package file for
// the cache-through path — the simple-index metadata protocol is handled
// separately in internal/api's pypi.go, since it needs live URL rewriting
// rather than caching.
package pypi

import (
	"context"
	"fmt"
	"io"
	"net/http"

	"github.com/therealgambo/cachegate/internal/registry"
)

const defaultUpstream = "https://files.pythonhosted.org"

// Adapter fetches package files from files.pythonhosted.org.
type Adapter struct {
	Upstream string
	Client   *http.Client
}

// New returns an Adapter pointed at the public PyPI file host.
func New() *Adapter {
	return &Adapter{Upstream: defaultUpstream, Client: http.DefaultClient}
}

// Name implements registry.Adapter.
func (a *Adapter) Name() string { return "pypi" }

// Fetch implements registry.Adapter. art.Path is the full relative path
// under files.pythonhosted.org, as rewritten from the simple-index
// response — it already uniquely identifies the file.
func (a *Adapter) Fetch(ctx context.Context, art registry.Artifact) (io.ReadCloser, error) {
	url := fmt.Sprintf("%s/%s", a.Upstream, art.Path)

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
		return nil, fmt.Errorf("pypi: upstream fetch %s: status %d", url, resp.StatusCode)
	}
	return resp.Body, nil
}

var _ registry.Adapter = (*Adapter)(nil)
