// Package oauthcode tracks which single-use OAuth authorization codes have
// been redeemed, so a code can be exchanged for one token only.
package oauthcode

import (
	"context"
	"sync"
	"time"
)

// Store records redeemed code nonces.
type Store interface {
	// Consume records nonce until expiresAt and reports whether this call
	// was the first to do so. A nonce seen before returns false. An error
	// means the outcome is unknown; callers must refuse the redemption.
	Consume(ctx context.Context, nonce string, expiresAt time.Time) (bool, error)
}

// Memory is a process-local Store, for tests and single-instance use.
type Memory struct {
	mu       sync.Mutex
	consumed map[string]time.Time
}

// NewMemory returns an empty in-memory Store.
func NewMemory() *Memory { return &Memory{consumed: map[string]time.Time{}} }

// Consume implements Store.
func (m *Memory) Consume(_ context.Context, nonce string, expiresAt time.Time) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	now := time.Now()
	for n, exp := range m.consumed {
		if now.After(exp) {
			delete(m.consumed, n)
		}
	}
	if _, seen := m.consumed[nonce]; seen {
		return false, nil
	}
	m.consumed[nonce] = expiresAt
	return true, nil
}
