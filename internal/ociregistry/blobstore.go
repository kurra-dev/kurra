package ociregistry

import (
	"context"
	"io"

	"github.com/kurra-dev/kurra/internal/storage"
)

// BlobStore is the object storage the engine writes blob, manifest and upload
// chunk bytes to, normally a tenant's bucket.
type BlobStore interface {
	// Put streams r to key and returns the bytes written.
	Put(ctx context.Context, key string, r io.Reader) (int64, error)
	// Get opens length bytes of key from offset; a negative length reads to
	// the end. A missing key returns storage.ErrNotFound.
	Get(ctx context.Context, key string, offset, length int64) (io.ReadCloser, error)
	// Delete removes key; deleting an absent key is not an error.
	Delete(ctx context.Context, key string) error
}

// NewBlobStore adapts a storage.Store. A read from a non-zero offset uses
// the store's ranged read where it has one, else opens the object and skips
// the leading bytes.
func NewBlobStore(s storage.Store) BlobStore { return storeAdapter{s} }

type storeAdapter struct{ storage.Store }

func (a storeAdapter) Get(ctx context.Context, key string, offset, length int64) (io.ReadCloser, error) {
	var (
		rc  io.ReadCloser
		err error
	)
	rg, ranged := a.Store.(storage.RangeGetter)
	if ranged && offset > 0 {
		rc, err = rg.GetRange(ctx, key, offset)
	} else {
		rc, err = a.Store.Get(ctx, key)
	}
	if err != nil {
		return nil, err
	}
	if offset > 0 && !ranged {
		if _, err := io.CopyN(io.Discard, rc, offset); err != nil {
			_ = rc.Close()
			return nil, err
		}
	}
	if length < 0 {
		return rc, nil
	}
	return limited{io.LimitReader(rc, length), rc}, nil
}

type limited struct {
	io.Reader
	io.Closer
}
