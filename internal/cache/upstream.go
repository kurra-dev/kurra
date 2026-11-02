package cache

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"sync/atomic"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/trace"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/entitlement"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/upstreamcred"
)

// SelectHealthTracker returns g.HealthDistributed if it's set and
// organizationID is entitled to entitlement.FeatureDistributedRuntime,
// else g.Health (which may itself be nil, meaning no tracker is
// configured at all) — same selection posture fetchUpstream already
// applies to Quota/QuotaDistributed below. Exported because internal/api
// needs this same selection both where health is recorded (gateway.go)
// and where it's read back (admin.go's listUpstreamsHandler), and
// shouldn't duplicate the entitlement check.
func (g *Gateway) SelectHealthTracker(ctx context.Context, organizationID string) HealthTracker {
	if g.HealthDistributed != nil && g.Entitlement != nil {
		if licensed, err := g.Entitlement.HasFeature(ctx, organizationID, entitlement.FeatureDistributedRuntime); err == nil && licensed {
			return g.HealthDistributed
		}
	}
	return g.Health
}

// fetchUpstream calls adapter.Fetch, or FetchWithCredential if adapter
// implements registry.CredentialedAdapter and art's mirror registry
// references an upstream credential — see internal/upstreamcred. No
// credential configured means an anonymous Fetch; a lookup error fails
// closed (see ResolveCredential).
//
// When Gateway.Quota is set, this also checks (and, via
// registry.WithQuotaObserver, updates) the tenant+upstream's last known
// upstream quota — see gatewayQuotaObserver.
//
// Wrapped in a span + upstream-fetch-duration histogram (label: ecosystem
// — bounded fixed set), shared by both fetch modes since both funnel
// through here. Nests as a normal child span when ctx is a real request
// context (fetchDirect's foreground call); becomes populate's own
// independently-rooted trace's child when ctx is populate's
// context.Background()-derived one — see populate's doc comment.
//
// The returned body holds the call's in-flight slot until it is read to its
// end or closed. waiters, when set, counts the requests waiting on the fetch.
// A failure before the body is reported for the host here; how the body
// ends is for the caller to report (observeBody).
func (g *Gateway) fetchUpstream(ctx context.Context, principal auth.Principal, art registry.Artifact, adapter registry.Adapter, waiters *atomic.Int32) (io.ReadCloser, error) {
	credAdapter, credentialed := adapter.(registry.CredentialedAdapter)
	call := artifactCall(principal, art, adapter)
	call.Anonymous, call.Waiters = !credentialed, waiters
	body, release, sent, err := callUpstream(ctx, g, call, func(ctx context.Context, cred *registry.Credential) (rc io.ReadCloser, err error) {
		ctx, span := g.tracer.Start(ctx, "cache.fetch_upstream", trace.WithAttributes(
			attribute.String("ecosystem", art.Ecosystem),
			attribute.String("adapter", adapter.Name()),
			attribute.String("tenant_id", principal.TenantID),
		))
		start := time.Now()
		defer func() {
			g.upstreamFetchDuration.Record(ctx, time.Since(start).Seconds(), metric.WithAttributes(attribute.String("ecosystem", art.Ecosystem)))
			if err != nil {
				span.RecordError(err)
				span.SetStatus(codes.Error, err.Error())
			}
			span.End()
		}()
		if cred == nil {
			return adapter.Fetch(ctx, art)
		}
		return credAdapter.FetchWithCredential(ctx, art, *cred)
	})
	if err != nil || body == nil {
		release()
		if sent {
			g.observeHost(ctx, call, err)
		}
		return body, err
	}
	return &slotBody{ReadCloser: body, release: release}, nil
}

// artifactCall is the upstream call fetching art's bytes.
func artifactCall(principal auth.Principal, art registry.Artifact, adapter registry.Adapter) UpstreamCall {
	return UpstreamCall{Principal: principal, Artifact: art, Adapter: adapter, Throttled: true}
}

// checkQuota refuses (ErrUpstreamQuotaExhausted) a call to an upstream whose
// quota is already known to be exhausted, and otherwise returns ctx carrying
// the observer that records the quota headers of the response. It does
// nothing when no quota tracker is configured.
func (g *Gateway) checkQuota(ctx context.Context, principal auth.Principal, art registry.Artifact, adapter registry.Adapter) (context.Context, error) {
	quota := g.Quota
	if g.QuotaDistributed != nil && g.Entitlement != nil {
		if licensed, err := g.Entitlement.HasFeature(ctx, principal.OrganizationID, entitlement.FeatureDistributedRuntime); err == nil && licensed {
			quota = g.QuotaDistributed
		}
		// An entitlement-lookup error falls back to the local default
		// already assigned above — never fail the request over this.
	}
	if quota == nil {
		return ctx, nil
	}
	key := g.quotaKeyFor(principal, art, adapter)
	if snap, ok, err := quota.Check(ctx, key); err == nil && ok && snap.Exhausted {
		return ctx, &ErrUpstreamQuotaExhausted{Artifact: art, Quota: snap}
	}
	return registry.WithQuotaObserver(ctx, gatewayQuotaObserver{quota: quota, key: key}), nil
}

