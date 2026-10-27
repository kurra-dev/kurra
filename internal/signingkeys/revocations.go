package signingkeys

import (
	"context"
	"errors"
	"sync"
	"time"
)

const maxRevocationEntries = 10000

// Revocations is a Store that also says when a registry last had a key
// revoked, from a short-lived memory of its key list. Revoking through it
// forgets the registry at once, so the replica that revokes sees it
// immediately and every other replica within the TTL.
type Revocations struct {
	Store
	ttl time.Duration

	// Now defaults to time.Now.
	Now func() time.Time

	mu   sync.Mutex
	seen map[string]revocationEntry
}

type revocationEntry struct {
	last    time.Time
	expires time.Time
}

// NewRevocations wraps store; ttl is how long an answer is kept.
func NewRevocations(store Store, ttl time.Duration) *Revocations {
	return &Revocations{Store: store, ttl: ttl, seen: make(map[string]revocationEntry)}
}

func (r *Revocations) now() time.Time {
	if r.Now != nil {
		return r.Now()
	}
	return time.Now()
}

func revocationKey(tenantID, registryID string) string { return tenantID + "\x00" + registryID }

// Revoke revokes the key and forgets what is remembered of its registry.
func (r *Revocations) Revoke(ctx context.Context, tenantID, registryID, id string) (Key, error) {
	k, err := r.Store.Revoke(ctx, tenantID, registryID, id)
	r.mu.Lock()
	delete(r.seen, revocationKey(tenantID, registryID))
	r.mu.Unlock()
	return k, err
}

// LastRevoked is when the registry last had a key revoked, and the zero time
// when none was or the registry is not the tenant's.
func (r *Revocations) LastRevoked(ctx context.Context, tenantID, registryID string) (time.Time, error) {
	key := revocationKey(tenantID, registryID)
	r.mu.Lock()
	e, ok := r.seen[key]
	r.mu.Unlock()
	if ok && r.now().Before(e.expires) {
		return e.last, nil
	}

	keys, err := r.List(ctx, tenantID, registryID)
	if err != nil && !errors.Is(err, ErrNotFound) {
		return time.Time{}, err
	}
	var last time.Time
	for _, k := range keys {
		if k.RevokedAt != nil && k.RevokedAt.After(last) {
			last = *k.RevokedAt
		}
	}

	r.mu.Lock()
	if len(r.seen) >= maxRevocationEntries {
		clear(r.seen)
	}
	r.seen[key] = revocationEntry{last: last, expires: r.now().Add(r.ttl)}
	r.mu.Unlock()
	return last, nil
}
