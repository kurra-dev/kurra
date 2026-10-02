package registries

import "context"

type ctxKey struct{}

// NewContext returns ctx carrying the registry a request was resolved to.
func NewContext(ctx context.Context, r Registry) context.Context {
	return context.WithValue(ctx, ctxKey{}, r)
}

// FromContext returns the registry resolution attached to ctx.
func FromContext(ctx context.Context) (Registry, bool) {
	r, ok := ctx.Value(ctxKey{}).(Registry)
	return r, ok
}
