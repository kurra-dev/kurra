package registry

import "context"

type tenantIDKey struct{}

// WithTenantID returns a context carrying the requesting tenant's ID, so
// an adapter that needs tenant identity inside Fetch (currently just
// registry/terraform.Adapter, to attribute a recorded signature
// verification to the right tenant — see its package doc) can read it
// without Adapter's signature changing for every adapter that doesn't
// need it. Same context-value rationale as WithQuotaObserver: this is
// plumbing internal/cache attaches on every fetch, not something callers
// opt into per-adapter.
func WithTenantID(ctx context.Context, tenantID string) context.Context {
	return context.WithValue(ctx, tenantIDKey{}, tenantID)
}

// TenantIDFromContext returns the tenant ID set by WithTenantID, if any.
func TenantIDFromContext(ctx context.Context) (string, bool) {
	tenantID, ok := ctx.Value(tenantIDKey{}).(string)
	return tenantID, ok
}
