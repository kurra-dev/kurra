// Package registry defines Adapter, the per-ecosystem upstream-fetch
// contract. See the architecture doc for how this fits into the request flow.
package registry

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// maxCacheKeySegment bounds how long CacheKey lets Path stand as its own
// (final) storage-key segment before hashing it down instead. A
// filesystem-backed S3-compatible backend (rustfs) stores each
// "/"-separated segment of the returned key as one path component on
// disk, and most filesystems cap a single component at 255 bytes — Path
// is the one field an adapter fills in with arbitrary upstream-derived
// content (a signed token, an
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
	// CatalogVersion and CatalogSource are what the package's own file says
	// (see PackageFacts): recorded on the catalog row without touching the
	// cache key. Not part of CacheKey.
	CatalogVersion, CatalogSource string
	// CatalogLicense is the license the package's own file states (see
	// PackageFacts.License). Not part of CacheKey.
	CatalogLicense string
	// FactsUnreadable is set when the adapter reads facts from the package's
	// own file (see ContentDescriber) and this file's could not be read. A
	// check that needs them cannot be answered from the file name alone.
	FactsUnreadable bool
	// Release is the OSV release a distro mirror serves ("Debian:12"), from
	// its osv_release setting; empty when it has none, and for Alpine, whose
	// path says it. Advisories apply per release. Not part of CacheKey.
	Release string
	// Version is the package version being requested. Empty for
	// ecosystems with no separate version concept: npm/PyPI (the version
	// already lives in Path's filename) and docker/helm (Path carries a
	// manifest/blob digest instead, with no version at all — see
	// internal/api/oci.go). CacheKey omits an empty Version rather than
	// leaving a blank segment.
	Version string
	// Path is the remaining upstream-specific path (filename, etc.).
	Path string
	// UpstreamID is empty for every ecosystem but docker/helm, where it's
	// the id of the mirror registry this artifact was requested against —
	// a tenant can have more than one such mirror, so Ecosystem alone
	// ("docker"/"helm") doesn't uniquely identify which one. Set by
	// internal/api/oci.go from the already-resolved registry; used to scope
	// the cache key (see cache.storageKey) to the right mirror.
	UpstreamID string
	// Platform is a human-readable OS/arch label ("linux_amd64"), set
	// only by an adapter whose own protocol hands it a real, structured
	// OS/arch dimension rather than an opaque Path a human would have to
	// parse to find it — Terraform's provider download route (internal/api/
	// terraform.go's terraformMirrorArchiveHandler, from the route's own
	// {os}/{arch} path params), and a Homebrew bottle, whose platform tags
	// ("arm64_sonoma, arm64_sequoia") the bottle map holds for its digest.
	// Empty for every other ecosystem. Purely descriptive:
	// CacheKey doesn't need it, since Path (the full upstream URL, for
	// Terraform) already makes each platform's row unique on its own —
	// this only exists so a catalog reader doesn't have to guess a
	// platform back out of that URL.
	Platform string
	// ExpectedSHA256 is the hex sha256 the protocol promises for this
	// artifact's bytes (cargo cksum, an OCI digest, ...). When set, the
	// cache gateway refuses to store or serve bytes that don't match and
	// answers cache.ErrIntegrity. Not part of CacheKey.
	ExpectedSHA256 string
	// ExpectedSHA512 is ExpectedSHA256 for a protocol that names a file by
	// its sha512 (apt's by-hash/SHA512 paths). Both may be set.
	ExpectedSHA512 string
	// StorageKey, when set, is the exact object key in the tenant's bucket
	// (the gateway adds no tenant prefix). Hosted registries use it to keep
	// all their objects under the registry's own prefix, so deleting the
	// registry deletes them. Not part of CacheKey.
	StorageKey string
	// RegistryID is the mirror registry this artifact is fetched through.
	// It scopes the cache key, so two mirrors never share an entry, and
	// switches credential lookup to the registry's own credential
	// (UpstreamCredentialID, possibly none) instead of the per-ecosystem
	// one.
	RegistryID string
	// UpstreamCredentialID is the shared upstream credential the registry
	// references. Used only when RegistryID is set; empty fetches
	// anonymously.
	UpstreamCredentialID string
	// UpstreamURL is the base URL of the mirror's upstream, set where a
	// policy check needs to tell a mirror of a public registry from a
	// private one. Not part of CacheKey.
	UpstreamURL string
	// Hosted is set when the file belongs to a hosted registry, not a mirror
	// of a public one: a check that looks a package up by name in a public
	// source has nothing true to say about it. Not part of CacheKey.
	Hosted bool
}

