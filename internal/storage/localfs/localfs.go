// Package localfs is a filesystem-backed implementation of storage.Store,
// used for local development and as the reference implementation new
// backends (S3, GCS, ...) should match.
package localfs

import (
	"context"
	"io"
	"os"
	"path/filepath"

	"github.com/therealgambo/cachegate/internal/storage"
)

// Store persists blobs as files under Root, mirroring the given key as a
// relative path.
type Store struct {
	Root string
}

// New returns a Store rooted at root, creating the directory if needed.
func New(root string) (*Store, error) {
	if err := os.MkdirAll(root, 0o755); err != nil {
		return nil, err
	}
	return &Store{Root: root}, nil
}

func (s *Store) path(key string) string {
	return filepath.Join(s.Root, filepath.FromSlash(key))
}

// Put implements storage.Store. Writes to a temp file in the same
// directory first, then renames it into place once r has been fully
// copied — so a concurrent Exists/Get for key never observes a
// partially-written file while Put is still in progress (a real
// possibility once a caller can be reading from storage while another
// goroutine is still writing to it — see cache.Gateway's direct fetch
// mode). filepath.Dir(p), not os.TempDir(), so the final rename is same-
// filesystem and therefore atomic.
func (s *Store) Put(ctx context.Context, key string, r io.Reader) (int64, error) {
	p := s.path(key)
	dir := filepath.Dir(p)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return 0, err
	}

	tmp, err := os.CreateTemp(dir, ".tmp-*")
	if err != nil {
		return 0, err
	}
	defer os.Remove(tmp.Name()) // no-op once successfully renamed away

	n, copyErr := io.Copy(tmp, r)
	closeErr := tmp.Close()
	if copyErr != nil {
		return n, copyErr
	}
	if closeErr != nil {
		return n, closeErr
	}
	if err := os.Rename(tmp.Name(), p); err != nil {
		return n, err
	}
	return n, nil
}

// Get implements storage.Store.
func (s *Store) Get(ctx context.Context, key string) (io.ReadCloser, error) {
	f, err := os.Open(s.path(key))
	if os.IsNotExist(err) {
		return nil, storage.ErrNotFound
	}
	return f, err
}

// Exists implements storage.Store.
func (s *Store) Exists(ctx context.Context, key string) (bool, error) {
	_, err := os.Stat(s.path(key))
	if os.IsNotExist(err) {
		return false, nil
	}
	return err == nil, err
}

// Delete implements storage.Store.
func (s *Store) Delete(ctx context.Context, key string) error {
	err := os.Remove(s.path(key))
	if os.IsNotExist(err) {
		return nil
	}
	return err
}

var _ storage.Store = (*Store)(nil)
