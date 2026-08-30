// Package registry defines Adapter, the per-ecosystem upstream-fetch
// contract, and Manager, which routes to the right one. See
// the architecture doc for how this fits into the request flow.
package registry

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
)

// maxCacheKeySegment bounds how long CacheKey lets Path stand as its own
// (final) storage-key segment before hashing it down instead. Storage
// backends built on a real filesystem (localfs) use each "/"-separated
// segment of the returned key as one path component, and most filesystems
// cap a single component at 255 bytes — Path is the one field an adapter
// fills in with arbitrary upstream-derived content (a signed token, an
// oddly long filename, ...), so it's the one that needs a safety valve.
// Content-addressed either way; this only ever changes the on-disk name,
// never correctness. See internal/registry/terraform's package doc for
// the case that first hit this (a signed archive token long enough to
// overflow the limit once tenant/project/expiry were packed into it).
const maxCacheKeySegment = 150

// Artifact identifies a single fetchable object within an ecosystem, e.g.
// an npm tarball or a Maven jar.
type Artifact struct {
	// Ecosystem is the adapter name, e.g. "npm", "pypi", "maven".
	Ecosystem string
	// Name is the package name (npm package, PyPI project, Maven
	// groupId:artifactId, ...).
	Name string
	// Version is the package version being requested.
	Version string
	// Path is the remaining upstream-specific path (filename, etc.).
	Path string
	// UpstreamID is empty for every ecosystem but docker/helm, where it's
	// the internal/upstream.Upstream row this artifact was requested
	// against — a tenant can configure more than one OCI upstream, so
	// Ecosystem alone ("docker"/"helm") doesn't uniquely identify which
	// one. Set by internal/api/oci.go from the already-resolved upstream
	// row; used to scope both the cache key (see cache.storageKey) and
	// credential.Store lookups to the right upstream.
	UpstreamID string
}

// CacheKey returns the storage key an Artifact should be cached under.
func (a Artifact) CacheKey() string {
	path := a.Path
	if len(path) > maxCacheKeySegment {
		sum := sha256.Sum256([]byte(path))
		path = hex.EncodeToString(sum[:])
	}
	if a.UpstreamID != "" {
		return fmt.Sprintf("%s/%s/%s/%s/%s", a.Ecosystem, a.UpstreamID, a.Name, a.Version, path)
	}
	return fmt.Sprintf("%s/%s/%s/%s", a.Ecosystem, a.Name, a.Version, path)
}

// Adapter fetches artifacts from a single upstream package ecosystem.
type Adapter interface {
	// Name returns the ecosystem identifier this adapter serves, e.g. "npm".
	Name() string

	// Fetch retrieves an artifact from the upstream registry. Implementations
	// do not consult or populate the cache themselves — that's the caller's
	// job — they only know how to talk to upstream.
	Fetch(ctx context.Context, a Artifact) (io.ReadCloser, error)
}

// Credential is a tenant-supplied outbound auth cachegate attaches to an
// upstream fetch instead of always fetching anonymously — see
// internal/credential. Deliberately generic rather than one shape per
// ecosystem: a tenant's own upstream (e.g. a private registry mirroring
// npm) might expect a different scheme than the public one does, so the
// tenant picks Scheme when configuring the credential rather than cachegate
// assuming "the" convention for that ecosystem.
type Credential struct {
	// Scheme is "bearer", "basic", or "raw" — see ApplyCredential.
	Scheme   string
	Token    string // bearer / raw
	Username string // basic
	Password string // basic
}

// ApplyCredential sets req's Authorization header per cred.Scheme:
// "bearer" → "Bearer <Token>", "basic" → HTTP Basic (Username/Password),
// "raw" → "<Token>" unprefixed (Cargo's own inbound convention — see
// internal/api/cargo.go). An unrecognized Scheme is a no-op, so a
// misconfigured credential degrades to an anonymous fetch rather than
// sending a malformed header.
func ApplyCredential(req *http.Request, cred Credential) {
	switch cred.Scheme {
	case "bearer":
		req.Header.Set("Authorization", "Bearer "+cred.Token)
	case "basic":
		req.SetBasicAuth(cred.Username, cred.Password)
	case "raw":
		req.Header.Set("Authorization", cred.Token)
	}
}

// CredentialedAdapter is implemented by adapters that can attach a
// tenant-supplied Credential to their upstream request instead of
// fetching anonymously. Optional — cache.Gateway falls back to Fetch when
// an adapter doesn't implement this or no credential is configured, so
// existing adapters and tests are unaffected. internal/registry/terraform
// deliberately does not implement this — see its package doc.
type CredentialedAdapter interface {
	Adapter
	FetchWithCredential(ctx context.Context, a Artifact, cred Credential) (io.ReadCloser, error)
}

// MetadataResult is MetadataAdapter.FetchMetadata's return value: either
// upstream's fresh response (StatusCode/Body/ETag) or confirmation that
// nothing changed since the ETag the caller sent (NotModified), in which
// case Body is empty and the caller is expected to reuse whatever body it
// already had cached under that ETag.
type MetadataResult struct {
	// StatusCode is upstream's own response status. Non-200s (a 404 for
	// an unknown package, say) are returned here rather than as an error
	// — cachegate has no opinion on what they should look like beyond
	// relaying them, matching how the metadata proxy handled them before
	// this existed.
	StatusCode int
	Body       []byte
	// ETag is upstream's response ETag, when it sent one. Only
	// meaningful when NotModified is false.
	ETag string
	// NotModified reports a 304: upstream confirmed the document hasn't
	// changed since the etag FetchMetadata was called with. Only ever
	// true when that etag was non-empty.
	NotModified bool
}

// MetadataAdapter is implemented by adapters whose ecosystem also exposes
// a live, mutable metadata document that's proxied rather than cached
// (see the architecture doc's "Metadata is proxied live" decision) — e.g.
// npm's package doc. Unlike Fetch/FetchWithCredential, which back the
// cache-through binary-content path and always return a fresh
// io.ReadCloser, FetchMetadata supports conditional (If-None-Match)
// requests: passing etag lets upstream reply 304 instead of resending a
// body the caller already has. cred is nil for an anonymous fetch, mirroring
// Credential's use elsewhere.
type MetadataAdapter interface {
	Adapter
	FetchMetadata(ctx context.Context, a Artifact, cred *Credential, etag string) (MetadataResult, error)
}

// Manager routes requests to the adapter registered for an ecosystem.
type Manager struct {
	adapters map[string]Adapter
}

// NewManager returns an empty Manager; register adapters with Register.
func NewManager() *Manager {
	return &Manager{adapters: make(map[string]Adapter)}
}

// Register adds an adapter, keyed by its Name().
func (m *Manager) Register(a Adapter) {
	m.adapters[a.Name()] = a
}

// Adapter returns the adapter registered for ecosystem, or false if none is.
func (m *Manager) Adapter(ecosystem string) (Adapter, bool) {
	a, ok := m.adapters[ecosystem]
	return a, ok
}