// CacheKey returns the storage key an Artifact should be cached under. A
// literal "//" in an S3 object key changes what a path-style request's
// canonical URI (and therefore its SigV4 signature) covers, which a real
// S3-compatible backend can reject outright — confirmed against both
// minio and rustfs, a HeadObject on such a key 400s instead of the plain
// 404 a merely-uncached key should produce. A plain POSIX path silently
// collapses "//" like a single "/", which is why this went unnoticed
// until a real S3-compatible backend (the dev stack's rustfs) actually
// cached something through it.
//
// Three independent things can produce that "//": an empty Version
// (docker/helm — see its doc) or empty Name (apt's by-hash index files —
// see internal/registry/apt's package doc; there's no "package name" for
// an index file, only a UpstreamID-scoped content hash in Path), both
// handled below by omitting the segment entirely rather than leaving it
// blank; and Path itself already containing one, which happens for
// terraform — its Path is a raw upstream URL (see
// internal/registry/terraform's package doc), and a URL's own "://"
// scheme separator is a "//" before CacheKey ever joins anything.
// collapseSlashes below normalizes that case by collapsing any run of
// "/" in Path down to one, since Path is the only field here an adapter
// fills in with arbitrary upstream-derived content. The empty-Name case
// was caught the same way the original empty-Version one was: found
// live against a real S3-compatible backend (the dev stack's rustfs), not
// by a unit test against a fake store — see
// the apt task list branch 3.
func (a Artifact) CacheKey() string {
	path := collapseSlashes(a.Path)
	if len(path) > maxCacheKeySegment {
		sum := sha256.Sum256([]byte(path))
		path = hex.EncodeToString(sum[:])
	}
	segments := make([]string, 0, 5)
	segments = append(segments, a.Ecosystem)
	if a.UpstreamID != "" {
		segments = append(segments, a.UpstreamID)
	}
	// A mirror that keys its catalog rows by its registry id sets both to
	// the same value; one segment is enough.
	if a.RegistryID != "" && a.RegistryID != a.UpstreamID {
		segments = append(segments, a.RegistryID)
	}
	if a.Name != "" {
		segments = append(segments, a.Name)
	}
	if a.Version != "" {
		segments = append(segments, a.Version)
	}
	segments = append(segments, path)
	return strings.Join(segments, "/")
}

// HasPathTraversalSegment reports whether s contains a ".." path
// segment — CacheKey joins Name/Version/Path with "/" and never strips
// one, so any publish/upload handler that builds an Artifact from
// client-supplied data (a package name, a version string, an uploaded
// archive's own embedded metadata) must reject one here, before
// construction, rather than relying on CacheKey to sanitize it. Mirrors
// the check mavenhosted.HandlePut already applies to its own path
// parameter — every other ecosystem's publish handler should use this same
// one, not its own ad hoc copy.
func HasPathTraversalSegment(s string) bool {
	return strings.Contains(s, "..")
}

// collapseSlashes replaces every run of one or more "/" in s with a
// single "/" — see CacheKey's doc for why Path (the only field it's
// applied to) can contain one.
func collapseSlashes(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	prevSlash := false
	for _, r := range s {
		if r == '/' {
			if prevSlash {
				continue
			}
			prevSlash = true
		} else {
			prevSlash = false
		}
		b.WriteRune(r)
	}
	return b.String()
}

// ErrUpstreamStatus is returned by an adapter's Fetch/FetchWithCredential
// when upstream responds with anything other than 200 OK. Every adapter
// constructs this instead of an opaque fmt.Errorf so a caller can tell a
// bad/expired credential (401/403) apart from upstream being down (5xx)
// or the artifact genuinely not existing (404) — before this existed, all
// three collapsed into the same untyped error string, and from there into
// the same generic 502 with no distinguishing field in either the client
// response or the server log (see internal/api/gateway.go's
// handleFetchError).
type ErrUpstreamStatus struct {
	Artifact   Artifact
	StatusCode int
	// RetryAfter is the response's Retry-After, zero when absent or
	// unparseable. Only consulted for 429/503 (see cache's backoff).
	RetryAfter time.Duration
}

// NewErrUpstreamStatus builds the ErrUpstreamStatus for a non-200 resp,
// capturing its Retry-After.
func NewErrUpstreamStatus(art Artifact, resp *http.Response) *ErrUpstreamStatus {
	return &ErrUpstreamStatus{
		Artifact:   art,
		StatusCode: resp.StatusCode,
		RetryAfter: ParseRetryAfter(resp.Header.Get("Retry-After"), time.Now()),
	}
}

// ParseRetryAfter parses a Retry-After value (delay-seconds or HTTP-date)
// relative to now, returning 0 when absent, invalid or already past.
func ParseRetryAfter(v string, now time.Time) time.Duration {
	v = strings.TrimSpace(v)
	if v == "" {
		return 0
	}
	if secs, err := strconv.ParseInt(v, 10, 64); err == nil {
		if secs <= 0 || secs > math.MaxInt32 {
			return 0
		}
		return time.Duration(secs) * time.Second
	}
	if t, err := http.ParseTime(v); err == nil {
		return max(t.Sub(now), 0)
	}
	return 0
}

