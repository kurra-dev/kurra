// Package authtest is a fake, in-memory auth.TokenStore for tests: a fixed
// map of plaintext tokens to principals. It is test support, imported only
// from _test files, so it is never linked into a kurra binary.
package authtest

import (
	"context"
	"maps"
	"sync"
	"time"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

// TokenStore resolves a presented plaintext token to the principal it was
// registered with, and ErrInvalidToken for any other. It mints, revokes and
// lists nothing: CreateToken returns a zero Token, RevokeToken succeeds,
// ListTokens is empty and LastUsedForUsers reports no activity. It implements
// none of the optional token interfaces (auth.TokenCounter,
// auth.ScopedTokenCreator, auth.TokenExpirer). The zero value is an empty
// store and is safe for concurrent use.
type TokenStore struct {
	mu         sync.RWMutex
	principals map[string]auth.Principal
}

var _ auth.TokenStore = (*TokenStore)(nil)

// NewTokenStore returns a store that accepts exactly the tokens in
// principals. The map is copied; later changes go through Set.
func NewTokenStore(principals map[string]auth.Principal) *TokenStore {
	return &TokenStore{principals: maps.Clone(principals)}
}

// Set registers plaintext as a valid token for p, replacing any earlier
// registration.
func (s *TokenStore) Set(plaintext string, p auth.Principal) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.principals == nil {
		s.principals = map[string]auth.Principal{}
	}
	s.principals[plaintext] = p
}

// Principals returns a copy of the registered tokens, for a test that adjusts
// every principal (for example to point them at a real tenant).
func (s *TokenStore) Principals() map[string]auth.Principal {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return maps.Clone(s.principals)
}

// VerifyToken implements auth.TokenStore.
func (s *TokenStore) VerifyToken(_ context.Context, plaintext string) (auth.Principal, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	p, ok := s.principals[plaintext]
	if !ok {
		return auth.Principal{}, auth.ErrInvalidToken
	}
	return p, nil
}

// CreateToken implements auth.TokenStore and mints nothing.
func (s *TokenStore) CreateToken(context.Context, string, string, tenancy.Role, string) (auth.Token, error) {
	return auth.Token{}, nil
}

// RevokeToken implements auth.TokenStore and revokes nothing.
func (s *TokenStore) RevokeToken(context.Context, string, string) error { return nil }

// ListTokens implements auth.TokenStore and lists nothing.
func (s *TokenStore) ListTokens(context.Context, string, auth.TokenListFilter) (auth.TokenPage, error) {
	return auth.TokenPage{}, nil
}

// LastUsedForUsers implements auth.TokenStore and reports no activity.
func (s *TokenStore) LastUsedForUsers(context.Context, string, []string) (map[string]time.Time, error) {
	return nil, nil
}
