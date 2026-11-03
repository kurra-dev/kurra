package app

import (
	"context"
	"log/slog"
	"time"

	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/config"
	"github.com/kurra-dev/kurra/internal/tenancy"
	tenancypg "github.com/kurra-dev/kurra/internal/tenancy/postgres"
)

// tenantCountEvery is how often the gateway is told how many live tenants
// the deployment has, which a tenant created or restored on another replica
// waits for.
const tenantCountEvery = 10 * time.Second

// replicaCountEvery is how often the live replica count is read for the
// gateway; reading it costs no round trip.
const replicaCountEvery = time.Second

// followReplicas tells gateway the count replicas returns, at once and each
// time it changes, read every period until ctx ends.
func followReplicas(ctx context.Context, replicas func() int, gateway interface{ SetUpstreamReplicas(int) }, every time.Duration) {
	t := time.NewTicker(every)
	defer t.Stop()
	last := 0
	for {
		if n := replicas(); n != last {
			gateway.SetUpstreamReplicas(n)
			last = n
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// upstreamHostLimits is cfg's KURRA_UPSTREAM_HOST_LIMITS for the gateway.
func upstreamHostLimits(cfg config.Config) map[string]cache.UpstreamHostLimit {
	if len(cfg.UpstreamHostLimits) == 0 {
		return nil
	}
	limits := make(map[string]cache.UpstreamHostLimit, len(cfg.UpstreamHostLimits))
	for host, l := range cfg.UpstreamHostLimits {
		limits[host] = cache.UpstreamHostLimit{MaxInflight: l.MaxInflight, ClusterMaxInflight: l.ClusterMaxInflight, RPS: l.RPS, Burst: l.Burst}
	}
	return limits
}

// warnRemovedSettings logs each retired setting still set.
func warnRemovedSettings(cfg config.Config) {
	for _, key := range cfg.RemovedSettings {
		slog.Warn("setting no longer read: upstream slots are shared between tenants by fair queuing, with a ceiling of half a host or of the replica per tenant; unset it", "setting", key)
	}
}

// tenantCounter tells the gateway how many live tenants the deployment has:
// every tenantCountEvery, and at once when this replica creates or restores
// one.
type tenantCounter struct {
	kick chan struct{}
}

func newTenantCounter() *tenantCounter { return &tenantCounter{kick: make(chan struct{}, 1)} }

// changed asks for a count now; it never blocks.
func (c *tenantCounter) changed() {
	select {
	case c.kick <- struct{}{}:
	default:
	}
}

// run counts until ctx ends.
func (c *tenantCounter) run(ctx context.Context, store interface {
	CountTenants(context.Context) (int, error)
}, gateway interface{ SetUpstreamTenantCount(int) }, every time.Duration) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		n, err := store.CountTenants(ctx)
		switch {
		case err == nil:
			gateway.SetUpstreamTenantCount(n)
		case ctx.Err() == nil:
			slog.WarnContext(ctx, "counting tenants for upstream fair queuing", "err", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		case <-c.kick:
		}
	}
}

// tenantCountHook is the tenancy store, telling counter of every tenant a
// request creates or restores through it. Every other method is the store's
// own; the first-start bootstrap's tenant is counted at the first poll.
type tenantCountHook struct {
	*tenancypg.Store
	counter *tenantCounter
}

func (h tenantCountHook) CreateTenantWithinLimit(ctx context.Context, organizationID, name, slug string, limits tenancy.TenantLimits) (tenancy.Tenant, error) {
	return h.counted(h.Store.CreateTenantWithinLimit(ctx, organizationID, name, slug, limits))
}

func (h tenantCountHook) RestoreTenantWithinLimit(ctx context.Context, organizationID, id string, limits tenancy.TenantLimits) (tenancy.Tenant, error) {
	return h.counted(h.Store.RestoreTenantWithinLimit(ctx, organizationID, id, limits))
}

func (h tenantCountHook) counted(t tenancy.Tenant, err error) (tenancy.Tenant, error) {
	if err == nil {
		h.counter.changed()
	}
	return t, err
}
