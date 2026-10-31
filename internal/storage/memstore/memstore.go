// Package memstore is an in-memory implementation of storage.Store, used
// only as a test double — kurra's real deployments always use
// storage/s3. It exists so tests exercising the Store interface don't
// need a real S3-compatible endpoint (or the disk) just to stand one up.
package memstore

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/kurra-dev/kurra/internal/storage"
)

// Store holds blobs in memory, keyed exactly as given — no path
// normalization or on-disk representation to reason about.
type Store struct {
	mu   sync.Mutex
	data map[string][]byte
	mod  map[string]time.Time
}

// New returns an empty Store.
func New() *Store {
	return &Store{data: make(map[string][]byte), mod: make(map[string]time.Time)}
}

// Put implements storage.Store.
func (s *Store) Put(ctx context.Context, key string, r io.Reader) (int64, error) {
	b, err := io.ReadAll(r)
	if err != nil {
		return 0, err
	}
	s.mu.Lock()
	s.data[key] = b
	s.mod[key] = time.Now()
	s.mu.Unlock()
	return int64(len(b)), nil
}

// Get implements storage.Store. The body carries the object's metadata (storage.InfoReader).
func (s *Store) Get(ctx context.Context, key string) (io.ReadCloser, error) {
	s.mu.Lock()
	b, ok := s.data[key]
	mod := s.mod[key]
	s.mu.Unlock()
	if !ok {
		return nil, storage.ErrNotFound
	}
	return storage.InfoBody{ReadCloser: io.NopCloser(bytes.NewReader(b)), Info: storage.ObjectInfo{Size: int64(len(b)), LastModified: mod}}, nil
}

// GetRange implements storage.RangeGetter.
func (s *Store) GetRange(ctx context.Context, key string, offset int64) (io.ReadCloser, error) {
	s.mu.Lock()
	b, ok := s.data[key]
	mod := s.mod[key]
	s.mu.Unlock()
	if !ok {
		return nil, storage.ErrNotFound
	}
	offset = min(max(offset, 0), int64(len(b)))
	return storage.InfoBody{ReadCloser: io.NopCloser(bytes.NewReader(b[offset:])), Info: storage.ObjectInfo{Size: int64(len(b)), LastModified: mod}}, nil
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
	delete(s.mod, key)
	s.mu.Unlock()
	return nil
}

// Copy implements storage.Copier.
func (s *Store) Copy(ctx context.Context, src, dst string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	b, ok := s.data[src]
	if !ok {
		return storage.ErrNotFound
	}
	s.data[dst] = b
	s.mod[dst] = time.Now()
	return nil
}

// Len returns the number of stored objects, for tests asserting that
// nothing was written.
func (s *Store) Len() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.data)
}

// Stat implements storage.Stater; the ETag is the content's quoted SHA-256.
func (s *Store) Stat(ctx context.Context, key string) (storage.ObjectInfo, error) {
	s.mu.Lock()
	b, ok := s.data[key]
	mod := s.mod[key]
	s.mu.Unlock()
	if !ok {
		return storage.ObjectInfo{}, storage.ErrNotFound
	}
	sum := sha256.Sum256(b)
	return storage.ObjectInfo{Size: int64(len(b)), ETag: `"` + hex.EncodeToString(sum[:]) + `"`, LastModified: mod}, nil
}

// ListPrefix implements storage.PrefixStore. The cursor is the last key of
// the previous page.
func (s *Store) ListPrefix(ctx context.Context, prefix, cursor string, limit int) (storage.PrefixPage, error) {
	if prefix == "" {
		return storage.PrefixPage{}, storage.ErrEmptyPrefix
	}
	if limit <= 0 {
		limit = 1000
	}
	s.mu.Lock()
	keys := make([]string, 0)
	for k := range s.data {
		if strings.HasPrefix(k, prefix) && k > cursor {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	var page storage.PrefixPage
	if len(keys) > limit {
		keys = keys[:limit]
		page.NextCursor = keys[len(keys)-1]
	}
	for _, k := range keys {
		page.Objects = append(page.Objects, storage.ListedObject{
			Key:        k,
			ObjectInfo: storage.ObjectInfo{Size: int64(len(s.data[k])), LastModified: s.mod[k]},
		})
	}
	s.mu.Unlock()
	return page, nil
}

// DeletePrefix implements storage.PrefixStore.
func (s *Store) DeletePrefix(ctx context.Context, prefix string) (int, error) {
	if prefix == "" {
		return 0, storage.ErrEmptyPrefix
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for k := range s.data {
		if strings.HasPrefix(k, prefix) {
			delete(s.data, k)
			delete(s.mod, k)
			n++
		}
	}
	return n, nil
}

var (
	_ storage.Store       = (*Store)(nil)
	_ storage.Stater      = (*Store)(nil)
	_ storage.Copier      = (*Store)(nil)
	_ storage.PrefixStore = (*Store)(nil)
	_ storage.RangeGetter = (*Store)(nil)
	_ storage.Committer   = (*Store)(nil)
)
