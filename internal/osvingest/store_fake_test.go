package osvingest

import (
	"context"
	"database/sql"
	"sync"

	"github.com/kurra-dev/kurra/internal/osv"
)

// fakeStore is an in-memory osv.Store double for this package's unit
// tests — no real database or River harness needed, same posture
// internal/advisory's sweep_test.go uses against a fake catalog.Reader.
// Safe for concurrent use (bootstrap/delta both upsert concurrently).
type fakeStore struct {
	mu         sync.Mutex
	upserted   []osv.Vulnerability
	syncStates map[string]osv.SyncState
	upsertErr  error
	batches    []int // size of each UpsertBatch call
}

func newFakeStore() *fakeStore {
	return &fakeStore{syncStates: make(map[string]osv.SyncState)}
}

func (s *fakeStore) Upsert(_ context.Context, v osv.Vulnerability) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.upsertErr != nil {
		return s.upsertErr
	}
	s.upserted = append(s.upserted, v)
	return nil
}

func (s *fakeStore) UpsertBatch(ctx context.Context, vs []osv.Vulnerability) error {
	s.mu.Lock()
	s.batches = append(s.batches, len(vs))
	s.mu.Unlock()
	for _, v := range vs {
		if err := s.Upsert(ctx, v); err != nil {
			return err
		}
	}
	return nil
}

func (s *fakeStore) AliasesByID(_ context.Context, ids []string) (map[string][]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make(map[string][]string)
	for _, v := range s.upserted {
		for _, id := range ids {
			if v.ID == id && v.Withdrawn.IsZero() {
				out[id] = v.Aliases
			}
		}
	}
	return out, nil
}

func (s *fakeStore) EnableEcosystem(_ context.Context, osvEcosystem, kurraEcosystem string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	state := s.syncStates[osvEcosystem]
	if state.Enabled {
		return false, nil
	}
	state.Enabled = true
	state.KurraEcosystem = kurraEcosystem
	s.syncStates[osvEcosystem] = state
	return true, nil
}

func (s *fakeStore) DisableEcosystem(_ context.Context, osvEcosystem string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	state, ok := s.syncStates[osvEcosystem]
	if !ok || !state.Enabled {
		return false, nil
	}
	state.Enabled = false
	s.syncStates[osvEcosystem] = state
	return true, nil
}

func (s *fakeStore) RecordSync(_ context.Context, osvEcosystem string, p osv.SyncProgress) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	state, ok := s.syncStates[osvEcosystem]
	if !ok {
		return sql.ErrNoRows
	}
	if p.LastFullSyncAt != nil && p.LastFullSyncAt.After(state.LastFullSyncAt) {
		state.LastFullSyncAt = *p.LastFullSyncAt
	}
	if p.LastDeltaSyncAt != nil && p.LastDeltaSyncAt.After(state.LastDeltaSyncAt) {
		state.LastDeltaSyncAt = *p.LastDeltaSyncAt
	}
	if p.ModifiedCursor != nil && p.ModifiedCursor.After(state.ModifiedCursor) {
		state.ModifiedCursor = *p.ModifiedCursor
	}
	if p.LastCheckedAt != nil && p.LastCheckedAt.After(state.LastCheckedAt) {
		state.LastCheckedAt = *p.LastCheckedAt
	}
	if p.BootstrapAttemptedAt != nil {
		state.BootstrapAttemptedAt = *p.BootstrapAttemptedAt
	}
	if p.BootstrapFailures != nil {
		state.BootstrapFailures = *p.BootstrapFailures
	}
	s.syncStates[osvEcosystem] = state
	return nil
}

func (s *fakeStore) FindAffecting(_ context.Context, _, _ string) ([]osv.AffectedRecord, error) {
	return nil, nil
}

func (s *fakeStore) GetSyncState(_ context.Context, osvEcosystem string) (osv.SyncState, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	state, ok := s.syncStates[osvEcosystem]
	return state, ok, nil
}

func (s *fakeStore) SetSyncState(_ context.Context, osvEcosystem string, state osv.SyncState) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.syncStates[osvEcosystem] = state
	return nil
}

func (s *fakeStore) ListEnabledEcosystems(_ context.Context) ([]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []string
	for eco, state := range s.syncStates {
		if state.Enabled {
			out = append(out, eco)
		}
	}
	return out, nil
}

func (s *fakeStore) upsertedIDs() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	ids := make([]string, len(s.upserted))
	for i, v := range s.upserted {
		ids[i] = v.ID
	}
	return ids
}

var _ osv.Store = (*fakeStore)(nil)
