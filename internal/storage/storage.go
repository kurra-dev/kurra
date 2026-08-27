// Package storage defines the blob storage abstraction that backs cached
// artifacts. Ecosystem adapters (internal/registry/*) read and write through
// this interface so the backing implementation — local disk today, an
// object-storage service later — can change without touching proxy logic.
package storage

import (
	"context"
	"io"
)

// Store is a content-addressable-ish blob store keyed by an opaque path
// (typically "<ecosystem>/<package>/<version>/<filename>").
type Store interface {
	// Put writes the contents of r to key, returning the number of bytes
	// written.
	Put(ctx context.Context, key string, r io.Reader) (int64, error)

	// Get opens key for reading. Callers must close the returned
	// io.ReadCloser. Implementations return ErrNotFound when key is absent.
	Get(ctx context.Context, key string) (io.ReadCloser, error)

	// Exists reports whether key is present without opening it.
	Exists(ctx context.Context, key string) (bool, error)

	// Delete removes key. Deleting an absent key is not an error.
	Delete(ctx context.Context, key string) error
}

// ErrNotFound is returned by Get when the requested key has not been cached.
var ErrNotFound = errNotFound{}

type errNotFound struct{}

func (errNotFound) Error() string { return "storage: key not found" }
