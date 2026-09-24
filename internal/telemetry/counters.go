package telemetry

import "sync"

// InMemoryCounters is the concrete Counters implementation — a small set
// plus a small set, guarded by one mutex. Cheap enough to call on every
// package fetch: no allocation on the hit path beyond the occasional map
// insert for a not-yet-seen ecosystem/feature.
type InMemoryCounters struct {
	mu               sync.Mutex
	ecosystemsActive map[string]struct{}
	featuresUsed     map[string]struct{}
}

// NewInMemoryCounters returns a ready-to-use Counters.
func NewInMemoryCounters() *InMemoryCounters {
	return &InMemoryCounters{
		ecosystemsActive: make(map[string]struct{}),
		featuresUsed:     make(map[string]struct{}),
	}
}

func (c *InMemoryCounters) MarkEcosystemActive(ecosystem string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.ecosystemsActive[ecosystem] = struct{}{}
}

func (c *InMemoryCounters) MarkFeatureUsed(feature string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.featuresUsed[feature] = struct{}{}
}

func (c *InMemoryCounters) Snapshot() (ecosystemsActive, featuresEnabled []string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return keys(c.ecosystemsActive), keys(c.featuresUsed)
}

func (c *InMemoryCounters) Reset() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.ecosystemsActive = make(map[string]struct{})
	c.featuresUsed = make(map[string]struct{})
}

func keys(m map[string]struct{}) []string {
	if len(m) == 0 {
		return nil // omitted from the wire payload, not an empty array — see Payload's doc
	}
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}

var _ Counters = (*InMemoryCounters)(nil)
