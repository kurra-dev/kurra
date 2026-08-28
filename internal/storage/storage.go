// Package storage is the blob storage abstraction that backs cached
// artifacts.
package storage

import (
	"context"
	"io"
	"time"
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

// Presigner is implemented by storage.Store backends that can mint a
// time-limited, pre-authenticated URL for a key instead of streaming
// bytes through cachegate itself — e.g. S3's presigned GET/PUT. Optional:
// callers feature-detect it via a type assertion (see
// cache.Gateway.PresignGet/PresignPut and internal/api/oci.go) rather
// than it being part of Store itself, so storage/localfs — which has no
// meaningful notion of a signed URL — stays a fully valid, unmodified
// Store. See the architecture doc.
type Presigner interface {
	// PresignGet returns a URL a client can GET key from directly within
	// ttl, bypassing cachegate for the transfer. Does not check whether
	// key exists — callers that need that guarantee (see
	// cache.Gateway.PresignGet) check separately.
	PresignGet(ctx context.Context, key string, ttl time.Duration) (string, error)

	// PresignPut returns a URL a client can PUT key's bytes to directly
	// within ttl, bypassing cachegate for the upload. If sha256Hex is
	// non-empty, the backend binds the presigned request to that exact
	// content checksum where it can — storage/s3 passes it through as
	// the request's checksum, which S3 enforces server-side and rejects
	// the upload if the actual bytes don't match. This is the only way
	// to get real upload-integrity verification on a direct-to-bucket
	// upload without cachegate reading the bytes back, which would erase
	// the whole point of presigning (avoiding that egress). Pass "" when
	// the digest isn't known ahead of time.
	PresignPut(ctx context.Context, key string, ttl time.Duration, sha256Hex string) (string, error)
}

// ErrNotFound is returned by Get when the requested key has not been cached.
var ErrNotFound = errNotFound{}

type errNotFound struct{}

func (errNotFound) Error() string { return "storage: key not found" }
