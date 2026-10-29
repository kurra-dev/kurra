package registries

import "context"

type ctxKey struct{}

// resolution is a registry with the Resolver epoch read before it was
// resolved.
type resolution struct {
	reg      Registry
	epoch    uint64
	hasEpoch bool
}

// NewContext returns ctx carrying the registry a request was resolved to.
func NewContext(ctx context.Context, r Registry) context.Context {
	return context.WithValue(ctx, ctxKey{}, resolution{reg: r})
}

// NewResolvedContext is NewContext for a registry resolved by a Resolver
// whose Epoch was epoch just before.
func NewResolvedContext(ctx context.Context, r Registry, epoch uint64) context.Context {
	return context.WithValue(ctx, ctxKey{}, resolution{reg: r, epoch: epoch, hasEpoch: true})
}

// FromContext returns the registry resolution attached to ctx.
func FromContext(ctx context.Context) (Registry, bool) {
	r, ok := ctx.Value(ctxKey{}).(resolution)
	return r.reg, ok
}

// EpochFromContext returns the Resolver epoch read before ctx's registry was
// resolved; ok is false when it was attached without one.
func EpochFromContext(ctx context.Context) (epoch uint64, ok bool) {
	r, _ := ctx.Value(ctxKey{}).(resolution)
	return r.epoch, r.hasEpoch
}
