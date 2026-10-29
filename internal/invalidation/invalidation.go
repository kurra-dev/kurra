// Package invalidation evicts short-lived in-process caches (block decisions,
// effective settings, verified tokens, what a mirror fetched through an
// upstream that changed) when what they were computed from
// changes. Each instance
// applies an invalidation to its own caches; when a Bus is configured it also
// tells every other instance to, so a change takes effect across a deployment
// at once instead of when each instance's copy expires. Without a bus an
// instance only evicts its own, and the other instances' TTLs bound the lag.
package invalidation

import (
	"context"
	"log/slog"
	"sync/atomic"
	"time"
)

// Kind says what an Event invalidates.
type Kind string

const (
	// KindPackage is one package's cached block decision in a tenant.
	KindPackage Kind = "package"
	// KindTenant is a tenant's effective settings and every block decision
	// cached for it.
	KindTenant Kind = "tenant"
	// KindAll is every tenant's: an organization's settings changed, which
	// every tenant of the organization inherits.
	KindAll Kind = "all"
	// KindPrincipals is every verified token: something a verification
	// reads (a token, membership, role, service principal or tenant)
	// changed.
	KindPrincipals Kind = "principals"
	// KindTokenPrincipal is one verified token: that token alone changed,
	// such as by being revoked.
	KindTokenPrincipal Kind = "token_principal"
	// KindRegistryUpstream is one mirror registry whose upstream URL or
	// credential changed: its resolution and what was fetched through it.
	KindRegistryUpstream Kind = "registry_upstream"
)

// Event is one invalidation. TenantID is set for KindPackage, KindTenant and
// KindRegistryUpstream; Ecosystem and Name for KindPackage; TokenHash for
// KindTokenPrincipal; RegistryID for KindRegistryUpstream.
type Event struct {
	Kind      Kind   `json:"kind"`
	TenantID  string `json:"tenant_id,omitempty"`
	Ecosystem string `json:"ecosystem,omitempty"`
	Name      string `json:"name,omitempty"`
	// TokenHash is the hex-encoded hash a token is stored and cached by,
	// never the token itself.
	TokenHash  string `json:"token_hash,omitempty"`
	RegistryID string `json:"registry_id,omitempty"`
}

// Bus carries Events between instances. An implementation must not deliver an
// instance's own Events back to it.
type Bus interface {
	// Publish sends e to the other instances. Best effort: an error means
	// they will catch up when their entries expire.
	Publish(ctx context.Context, e Event) error
	// Subscribe calls handle for each Event another instance publishes, until
	// ctx is done or the subscription fails. ready is called once, when the
	// subscription is live: anything published before then was not heard.
	Subscribe(ctx context.Context, ready func(), handle func(Event)) error
}

// BlocklistTarget is the cache of block decisions.
type BlocklistTarget interface {
	Invalidate(tenantID, ecosystem, name string)
	InvalidateTenant(tenantID string)
	InvalidateAll()
}

// SettingsTarget is the cache of effective settings.
type SettingsTarget interface {
	Invalidate(tenantID string)
	InvalidateAll()
}

// PrincipalsTarget is the cache of verified tokens.
type PrincipalsTarget interface {
	InvalidatePrincipals()
	InvalidateTokenPrincipal(tokenHash string)
}

// RegistryTarget is what a mirror registry's upstream reaches: its cached
// resolution and the documents fetched through it.
type RegistryTarget interface {
	// InvalidateRegistryUpstream drops what is cached for one registry.
	InvalidateRegistryUpstream(tenantID, registryID string)
	// InvalidateRegistryUpstreams drops it for every registry.
	InvalidateRegistryUpstreams()
}

// publishTimeout bounds telling the other instances, which is never worth
// holding a request or a sweep for.
const publishTimeout = 250 * time.Millisecond

// resubscribeDelay is the pause before a failed subscription is retried.
const resubscribeDelay = time.Second

// Hub applies invalidations to this instance's caches and publishes them to
// the others. The caches are set after construction, since the extensions that
// cause invalidations are built before the caches they invalidate. A Hub with
// nothing set, or with no bus, is valid.
type Hub struct {
	blocklist  atomic.Pointer[BlocklistTarget]
	settings   atomic.Pointer[SettingsTarget]
	principals atomic.Pointer[PrincipalsTarget]
	registries atomic.Pointer[RegistryTarget]
	bus        Bus
	logger     *slog.Logger
}

// NewHub returns a Hub that publishes on bus, or applies locally only when bus
// is nil.
func NewHub(bus Bus, logger *slog.Logger) *Hub {
	if logger == nil {
		logger = slog.Default()
	}
	return &Hub{bus: bus, logger: logger}
}

// SetBlocklist sets the cache of block decisions.
func (h *Hub) SetBlocklist(t BlocklistTarget) { h.blocklist.Store(&t) }

// SetSettings sets the cache of effective settings.
func (h *Hub) SetSettings(t SettingsTarget) { h.settings.Store(&t) }

