package api

import (
	"context"
	"time"

	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/registries"
)

// npmTestMirror is the slug of the npm mirror registry withNpmRegistries
// gives tenant t1; npmTestHosted is its hosted one.
const (
	npmTestMirror = "npmjs"
	npmTestHosted = "team"
)

// withNpmRegistries gives deps a registry resolver holding a mirror and a
// hosted npm registry for tenant t1, so /npm/<slug>/... routes resolve.
func withNpmRegistries(deps Deps) Deps {
	return withNpmMirrorUpstream(deps, "")
}

// withNpmMirrorUpstream is withNpmRegistries with the npm mirror pointing at
// upstreamURL (the public registry when empty).
func withNpmMirrorUpstream(deps Deps, upstreamURL string) Deps {
	if upstreamURL == "" {
		upstreamURL = "https://registry.npmjs.org"
	}
	store := newFakeRegistryStore()
	for _, r := range []registries.Registry{
		{TenantID: "t1", Ecosystem: ecosystem.NPM, Kind: registries.KindMirror, Slug: npmTestMirror, DisplayName: "npmjs", UpstreamURL: upstreamURL},
		{TenantID: "t1", Ecosystem: ecosystem.NPM, Kind: registries.KindHosted, Slug: npmTestHosted, DisplayName: "team"},
	} {
		if _, err := store.Create(context.Background(), r); err != nil {
			panic(err)
		}
	}
	deps.RegistryResolver = registries.NewResolver(store, registries.WithResolverTTL(time.Hour))
	return deps
}
