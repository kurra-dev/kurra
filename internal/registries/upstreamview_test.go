package registries

import (
	"context"
	"errors"
	"testing"

	"github.com/kurra-dev/kurra/internal/upstream"
)

type stubUpstreams struct {
	upstream.Store
	rows map[string]upstream.Upstream
}

func (s stubUpstreams) GetUpstream(_ context.Context, _, id string) (upstream.Upstream, error) {
	if u, ok := s.rows[id]; ok {
		return u, nil
	}
	return upstream.Upstream{}, upstream.ErrNotFound
}

// getOnly is a Store that only knows Get, scoped to a tenant like the real one.
type getOnly struct {
	Store
	rows map[string]Registry
}

func (g getOnly) Get(_ context.Context, tenantID, id string) (Registry, error) {
	if r, ok := g.rows[id]; ok && r.TenantID == tenantID {
		return r, nil
	}
	return Registry{}, ErrNotFound
}

func TestDockerUpstreamsLookup(t *testing.T) {
	ctx := context.Background()
	mirror := Registry{ID: "m1", TenantID: "t1", Ecosystem: Docker, Kind: KindMirror, Slug: "hub", DisplayName: "Hub", UpstreamURL: "http://host.docker.internal:5001"}
	hosted := Registry{ID: "h1", TenantID: "t1", Ecosystem: Docker, Kind: KindHosted, Slug: "own", DisplayName: "Own"}
	view := DockerUpstreams{
		Store:      stubUpstreams{rows: map[string]upstream.Upstream{"legacy": {ID: "legacy", UpstreamHost: "ghcr.io"}}},
		Registries: getOnly{rows: map[string]Registry{"m1": mirror, "h1": hosted}},
	}

	got, err := view.GetUpstream(ctx, "t1", "m1")
	if err != nil || got.UpstreamHost != "host.docker.internal:5001" || got.Name != "Hub" || got.Ecosystem != Docker {
		t.Fatalf("mirror = %+v, %v", got, err)
	}
	if _, err := view.GetUpstream(ctx, "t2", "m1"); !errors.Is(err, upstream.ErrNotFound) {
		t.Fatalf("another tenant's mirror: %v, want not found", err)
	}
	if _, err := view.GetUpstream(ctx, "t1", "h1"); !errors.Is(err, upstream.ErrNotFound) {
		t.Fatalf("a hosted registry is not an upstream: %v", err)
	}
	if got, err := view.GetUpstream(ctx, "t1", "legacy"); err != nil || got.UpstreamHost != "ghcr.io" {
		t.Fatalf("legacy row = %+v, %v", got, err)
	}
}