// SetPrincipals sets the cache of verified tokens.
func (h *Hub) SetPrincipals(t PrincipalsTarget) { h.principals.Store(&t) }

// SetRegistries sets what a mirror registry's upstream change evicts.
func (h *Hub) SetRegistries(t RegistryTarget) { h.registries.Store(&t) }

// InvalidateRegistryUpstream evicts what is cached for one mirror registry
// whose upstream URL or credential changed, here and on the other instances.
func (h *Hub) InvalidateRegistryUpstream(tenantID, registryID string) {
	h.apply(Event{Kind: KindRegistryUpstream, TenantID: tenantID, RegistryID: registryID})
	h.publish(Event{Kind: KindRegistryUpstream, TenantID: tenantID, RegistryID: registryID})
}

// Invalidate evicts one package's cached block decision, here and on the other
// instances. It implements cache.BlocklistInvalidator.
func (h *Hub) Invalidate(tenantID, ecosystem, name string) {
	h.apply(Event{Kind: KindPackage, TenantID: tenantID, Ecosystem: ecosystem, Name: name})
	h.publish(Event{Kind: KindPackage, TenantID: tenantID, Ecosystem: ecosystem, Name: name})
}

// InvalidateTenant evicts a tenant's effective settings and the block decisions
// cached for it: a change to its settings can change both.
func (h *Hub) InvalidateTenant(tenantID string) {
	h.apply(Event{Kind: KindTenant, TenantID: tenantID})
	h.publish(Event{Kind: KindTenant, TenantID: tenantID})
}

// InvalidateAll evicts every tenant's: an organization's settings changed.
func (h *Hub) InvalidateAll() {
	h.apply(Event{Kind: KindAll})
	h.publish(Event{Kind: KindAll})
}

// InvalidatePrincipals evicts every verified token, here and on the other
// instances.
func (h *Hub) InvalidatePrincipals() {
	h.apply(Event{Kind: KindPrincipals})
	h.publish(Event{Kind: KindPrincipals})
}

// InvalidateTokenPrincipal evicts one verified token, by its hex-encoded
// hash, here and on the other instances.
func (h *Hub) InvalidateTokenPrincipal(tokenHash string) {
	h.apply(Event{Kind: KindTokenPrincipal, TokenHash: tokenHash})
	h.publish(Event{Kind: KindTokenPrincipal, TokenHash: tokenHash})
}

// apply evicts from this instance's caches. Settings go first: a block
// decision recomputed straight after must see the new settings.
func (h *Hub) apply(e Event) {
	settings, blocklist := h.settings.Load(), h.blocklist.Load()
	switch e.Kind {
	case KindPrincipals:
		if principals := h.principals.Load(); principals != nil {
			(*principals).InvalidatePrincipals()
		}
	case KindTokenPrincipal:
		if principals := h.principals.Load(); principals != nil {
			(*principals).InvalidateTokenPrincipal(e.TokenHash)
		}
	case KindRegistryUpstream:
		if registries := h.registries.Load(); registries != nil {
			(*registries).InvalidateRegistryUpstream(e.TenantID, e.RegistryID)
		}
	case KindPackage:
		if blocklist != nil {
			(*blocklist).Invalidate(e.TenantID, e.Ecosystem, e.Name)
		}
	case KindTenant:
		if settings != nil {
			(*settings).Invalidate(e.TenantID)
		}
		if blocklist != nil {
			(*blocklist).InvalidateTenant(e.TenantID)
		}
	case KindAll:
		if settings != nil {
			(*settings).InvalidateAll()
		}
		if blocklist != nil {
			(*blocklist).InvalidateAll()
		}
	}
}

func (h *Hub) publish(e Event) {
	if h.bus == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), publishTimeout)
	defer cancel()
	if err := h.bus.Publish(ctx, e); err != nil {
		h.logger.Warn("invalidation: other instances not told, they will catch up when their entries expire", "kind", e.Kind, "err", err)
	}
}

// Run applies the invalidations other instances publish until ctx is done. It
// returns at once without a bus. Each time the subscription becomes live,
// everything is evicted: events may have been missed while it was down, and
// doing it then (not before) leaves no gap in which one could be.
func (h *Hub) Run(ctx context.Context) {
	if h.bus == nil {
		return
	}
	flush := func() {
		h.apply(Event{Kind: KindAll})
		h.apply(Event{Kind: KindPrincipals})
		if registries := h.registries.Load(); registries != nil {
			(*registries).InvalidateRegistryUpstreams()
		}
	}
	for ctx.Err() == nil {
		err := h.bus.Subscribe(ctx, flush, h.apply)
		if ctx.Err() != nil {
			return
		}
		h.logger.Warn("invalidation: subscription ended, retrying", "err", err)
		select {
		case <-ctx.Done():
			return
		case <-time.After(resubscribeDelay):
		}
	}
}
