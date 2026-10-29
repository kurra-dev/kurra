package api

import (
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/registries"
)

// RegistryUpstreamCaches is what a mirror registry's upstream change evicts on
// one instance: the registry's cached resolution, so the next request is built
// from the new upstream, then the metadata documents fetched through the old
// one, which also stops requests resolved before the change from keeping what
// they fetch. It is the invalidation.RegistryTarget the hub applies, here and
// on every other instance.
type RegistryUpstreamCaches struct {
	Resolver *registries.Resolver
	Gateway  *cache.Gateway
}

// InvalidateRegistryUpstream drops what is cached for one registry.
func (r RegistryUpstreamCaches) InvalidateRegistryUpstream(tenantID, registryID string) {
	r.Resolver.Invalidate(registries.Registry{TenantID: tenantID, ID: registryID})
	if r.Gateway != nil {
		r.Gateway.InvalidateRegistryMetadata(tenantID, registryID, r.Resolver.Epoch())
	}
}

// InvalidateRegistryUpstreams drops it for every registry.
func (r RegistryUpstreamCaches) InvalidateRegistryUpstreams() {
	if r.Resolver != nil {
		r.Resolver.InvalidateAll()
	}
	if r.Gateway != nil {
		r.Gateway.InvalidateRegistryMetadata("", "", r.Resolver.Epoch())
	}
}

// invalidateRegistryUpstream drops, on every instance, what was cached through
// a mirror registry's upstream that has just changed. Without an invalidator
// only this instance's documents go.
func invalidateRegistryUpstream(deps Deps, tenantID, registryID string) {
	if deps.RegistryUpstreamInvalidator != nil {
		deps.RegistryUpstreamInvalidator.InvalidateRegistryUpstream(tenantID, registryID)
		return
	}
	RegistryUpstreamCaches{Resolver: deps.RegistryResolver, Gateway: deps.Gateway}.InvalidateRegistryUpstream(tenantID, registryID)
}
