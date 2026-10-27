// Package catalogtest is an in-memory catalog for tests of the code that
// records and forgets files: one row per storage key, as the database keeps.
package catalogtest

import (
	"context"
	"maps"
	"sort"
	"strings"
	"sync"

	"github.com/kurra-dev/kurra/internal/registry"
)

// Store records catalog rows and forgets them the way the Postgres store does.
type Store struct {
	mu   sync.Mutex
	rows map[string]registry.Artifact
}

func (s *Store) RecordCache(_ context.Context, _, key string, art registry.Artifact, _ int64, _, _, _ string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.rows == nil {
		s.rows = map[string]registry.Artifact{}
	}
	s.rows[key] = art
	return nil
}

func (s *Store) RecordAccess(context.Context, string) error { return nil }

func (s *Store) ForgetKey(_ context.Context, _, key string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.rows, key)
	return nil
}

func (s *Store) ForgetFile(_ context.Context, _, prefix string, art registry.Artifact) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for k, r := range s.rows {
		if strings.HasPrefix(k, prefix) && r.Ecosystem == art.Ecosystem && r.Name == art.Name && r.Version == art.Version && r.Path == art.Path {
			delete(s.rows, k)
		}
	}
	return nil
}

func (s *Store) ForgetFilesExcept(_ context.Context, _, prefix, ecosystem, name string, keepVersions []string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for k, r := range s.rows {
		if !strings.HasPrefix(k, prefix) || r.Ecosystem != ecosystem || r.Name != name {
			continue
		}
		kept := false
		for _, v := range keepVersions {
			kept = kept || v == r.Version
		}
		if !kept {
			delete(s.rows, k)
		}
	}
	return nil
}

// Listed is the "name@version path" of every row, sorted.
func (s *Store) Listed() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]string, 0, len(s.rows))
	for _, r := range s.rows {
		out = append(out, r.Name+"@"+r.Version+" "+r.Path)
	}
	sort.Strings(out)
	return out
}

// Rows is a copy of the rows by storage key.
func (s *Store) Rows() map[string]registry.Artifact {
	s.mu.Lock()
	defer s.mu.Unlock()
	return maps.Clone(s.rows)
}