// resolveCredential resolves the credential the mirror registry that art is
// fetched through references and records its use: lookupCredential then
// markCredentialUsed.
func (g *Gateway) resolveCredential(ctx context.Context, principal auth.Principal, art registry.Artifact) (*registry.Credential, error) {
	_, cred, err := g.lookupCredential(ctx, principal, art)
	if err == nil {
		g.markCredentialUsed(principal, art)
	}
	return cred, err
}

// lookupCredential resolves the credential the mirror registry that art is
// fetched through references (art.UpstreamCredentialID), with what the adapter
// attaches. None configured is an anonymous fetch, (nil, nil, nil); a
// configured one that cannot be resolved (missing, deleted, store or decrypt
// error, unsupported scheme) is ErrCredentialUnavailable and the caller must
// not contact the upstream (fail closed). Only CallUpstream reaches it, so
// every credentialed request passes the same protections.
func (g *Gateway) lookupCredential(ctx context.Context, principal auth.Principal, art registry.Artifact) (*upstreamcred.Resolved, *registry.Credential, error) {
	if art.UpstreamCredentialID == "" {
		return nil, nil, nil
	}
	if g.UpstreamCredentials == nil {
		return nil, nil, fmt.Errorf("%w: no upstream credential store", ErrCredentialUnavailable)
	}
	resolved, err := g.UpstreamCredentials.Resolve(ctx, principal.TenantID, art.UpstreamCredentialID)
	if err != nil {
		return nil, nil, fmt.Errorf("%w: %w", ErrCredentialUnavailable, err)
	}
	cred, err := toRegistryCredential(resolved.Scheme, resolved.Username, resolved.Secret)
	if err != nil {
		return nil, nil, err
	}
	return &resolved, cred, nil
}

// markCredentialUsed records that a call went out with art's credential. Best
// effort and debounced inside the store: no database write on the hot path,
// and never a reason to fail the fetch.
func (g *Gateway) markCredentialUsed(principal auth.Principal, art registry.Artifact) {
	if art.UpstreamCredentialID == "" {
		return
	}
	if rec, ok := g.UpstreamCredentials.(upstreamcred.UsageRecorder); ok {
		rec.MarkUsed(principal.TenantID, art.UpstreamCredentialID)
	}
}

func toRegistryCredential(scheme, username, secret string) (*registry.Credential, error) {
	// registry.ApplyCredential silently sends nothing for an unknown
	// scheme, which would be an anonymous fetch in disguise.
	switch scheme {
	case "bearer", "basic", "raw":
	default:
		return nil, fmt.Errorf("%w: unsupported scheme %q", ErrCredentialUnavailable, scheme)
	}
	return &registry.Credential{
		Scheme:   scheme,
		Token:    secret,
		Username: username,
		Password: secret,
	}, nil
}

// WaitUpstream waits for the upstream's metadata budget (UpstreamMetadata)
// the way FetchMetadataLive would, for a read with no artifact-shaped cache
// key to fetch through it — the shared npm advisory fetch
// (internal/app/advisory.go). A turn after ctx's deadline is refused at once
// with a ratelimit.WaitTooLongError.
func (g *Gateway) WaitUpstream(ctx context.Context, principal auth.Principal, art registry.Artifact, adapter registry.Adapter) error {
	return g.waitUpstream(ctx, UpstreamMetadata, principal, art, adapter)
}

func (g *Gateway) waitUpstream(ctx context.Context, kind UpstreamKind, principal auth.Principal, art registry.Artifact, adapter registry.Adapter) error {
	return g.waitUpstreamFor(ctx, kind, principal, art, adapter, credentialBudget{})
}

// waitUpstreamFor is waitUpstream that first takes a token from own, the
// budget of the credential the call goes out with.
func (g *Gateway) waitUpstreamFor(ctx context.Context, kind UpstreamKind, principal auth.Principal, art registry.Artifact, adapter registry.Adapter, own credentialBudget) error {
	start := time.Now()
	err := g.limiter.Wait(ctx, kind, principal.TenantID, g.upstreamRateKey(art, adapter), upstreamHostKey(art, adapter), own)
	g.recordRateLimitWait(ctx, art, time.Since(start))
	return err
}

func (g *Gateway) recordRateLimitWait(ctx context.Context, art registry.Artifact, d time.Duration) {
	g.rateLimitWait.Record(ctx, d.Seconds(), metric.WithAttributes(attribute.String("ecosystem", art.Ecosystem)))
}

