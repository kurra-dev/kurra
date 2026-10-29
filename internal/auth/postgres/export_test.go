package postgres

import (
	"context"
	"time"
)

// SetPrincipalClock replaces the clock the principal cache reads.
func (s *Store) SetPrincipalClock(now func() time.Time) { s.principals.now = now }

// SetPrincipalTTL replaces the principal cache's TTL.
func (s *Store) SetPrincipalTTL(ttl time.Duration) { s.principals.ttl = ttl }

// PrincipalEpoch is the principal cache's current epoch.
func (s *Store) PrincipalEpoch() uint64 { return s.principals.epoch.Load() }

// WaitLastUsed waits for every last_used_at write started so far.
func (s *Store) WaitLastUsed() { s.lastUsedWrites.Wait() }

// ChangeOneToken exposes changeOneToken.
func (s *Store) ChangeOneToken(ctx context.Context, write func(ctx context.Context) ([][]byte, error)) error {
	return s.changeOneToken(ctx, write)
}

// WritesIdentityTables exposes the statement classifier.
var WritesIdentityTables = writesIdentityTables
