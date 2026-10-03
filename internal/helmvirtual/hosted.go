package helmvirtual

import (
	"context"
	"net"
	"net/http"

	"github.com/kurra-dev/kurra/internal/api"
)

// Hosted implements api.HelmHosted: api.NewHostRouter and
// api.HostnameQuotaOK use it to reach hosted Helm registries. Constructed
// once in cmd/kurra and set as api.Deps.HelmHosted.
type Hosted struct {
	deps  Deps
	cache *helmRegistryCache
	idx   *indexCache
}

var _ api.HelmHosted = (*Hosted)(nil)

// NewHosted wraps deps. cache and idx are long-lived, shared across every
// request this Hosted serves.
func NewHosted(deps Deps) *Hosted {
	return &Hosted{
		deps:  deps,
		cache: newHelmRegistryCache(deps.HelmRegistries),
		idx:   newIndexCache(),
	}
}

// CountRegistries backs api.HostnameQuotaOK's shared hostname-claim quota
// check (an oci_upstreams mirror and a hosted registry share one ledger).
func (h *Hosted) CountRegistries(ctx context.Context, tenantID string) (int, error) {
	regs, err := h.deps.HelmRegistries.ListRegistries(ctx, tenantID)
	if err != nil {
		return 0, err
	}
	return len(regs), nil
}

// ServeHostname is api.NewHostRouter's hosted-registry dispatch hook, tried
// after mirror upstreams fail to match.
func (h *Hosted) ServeHostname(w http.ResponseWriter, r *http.Request, host string) bool {
	if hostname, _, err := net.SplitHostPort(host); err == nil {
		host = hostname
	}
	reg, ok := h.cache.get(r.Context(), host)
	if !ok {
		return false
	}
	helmRegistryEngine(h.deps, reg, h.idx).ServeHTTP(w, r)
	return true
}
