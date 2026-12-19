// Package ociregistry is an HTTP-agnostic OCI Distribution Spec v1.1 engine
// for hosted registries: blob uploads, manifests, tags and referrers over
// bucket storage, with metadata in a MetaStore. internal/ociwire translates
// it to HTTP.
//
// Blobs are content-addressed and shared by every repository of one registry:
// a digest is stored once, and each repository that pushed or mounted it holds
// a link. Repositories and tags never become object keys.
package ociregistry

import (
	"context"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/google/uuid"
)

// Defaults for Config limits.
const (
	DefaultMaxBlobBytes     int64 = 50 << 30
	DefaultMaxManifestBytes int64 = 4 << 20
	DefaultUploadTTL              = 24 * time.Hour
	DefaultLeaseTTL               = 15 * time.Minute
	// DefaultGCGrace is how long an unreferenced blob is kept before garbage
	// collection may delete it.
	DefaultGCGrace = 24 * time.Hour

	// DefaultTagPage is the page size of a tag listing without n; MaxTagPage
	// caps n.
	DefaultTagPage = 1000
	MaxTagPage     = 10000

	// ReferrersPage is how many referrers one response lists at most; a
	// Link header leads to the rest.
	ReferrersPage = 1000
)

// Config wires an Engine to one hosted registry.
type Config struct {
	TenantID   string
	RegistryID string
	Meta       MetaStore
	Blobs      BlobStore

	// Limits; zero values take the defaults above.
	MaxBlobBytes     int64
	MaxManifestBytes int64
	UploadTTL        time.Duration // idle time after which an upload session expires
	LeaseTTL         time.Duration // how long one chunk request may hold a session
	// GCGrace is how long a blob link or blob nothing refers to is kept; a
	// read of a blob restarts it once a quarter of it has passed.
	GCGrace time.Duration

	// Gate, when set, adds rules to manifest pushes and hears of removals.
	Gate ManifestGate
	// TagDeleteRemoves makes a DELETE of a tag remove the manifest the tag
	// points at, as deleting its digest does, instead of removing only the
	// tag. For registries whose protocol has no other way to remove.
	TagDeleteRemoves bool
	// NoDigestTombstones makes the removals the engine makes write no digest
	// tombstone, for a registry that keeps its own record of what was removed
	// under another key (a Helm chart version, whose manifest digest changes
	// with every push of the same chart) and whose Gate refuses to publish it
	// again.
	NoDigestTombstones bool
	// TagsChanged, when set, hears that the tags of repo changed through the
	// engine: a manifest was pushed under a tag, a tag was deleted, or
	// manifests were removed or restored. tag names the one tag that changed,
	// or is empty when any of the repository's tags may have. Housekeeping
	// that only removes untagged manifests does not call it.
	TagsChanged func(ctx context.Context, repo, tag string)
	// TagPushed, when set, hears of a manifest stored under a tag, after it and
	// the tag are stored. A manifest pushed by digest is not reported.
	TagPushed func(ctx context.Context, repo, tag, digest, mediaType string)

	// Now and NewID exist for tests.
	Now   func() time.Time
	NewID func() string
}

// Engine serves one registry. It is cheap to build per request.
type Engine struct {
	scope Scope
	meta  MetaStore
	blobs BlobStore
	cfg   Config
}

// New validates cfg and returns the registry's engine.
func New(cfg Config) (*Engine, error) {
	if cfg.TenantID == "" || cfg.RegistryID == "" {
		return nil, errors.New("ociregistry: tenant and registry ids are required")
	}
	if cfg.Meta == nil || cfg.Blobs == nil {
		return nil, errors.New("ociregistry: meta and blob stores are required")
	}
	if cfg.MaxBlobBytes <= 0 {
		cfg.MaxBlobBytes = DefaultMaxBlobBytes
	}
	if cfg.MaxManifestBytes <= 0 {
		cfg.MaxManifestBytes = DefaultMaxManifestBytes
	}
	if cfg.UploadTTL <= 0 {
		cfg.UploadTTL = DefaultUploadTTL
	}
	if cfg.LeaseTTL <= 0 {
		cfg.LeaseTTL = DefaultLeaseTTL
	}
	if cfg.GCGrace <= 0 {
		cfg.GCGrace = DefaultGCGrace
	}
	if cfg.Now == nil {
		cfg.Now = func() time.Time { return time.Now().UTC() }
	}
	if cfg.NewID == nil {
		cfg.NewID = uuid.NewString
	}
	return &Engine{scope: Scope{TenantID: cfg.TenantID, RegistryID: cfg.RegistryID}, meta: cfg.Meta, blobs: cfg.Blobs, cfg: cfg}, nil
}

