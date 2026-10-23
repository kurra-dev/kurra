// Package usagetest is a fake, recording usage.Store for tests. It is test
// support, imported only from _test files, so it is never linked into a kurra
// binary.
package usagetest

import (
	"context"
	"sync"

	"github.com/kurra-dev/kurra/internal/usage"
)

// Metered is one usage record: what was metered, under which ecosystem, and
// whether it was a redirect to storage (Bytes is then the object's size).
type Metered struct {
	Ecosystem  string
	Bytes      int64
	Redirected bool
}

// Store is a usage.Store that records every request and redirect. The zero
// value is ready to use and safe for concurrent use. A test that does not
// look at the records can ignore them.
type Store struct {
	mu    sync.Mutex
	calls []Metered
}

var (
	_ usage.Store            = (*Store)(nil)
	_ usage.RedirectRecorder = (*Store)(nil)
)

// RecordRequest implements usage.Recorder.
func (s *Store) RecordRequest(_ context.Context, _, ecosystem string, bytes int64, _ bool) error {
	s.add(Metered{Ecosystem: ecosystem, Bytes: bytes})
	return nil
}

// RecordRedirect implements usage.RedirectRecorder.
func (s *Store) RecordRedirect(_ context.Context, _, ecosystem string, bytes int64, _ bool) error {
	s.add(Metered{Ecosystem: ecosystem, Bytes: bytes, Redirected: true})
	return nil
}

// TenantUsage implements usage.Reader and reports no usage.
func (s *Store) TenantUsage(context.Context, string) ([]usage.Counters, error) { return nil, nil }

func (s *Store) add(m Metered) {
	s.mu.Lock()
	s.calls = append(s.calls, m)
	s.mu.Unlock()
}

// Calls returns the records so far, oldest first.
func (s *Store) Calls() []Metered {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]Metered(nil), s.calls...)
}

// Reset forgets the records so far.
func (s *Store) Reset() {
	s.mu.Lock()
	s.calls = nil
	s.mu.Unlock()
}