func (e *ErrUpstreamStatus) Error() string {
	return fmt.Sprintf("%s: upstream fetch %s: status %d", e.Artifact.Ecosystem, e.Artifact.CacheKey(), e.StatusCode)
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

// Credential is a tenant-supplied outbound auth kurra attaches to an
// upstream fetch instead of always fetching anonymously — see
// internal/credential. Deliberately generic rather than one shape per
// ecosystem: a tenant's own upstream (e.g. a private registry mirroring
// npm) might expect a different scheme than the public one does, so the
// tenant picks Scheme when configuring the credential rather than kurra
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
// existing adapters and tests are unaffected.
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
	// — kurra has no opinion on what they should look like beyond
	// relaying them, matching how the metadata proxy handled them before
	// this existed.
	StatusCode int
	Body       []byte
	// ContentType is upstream's response Content-Type, when it sent one.
	// Only meaningful when NotModified is false — a caller relaying a 304
	// already has the original response's Content-Type from whichever
	// prior fetch it cached the body under. Some ecosystems' live-proxied
	// metadata documents have a caller-known, fixed content type (npm's
	// package doc, pypi's PEP 691 JSON) and just ignore this; others
	// (Maven's maven-metadata.xml, Cargo's sparse-index lines, the Go
	// proxy's @latest/@v/list) only know their content type by relaying
	// whatever upstream actually sent, so this has to survive the trip
	// through cache.Gateway.FetchMetadataLive rather than being dropped.
	ContentType string
	// ETag is upstream's response ETag, when it sent one. Only
	// meaningful when NotModified is false.
	ETag string
	// Link is upstream's Link response header, when it sent one: the next
	// page of a paginated listing. Only meaningful when NotModified is false.
	Link string
	// NotModified reports a 304: upstream confirmed the document hasn't
	// changed since the etag FetchMetadata was called with. Only ever
	// true when that etag was non-empty.
	NotModified bool
	// CacheControl and Age are upstream's Cache-Control and Age response
	// headers, on a 304 too, when it sent them. The gateway serves its copy
	// without asking again for no longer than they allow.
	CacheControl string
	Age          string
	// RevalidateEveryRequest makes the gateway ask the upstream on every
	// request whatever CacheControl says: the document is one of a set a
	// client checks against each other (a Release and the indexes it lists),
	// and copies fetched at different times would not match.
	RevalidateEveryRequest bool
}

// MetadataResultFrom is the MetadataResult of an upstream answer whose body
// has been read into body.
func MetadataResultFrom(resp *http.Response, body []byte) MetadataResult {
	return MetadataResult{
		StatusCode:   resp.StatusCode,
		Body:         body,
		ContentType:  resp.Header.Get("Content-Type"),
		ETag:         resp.Header.Get("ETag"),
		CacheControl: CacheControlHeader(resp.Header),
		Age:          resp.Header.Get("Age"),
	}
}

// NotModifiedResult is the MetadataResult of an upstream 304.
func NotModifiedResult(resp *http.Response) MetadataResult {
	return MetadataResult{
		StatusCode:   http.StatusNotModified,
		NotModified:  true,
		CacheControl: CacheControlHeader(resp.Header),
		Age:          resp.Header.Get("Age"),
	}
}

// CacheControlHeader joins every Cache-Control line of h into one.
func CacheControlHeader(h http.Header) string {
	return strings.Join(h.Values("Cache-Control"), ", ")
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

// ExistenceAdapter is implemented by adapters that can ask an upstream
// whether it serves a package name, without downloading it.
type ExistenceAdapter interface {
	Adapter
	// Exists reports whether the upstream serves the artifact's package name:
	// (true, nil) when it does, (false, nil) when it answers that it does
	// not, and an error (an *ErrUpstreamStatus for any other status) when it
	// cannot say. Read-only; cred is nil for an anonymous request.
	Exists(ctx context.Context, a Artifact, cred *Credential) (bool, error)
}

// Head is what an upstream says about one file without sending it.
type Head struct {
	// ContentLength is the file's size, -1 when the upstream did not say.
	ContentLength int64
}

// ErrHeadUnsupported is returned by HeadAdapter.Head when the upstream does
// not answer HEAD (405 or 501), so the file has to be fetched to learn about
// it.
var ErrHeadUnsupported = errors.New("registry: upstream does not answer HEAD")

// HeadAdapter is implemented by adapters that can ask an upstream about one
// file with a HEAD request, without downloading it.
type HeadAdapter interface {
	Adapter
	// Head asks the upstream about a's file. A status other than 200 is an
	// *ErrUpstreamStatus, except ErrHeadUnsupported. cred is nil for an
	// anonymous request.
	Head(ctx context.Context, a Artifact, cred *Credential) (Head, error)
}

// TagAdapter is implemented by a MetadataAdapter whose documents named by a
// mutable tag can be resolved to their content digest without being fetched
// (OCI: a HEAD of a tag's manifest reads Docker-Content-Digest), so a copy
// already held is revalidated without fetching it again.
type TagAdapter interface {
	MetadataAdapter
	// IsTag reports whether a names a document by a tag.
	IsTag(a Artifact) bool
	// ByDigest is a's document named by its digest.
	ByDigest(a Artifact, digest string) Artifact
	// ResolveTag asks the upstream for the digest and size of a's document,
	// without its body. digest is "" when the upstream did not say, or did
	// not answer 200, and the document is fetched to find out; a 429 or 503
	// is an *ErrUpstreamStatus. cred is nil for an anonymous request.
	ResolveTag(ctx context.Context, a Artifact, cred *Credential) (digest string, size int64, err error)
}