// ProbeExists asks art's upstream, through adapter, whether it serves art's
// package name. It is read traffic charged like any other upstream request:
// it waits for the upstream's metadata budget, stays away while the
// upstream is backing off, attaches the artifact's credential (failing closed
// when one is configured but cannot be resolved) and feeds the outcome back
// into the backoff window. An error means the upstream could not say.
func (g *Gateway) ProbeExists(ctx context.Context, principal auth.Principal, art registry.Artifact, adapter registry.Adapter) (bool, error) {
	prober, ok := adapter.(registry.ExistenceAdapter)
	if !ok {
		return false, fmt.Errorf("cache: adapter %s does not support existence probes", adapter.Name())
	}
	call := UpstreamCall{Principal: principal, Artifact: art, Adapter: adapter, Kind: UpstreamMetadata, Throttled: true}
	return CallUpstream(ctx, g, call, func(ctx context.Context, cred *registry.Credential) (bool, error) {
		return prober.Exists(ctx, art, cred)
	})
}

// quotaKey scopes an upstream quota observation to one tenant+upstream.
// A tenant with no credential for the upstream fetches anonymously (see
// ResolveCredential), so its observation reflects the shared egress IP's
// quota, but is still tracked per tenant rather than shared across them.
func quotaKey(tenantID, upstream string) string {
	return "dockerhub-quota:" + tenantID + ":" + upstream
}

// quotaKeyFor is the quota key of a call. A mirror registry's calls are
// metered where the upstream meters them: per upstream credential when it
// has one, otherwise per upstream host for every tenant at once, because
// anonymous pulls draw on one budget per egress address that all of them
// share. Everything else is metered per tenant (see quotaKey).
func (g *Gateway) quotaKeyFor(principal auth.Principal, art registry.Artifact, adapter registry.Adapter) string {
	if _, ok := adapter.(upstreamHoster); !ok {
		return quotaKey(principal.TenantID, art.Ecosystem)
	}
	switch {
	case art.RegistryID != "" && art.UpstreamCredentialID != "":
		return "dockerhub-quota:credential:" + art.UpstreamCredentialID
	case art.RegistryID != "":
		return "dockerhub-quota:anonymous:" + upstreamHostKey(art, adapter)
	}
	return quotaKey(principal.TenantID, upstreamHostKey(art, adapter))
}

// gatewayQuotaObserver implements registry.QuotaObserver, delegating
// whatever a response's headers contain to quota's Observe — see
// UpstreamQuota's doc. Constructed fresh per fetchUpstream call.
type gatewayQuotaObserver struct {
	quota UpstreamQuota
	key   string
}

func (o gatewayQuotaObserver) ObserveQuota(headers http.Header) {
	// context.Background(), not the fetch's own ctx: a caller disconnecting
	// right as the response headers land shouldn't discard an observation
	// that's still useful for the next request — same reasoning populate
	// already applies to running the fetch itself on Background().
	o.quota.Observe(context.Background(), o.key, headers)
}

// upstreamHoster is implemented by adapters that front more than one real
// upstream host under the same registered name — currently just OCI,
// where Name() returns a shared ecosystem label ("docker"/"helm") across
// every tenant's independently-configured registry (see
// internal/registry/oci). Rate-limiting by Name() alone would lump all of
// those tenants' distinct upstreams into one shared bucket.
type upstreamHoster interface {
	UpstreamHost() string
}

// upstreamRateKey returns the key g.limiter should bucket art's fetch
// under: the upstream's host key (see upstreamHostKey). A mirror registry
// that authenticates with an upstream credential gets that credential's own
// budget, so two credentials for one upstream never wait on each other.
func (g *Gateway) upstreamRateKey(art registry.Artifact, adapter registry.Adapter) string {
	return rateKey(upstreamHostKey(art, adapter), upstreamCaller(art, adapter))
}

// rateKey is the rate and backoff key of caller's calls to host.
func rateKey(host, caller string) string {
	if caller != "" {
		return host + "#" + caller
	}
	return host
}

// upstreamCaller is who art's upstream sees calling: the mirror registry's
// upstream credential, or "" for the anonymous egress every tenant shares.
func upstreamCaller(art registry.Artifact, adapter registry.Adapter) string {
	if _, ok := adapter.(upstreamHoster); ok && art.RegistryID != "" {
		return art.UpstreamCredentialID
	}
	return ""
}

// upstreamHostKey is the canonical key of the upstream host art is fetched
// from (registry.HostKey), falling back to its ecosystem for an adapter with
// one fixed upstream. Unlike upstreamRateKey it does not split by
// credential: the caps protect the host. An adapter has one key, whichever
// of its hosts a file comes from.
func upstreamHostKey(art registry.Artifact, adapter registry.Adapter) string {
	if h, ok := adapter.(upstreamHoster); ok {
		return registry.HostKey(h.UpstreamHost())
	}
	return art.Ecosystem
}
