package registries

import (
	"context"
	"net/url"

	"github.com/kurra-dev/kurra/internal/upstream"
)

// DockerUpstreams is an upstream.Store that also answers by-id lookups for
// the tenant's Docker mirror registries. Catalog rows of a Docker mirror
// carry the registry's id where those of an upstream mirror carry the
// upstream's, and code that resolves such an id to its registry host (the
// SBOM worker) asks the upstream store. Every other call and every id that is
// not a Docker mirror of the tenant goes to the wrapped store.
type DockerUpstreams struct {
	upstream.Store
	Registries Store
}

// GetUpstream returns the Docker mirror registry with the id as an upstream
// of the tenant, else what the wrapped store has.
func (d DockerUpstreams) GetUpstream(ctx context.Context, tenantID, id string) (upstream.Upstream, error) {
	if reg, err := d.Registries.Get(ctx, tenantID, id); err == nil && reg.Ecosystem == Docker && reg.Kind == KindMirror {
		if u, err := url.Parse(reg.UpstreamURL); err == nil && u.Host != "" {
			return upstream.Upstream{
				ID: reg.ID, TenantID: reg.TenantID, Name: reg.DisplayName, Hostname: reg.Hostname,
				UpstreamHost: u.Host, Ecosystem: Docker, CreatedAt: reg.CreatedAt,
			}, nil
		}
	}
	return d.Store.GetUpstream(ctx, tenantID, id)
}
