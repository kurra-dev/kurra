// Package memstore is an in-memory implementation of storage.Store, used
// only as a test double — kurra's real deployments always use
// storage/s3. It exists so tests exercising the Store interface don't
// need a real S3-compatible endpoint (or the disk) just to stand one up.
package memstore

import (
	"bytes"
	"context"
	"io"
	"sync"

	"github.com/kurra-dev/kurra/internal/storage"
)

// Store holds blobs in memory, keyed exactly as given — no path
// normalization or on-disk representation to reason about.
type Store struct {
	mu   sync.Mutex
	data map[string][]byte
}

// New returns an empty Store.
func New() *Store {
	return &Store{data: make(map[string][]byte)}
}

// Put implements storage.Store.
func (s *Store) Put(ctx context.Context, key string, r io.Reader) (int64, error) {
	b, err := io.ReadAll(r)
	if err != nil {
		return 0, err
	}
	s.mu.Lock()
	s.data[key] = b
	s.mu.Unlock()
	return int64(len(b)), nil
}

// Get implements storage.Store.
func (s *Store) Get(ctx context.Context, key string) (io.ReadCloser, error) {
	s.mu.Lock()
	b, ok := s.data[key]
	s.mu.Unlock()
	if !ok {
		return nil, storage.ErrNotFound
	}
	return io.NopCloser(bytes.NewReader(b)), nil
}

// Exists implements storage.Store.
func (s *Store) Exists(ctx context.Context, key string) (bool, error) {
	s.mu.Lock()
	_, ok := s.data[key]
	s.mu.Unlock()
	return ok, nil
}

// Delete implements storage.Store.
func (s *Store) Delete(ctx context.Context, key string) error {
	s.mu.Lock()
	delete(s.data, key)
	s.mu.Unlock()
	return nil
}

var _ storage.Store = (*Store)(nil)
