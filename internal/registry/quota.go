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

// QuotaReserver counts an upstream's metered requests out as they are sent, so
// requests sent together cannot spend past the last unit the upstream allows.
// An adapter that knows which of its requests the upstream meters (registry/oci:
// a manifest GET is a Docker Hub pull, a HEAD is not) takes a ticket just
// before sending each request whose answer reports the quota.
type QuotaReserver interface {
	// Reserve takes one unit for a metered request about to be sent. An error
	// refuses the request, which must then not be sent.
	Reserve(ctx context.Context) (QuotaTicket, error)
	// Mark is the ticket of a request that spends nothing but whose answer
	// still reports the quota.
	Mark(ctx context.Context) QuotaTicket
}

// QuotaTicket is one request's place in its quota's count.
type QuotaTicket interface {
	// Settle ends the ticket once: headers are the answer's, nil when none
	// came, and sent is whether the upstream counted the request. A reserved
	// unit of a request that was not sent is given back.
	Settle(headers http.Header, sent bool)
}

type quotaReserverKey struct{}

// WithQuotaReserver returns a context carrying reserver, beside the
// QuotaObserver of the same call.
func WithQuotaReserver(ctx context.Context, reserver QuotaReserver) context.Context {
	return context.WithValue(ctx, quotaReserverKey{}, reserver)
}

// QuotaReserverFromContext returns the QuotaReserver set by WithQuotaReserver,
// if any.
func QuotaReserverFromContext(ctx context.Context) (QuotaReserver, bool) {
	reserver, ok := ctx.Value(quotaReserverKey{}).(QuotaReserver)
	return reserver, ok
}
