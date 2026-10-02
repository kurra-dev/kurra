// Package storage is the blob storage abstraction that backs cached
// artifacts.
package storage

import (
	"context"
	"errors"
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
// bytes through kurra itself — e.g. S3's presigned GET/PUT. Optional:
// callers feature-detect it via a type assertion (see
// cache.Gateway.PresignGet/PresignPut and internal/api/oci.go) rather
// than it being part of Store itself, so a Store with no meaningful
// notion of a signed URL stays a fully valid, unmodified Store. See
// the architecture doc.
type Presigner interface {
	// PresignGet returns a URL a client can GET key from directly within
	// ttl, bypassing kurra for the transfer. Does not check whether
	// key exists — callers that need that guarantee (see
	// cache.Gateway.PresignGet) check separately.
	PresignGet(ctx context.Context, key string, ttl time.Duration) (string, error)

	// PresignPut returns a URL a client can PUT key's bytes to directly
	// within ttl, bypassing kurra for the upload. If sha256Hex is
	// non-empty, the backend binds the presigned request to that exact
	// content checksum where it can — storage/s3 passes it through as
	// the request's checksum, which S3 enforces server-side and rejects
	// the upload if the actual bytes don't match. This is the only way
	// to get real upload-integrity verification on a direct-to-bucket
	// upload without kurra reading the bytes back, which would erase
	// the whole point of presigning (avoiding that egress). Pass "" when
	// the digest isn't known ahead of time.
	PresignPut(ctx context.Context, key string, ttl time.Duration, sha256Hex string) (string, error)
}

// BucketChecker is implemented by storage.Store backends that can verify
// the backing bucket itself is reachable, independent of any particular
// key — e.g. S3's HeadBucket. Optional, feature-detected via a type
// assertion, same posture as Presigner: a Store with no separate notion
// of "the bucket" (vs. a key within it) stays a fully valid Store.
//
// This exists because Store.Exists alone can't reliably tell "bucket
// missing" apart from "key missing": real AWS S3 returns the exact same
// generic 404 "NotFound" for a HeadObject against a nonexistent key OR a
// nonexistent bucket (a HEAD response carries no body to disambiguate,
// unlike PutObject's typed NoSuchBucket) — an S3-compatible backend need
// not share that specific quirk (rustfs, for one, errors differently for
// a HeadObject against a missing bucket), but nothing guarantees it will
// error at all. A connectivity check built only on Store.Exists(probeKey)
// can therefore report success even when the bucket itself doesn't exist
// — confirmed live against real AWS S3: "Test connection" succeeded, then
// the very next real PutObject failed with NoSuchBucket. HeadBucket has
// no such ambiguity on any backend: it names no key, so any error from it
// means the bucket itself is the problem.
type BucketChecker interface {
	// BucketExists returns nil only if the bucket is reachable at all —
	// any error (including a generic 404) means the bucket configuration
	// itself is broken, not that some particular key is merely absent.
	BucketExists(ctx context.Context) error
}

// ObjectInfo is a stored object's metadata; ETag and LastModified may be empty when a backend has none.
type ObjectInfo struct {
	Size         int64
	ETag         string
	LastModified time.Time
}

// Stater is an optional Store extension (feature-detected like Presigner) that reads key's metadata without its body; absent keys return ErrNotFound.
type Stater interface {
	Stat(ctx context.Context, key string) (ObjectInfo, error)
}

// ListedObject is one key under a listed prefix.
type ListedObject struct {
	Key string
	ObjectInfo
}

// PrefixPage is one page of ListPrefix results, in ascending key order.
// NextCursor is empty on the last page.
type PrefixPage struct {
	Objects    []ListedObject
	NextCursor string
}

// ErrEmptyPrefix is returned by ListPrefix and DeletePrefix for an empty
// prefix, so a bug in a caller can never address a whole bucket.
var ErrEmptyPrefix = errors.New("storage: empty prefix")

// PrefixStore is an optional Store extension (feature-detected like Stater)
// for operating on every key that starts with a prefix, e.g. all of one
// registry's objects. Prefixes match raw key bytes: callers include the
// trailing "/" when they mean a directory.
type PrefixStore interface {
	// ListPrefix returns up to limit keys under prefix (<= 0 means a
	// backend default), starting after cursor ("" for the first page; pass
	// the previous page's NextCursor to continue).
	ListPrefix(ctx context.Context, prefix, cursor string, limit int) (PrefixPage, error)

	// DeletePrefix removes every key under prefix and returns how many it
	// removed. An empty prefix result is not an error. Not atomic: on error
	// some keys may already be gone, and calling it again finishes the job.
	DeletePrefix(ctx context.Context, prefix string) (int, error)
}

// ErrNotFound is returned by Get when the requested key has not been cached.
var ErrNotFound = errNotFound{}

type errNotFound struct{}

func (errNotFound) Error() string { return "storage: key not found" }