// MaxManifestBytes is the largest manifest the engine accepts, for callers
// that bound the request body before handing it over.
func (e *Engine) MaxManifestBytes() int64 { return e.cfg.MaxManifestBytes }

func (e *Engine) blobKey(id string) string { return e.cfg.RegistryID + "/oci/blobs/" + id }

// manifestKey is a fresh object key for a push of the manifest. Keys are
// never reused, so deleting the object of a purged manifest cannot remove
// the bytes a later push of the same digest wrote.
func (e *Engine) manifestKey(digest string) string {
	return e.cfg.RegistryID + "/oci/manifests/" + digest[len("sha256:"):] + "-" + e.cfg.NewID()
}

type actorKey struct{}

// WithActor returns ctx carrying the identity recorded on removals the
// engine makes for a client's DELETE request.
func WithActor(ctx context.Context, actor string) context.Context {
	return context.WithValue(ctx, actorKey{}, actor)
}

// ActorFrom returns the identity WithActor put in ctx.
func ActorFrom(ctx context.Context) string { return actorFrom(ctx) }

func actorFrom(ctx context.Context) string {
	a, _ := ctx.Value(actorKey{}).(string)
	return a
}

// newChunkKey is where one attempt to write an upload's n-th chunk stores it.
// No other attempt is given the same key, so a request that lost its lease can
// only write to and delete its own object. The first chunk lives among the
// blobs so a single-chunk upload becomes its blob without a copy.
func (e *Engine) newChunkKey(uploadID string, n int) string {
	id := e.cfg.NewID()
	if n == 0 {
		return e.blobKey(id)
	}
	return fmt.Sprintf("%s/oci/uploads/%s/%s", e.cfg.RegistryID, uploadID, id)
}

// chunkKeys are the objects of an upload's committed chunks, in order.
func (e *Engine) chunkKeys(u Upload) []string {
	if u.ChunkKeys != nil {
		return u.ChunkKeys
	}
	keys := make([]string, u.Chunks)
	for i := range keys {
		keys[i] = e.derivedChunkKey(u.ID, i)
	}
	return keys
}

// derivedChunkKey is where versions before ChunkKeys stored an upload's n-th
// chunk.
func (e *Engine) derivedChunkKey(uploadID string, n int) string {
	if n == 0 {
		return e.blobKey(uploadID)
	}
	return fmt.Sprintf("%s/oci/uploads/%s/%d", e.cfg.RegistryID, uploadID, n)
}

func (e *Engine) checkRepo(repo string) *Error {
	if !ValidName(repo) {
		return errNameInvalid(repo)
	}
	return nil
}

// checkDigest accepts only sha256 digests, with the spec's error for any
// other algorithm.
func checkDigest(digest string) *Error {
	if !ValidDigestSyntax(digest) {
		return errDigestInvalid("invalid digest %q", digest)
	}
	if !ValidDigest(digest) {
		return errDigestInvalid("unsupported digest algorithm in %q: only sha256 is supported", digest)
	}
	return nil
}

// errLimit marks a body that ran past its size bound.
var errLimit = errors.New("ociregistry: body exceeds limit")

// boundedReader reads at most n bytes and then fails with errLimit if the
// source has more.
type boundedReader struct {
	r io.Reader
	n int64
}

func (b *boundedReader) Read(p []byte) (int, error) {
	if b.n < 0 {
		return 0, errLimit
	}
	if int64(len(p)) > b.n+1 {
		p = p[:b.n+1]
	}
	n, err := b.r.Read(p)
	b.n -= int64(n)
	if b.n < 0 {
		return n, errLimit
	}
	return n, err
}
