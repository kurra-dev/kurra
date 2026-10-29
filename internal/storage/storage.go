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
// time-limited, pre-authenticated GET URL for a key, so a client downloads
// the bytes from storage instead of through kurra. Optional: callers
// feature-detect it with PresignerOf, so a backend with no notion of a
// signed URL stays a valid Store. It is the only thing the delivery decision
// asks of a backend, so another object store needs only its own Presigner.
type Presigner interface {
	// PresignGet returns a URL a client can GET key from directly. It does
	// not check that key exists; callers that need that check separately.
	PresignGet(ctx context.Context, key string, opts PresignOptions) (Presigned, error)
}

// ConditionalPresigner is a Presigner whose configuration decides whether it
// presigns at all, such as an S3 bucket with no public endpoint.
type ConditionalPresigner interface {
	Presigner
	CanPresign() bool
}

// PresignerOf returns s's Presigner when s can presign, so a
// ConditionalPresigner that says no is served like a backend with no
// Presigner.
func PresignerOf(s Store) (Presigner, bool) {
	p, ok := s.(Presigner)
	if !ok {
		return nil, false
	}
	if c, ok := p.(ConditionalPresigner); ok && !c.CanPresign() {
		return nil, false
	}
	return p, true
}

// PresignOptions shape a presigned GET.
type PresignOptions struct {
	// TTL is how long the URL should stay valid; <= 0 means the backend's
	// default. The backend may shorten it (see Presigned.ExpiresAt).
	TTL time.Duration
	// ResponseContentType and ResponseContentDisposition, when set, are
	// signed into the URL so storage answers with these headers whatever the
	// object was stored with.
	ResponseContentType        string
	ResponseContentDisposition string
}

// Presigned is a presigned URL. URL is a bearer credential: log Host, never
// URL.
type Presigned struct {
	URL string
	// ExpiresAt is when the URL stops working: the requested TTL, or earlier
	// when the credentials that signed it expire first.
	ExpiresAt time.Time
	// Host is the host the URL was signed for (the public endpoint when one
	// is configured).
	Host string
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

// RangeGetter is an optional Store extension (feature-detected like
// Presigner) that opens key from offset to its end, so a Range request
// reads only the bytes it needs. Absent keys return ErrNotFound.
type RangeGetter interface {
	GetRange(ctx context.Context, key string, offset int64) (io.ReadCloser, error)
}

// ObjectInfo is a stored object's metadata; ETag and LastModified may be empty when a backend has none.
type ObjectInfo struct {
	Size         int64
	ETag         string
	LastModified time.Time
}

// InfoReader is implemented by an object body whose store learned the object's metadata with the read (an S3 GetObject
// carries it), so a caller that wants it needs no second request. Size is the object's, and 0 when the read did not say.
type InfoReader interface {
	ObjectInfo() ObjectInfo
}

// InfoOf is the metadata the store returned with body, if it did.
func InfoOf(body io.ReadCloser) (ObjectInfo, bool) {
	if r, ok := body.(InfoReader); ok {
		return r.ObjectInfo(), true
	}
	return ObjectInfo{}, false
}

// InfoBody is a body that carries the metadata its store returned with it; use it to implement InfoReader.
type InfoBody struct {
	io.ReadCloser
	Info ObjectInfo
}

// ObjectInfo implements InfoReader.
func (b InfoBody) ObjectInfo() ObjectInfo { return b.Info }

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
