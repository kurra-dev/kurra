package cache

import (
	"context"
	"errors"
	"fmt"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/netguard"
	"github.com/kurra-dev/kurra/internal/registry"
)

// UpstreamCall describes one request kurra makes to an upstream on a tenant's
// behalf. Every such request goes through CallUpstream, so the protections
// that stand between kurra and an upstream are applied the same way wherever
// the request comes from.
type UpstreamCall struct {
	Principal auth.Principal
	Artifact  registry.Artifact
	Adapter   registry.Adapter

	// Kind is the rate-limit budget the call spends: an artifact fetch (the
	// zero value) or a metadata read.
	Kind UpstreamKind

	// Throttled applies the upstream's backoff window and known quota before
	// the request, and feeds its outcome back into the window. A request to
	// an upstream that does not throttle can leave it off.
	Throttled bool

	// Anonymous skips resolving the mirror's credential, for an adapter that
	// cannot attach one.
	Anonymous bool
}

// CallUpstream runs do against an upstream under the gateway's protections,
// in this order: the tenant's organization is tagged on the context (for the
// private-network allowlist at dial time); for a Throttled call, the backoff
// window and the known quota are checked, so an upstream that asked to be left
// alone is not contacted; the per-upstream rate limit is waited on; the
// mirror's credential is resolved, and a configured credential that cannot be
// resolved fails the call rather than going out anonymously; do runs; and,
// for a Throttled call, a throttling answer opens the backoff window and a
// success closes it.
//
// do receives the context to use (carrying the quota observer) and the
// credential, nil when the mirror has none.
func CallUpstream[T any](ctx context.Context, g *Gateway, call UpstreamCall, do func(ctx context.Context, cred *registry.Credential) (T, error)) (T, error) {
	ctx, cred, err := g.beforeUpstream(ctx, call)
	if err != nil {
		var zero T
		return zero, err
	}
	v, err := do(ctx, cred)
	if call.Throttled {
		g.observeUpstream(call.Principal.TenantID, call.Artifact, call.Adapter, err)
	}
	return v, err
}

// beforeUpstream is everything CallUpstream does before the request itself.
// A caller that makes the request somewhere it cannot wrap (an adapter's own
// content verifier asking for a credential lazily) uses it directly and
// reports the outcome itself if it can.
func (g *Gateway) beforeUpstream(ctx context.Context, call UpstreamCall) (context.Context, *registry.Credential, error) {
	p, art, adapter := call.Principal, call.Artifact, call.Adapter
	ctx = netguard.ContextWithOrgID(ctx, p.OrganizationID)
	ctx = registry.WithTenantID(ctx, p.TenantID)
	if call.Kind == UpstreamMetadata {
		// A metadata body is read whole inside the call; an artifact body is
		// watched by withIdleTimeout as it streams.
		ctx = registry.WithBodyIdleTimeout(ctx, durationOrNegative(g.upstreamIdleTimeout, defaultUpstreamIdleTimeout))
	}

	if call.Throttled {
		if err := g.checkBackoff(art, adapter); err != nil {
			return ctx, nil, err
		}
		var err error
		if ctx, err = g.checkQuota(ctx, p, art, adapter); err != nil {
			return ctx, nil, err
		}
	}
	if err := g.waitUpstreamBounded(ctx, call.Kind, p, art, adapter); err != nil {
		var busy *ErrUpstreamBusy
		if errors.As(err, &busy) {
			return ctx, nil, err
		}
		return ctx, nil, fmt.Errorf("cache: rate limit: %w", err)
	}
	if call.Anonymous {
		return ctx, nil, nil
	}
	cred, err := g.resolveCredential(ctx, p, art)
	if err != nil {
		return ctx, nil, err
	}
	return ctx, cred, nil
}
