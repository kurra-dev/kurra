package registry

import (
	"context"
	"net/http"
)

// QuotaObserver receives the raw response headers from an upstream fetch,
// so a caller (internal/cache) can record whatever rate-limit signal they
// contain. It doesn't know or care which registry it's talking to —
// interpreting a specific header convention (e.g. Docker Hub's
// RateLimit-Limit/RateLimit-Remaining) is entirely the observer's job,
// not any adapter's. A real implementation (header parsing + a shared
// store) is an enterprise-only capability — see the architecture doc's
// "Extending kurra" section — but this interface, and everything that
// wires an observer through context, is core OSS plumbing either way.
type QuotaObserver interface {
	ObserveQuota(headers http.Header)
}

type quotaObserverKey struct{}

// WithQuotaObserver returns a context carrying observer, so an adapter
// that supports quota reporting (currently just registry/oci.Adapter —
// see its package doc for why this isn't generalized to every ecosystem)
// can hand back a response's headers without Adapter/CredentialedAdapter's
// signature changing for every adapter that doesn't. A context value
// rather than another optional interface alongside CredentialedAdapter,
// because a quota-observing fetch also needs credential support in the
// same call — kurra only ever fetches upstream authenticated with a
// tenant's own credential — and a
// FetchWithCredentialAndQuotaObserver-shaped interface just for one
// adapter isn't worth the combinatorial mess.
func WithQuotaObserver(ctx context.Context, observer QuotaObserver) context.Context {
	return context.WithValue(ctx, quotaObserverKey{}, observer)
}

// QuotaObserverFromContext returns the QuotaObserver set by
// WithQuotaObserver, if any.
func QuotaObserverFromContext(ctx context.Context) (QuotaObserver, bool) {
	observer, ok := ctx.Value(quotaObserverKey{}).(QuotaObserver)
	return observer, ok
}
