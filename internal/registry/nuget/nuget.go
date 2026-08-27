// Package nuget implements a registry.Adapter for NuGet package content via
// the v3-flatcontainer protocol (api.nuget.org). Service-index and
// version-list proxying live separately in internal/api's nuget.go, since
// the index needs live URL rewriting rather than caching.
package nuget

import (
	"context"
	"fmt"
	"io"
	"net/http"

	"github.com/therealgambo/cachegate/internal/registry"
)

const defaultUpstream = "https://api.nuget.org/v3-flatcontainer"

// Adapter fetches .nupkg files from the NuGet flat-container API.
type Adapter struct {
	Upstream string
	Client   *http.Client
}

// New returns an Adapter pointed at the public NuGet flat-container host.
func New() *Adapter {
	return &Adapter{Upstream: defaultUpstream, Client: http.DefaultClient}
}

// Name implements registry.Adapter.
func (a *Adapter) Name() string { return "nuget" }

// Fetch implements registry.Adapter. art.Path is the flat-container path
// after the (lowercased) package id, e.g. "1.2.3/newtonsoft.json.1.2.3.nupkg".
func (a *Adapter) Fetch(ctx context.Context, art registry.Artifact) (io.ReadCloser, error) {
	url := fmt.Sprintf("%s/%s/%s", a.Upstream, art.Name, art.Path)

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
		return nil, fmt.Errorf("nuget: upstream fetch %s: status %d", url, resp.StatusCode)
	}
	return resp.Body, nil
}

var _ registry.Adapter = (*Adapter)(nil)
