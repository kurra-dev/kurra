package api

import (
	"context"
	"errors"

	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/registries"
)

// registryEnvironment is the tenant state registry responses are computed
// against, or nil when it can't be determined (the computed parts are then
// left out rather than guessed).
func registryEnvironment(ctx context.Context, deps Deps, tenantID string) *registries.Environment {
	if deps.Gateway == nil {
		return nil
	}
	_, err := deps.Gateway.CanPresign(ctx, tenantID)
	switch {
	case errors.Is(err, cache.ErrBucketNotConfigured):
		return &registries.Environment{StorageConfigured: false}
	case err != nil:
		return nil
	}
	return &registries.Environment{StorageConfigured: true}
}

// withEnvironment fills in the environment of every registry in regs, all of
// one tenant.
func withEnvironment(ctx context.Context, deps Deps, tenantID string, regs []registries.Registry) []registries.Registry {
	env := registryEnvironment(ctx, deps, tenantID)
	for i := range regs {
		regs[i].Environment = env
	}
	return regs
}
