// Package apt is a registry.Adapter for the Debian repository format
// (https://wiki.debian.org/DebianRepository/Format) — Debian, Ubuntu,
// PPAs, and vendor repos (download.docker.com, ...) all speak the same
// protocol, just from different hosts. Unlike npm/PyPI/Maven/NuGet/
// Cargo/Go modules, apt has no single canonical public upstream, so
// (like internal/registry/oci) each Adapter is bound to one mirror
// registry's repository root rather than a fixed package-level default.
//
// Two kinds of path reach it, told apart by Classify and routed by
// internal/api/apt_mirror.go:
//   - Release, InRelease and Release.gpg, the Packages, Sources and Contents
//     indexes under dists/ (or at any depth of a flat repository), and the
//     other files of dists/: live, mutable metadata (FetchMetadata).
//     Release/InRelease/Release.gpg carry the GPG trust root a real apt
//     client verifies Packages against; this adapter (and everything above
//     it) passes their bytes through unmodified — kurra is not a party to that
//     trust chain and must never try to be.
//   - dists/.../by-hash/{SHA256,SHA512}/{hash} and pool files (.deb, source
//     files): content-addressed or immutable once published
//     (Fetch/FetchWithCredential, cached through cache.Gateway same as any
//     other ecosystem's versioned artifact).
package apt

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"

	"github.com/kurra-dev/kurra/internal/debfile"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/signingkeys"
)

// Bounds on a live-proxied file. The trust roots are a few kilobytes in
// practice; an index such as Contents-amd64.gz is tens of megabytes.
const (
	// MaxTrustRootBytes bounds Release, InRelease and Release.gpg.
	MaxTrustRootBytes int64 = 16 << 20
	// DefaultMaxMetadataBytes bounds any other live-proxied file.
	DefaultMaxMetadataBytes int64 = 256 << 20
)

// Adapter fetches from one apt repository.
type Adapter struct {
	// Upstream is the repository's base URL, e.g.
	// "https://deb.debian.org/debian" — dists/ and pool/ paths are
	// resolved relative to this, same as internal/registry/maven's
	// Upstream field, but configured per registry rather than fixed.
	Upstream string
	Client   *http.Client
	// MaxMetadataBytes bounds a live-proxied file other than a trust root;
	// zero means DefaultMaxMetadataBytes.
	MaxMetadataBytes int64
	// Keys returns the signing keys registered on the mirror, which the
	// repository's Release files are verified against. Nil means the adapter
	// is not bound to a registry and verifies nothing.
	Keys signingkeys.Provider
	// Metadata fetches a repository-relative metadata file for verification,
	// through the mirror's cache and credential. Nil disables verification.
	Metadata MetadataSource
	// Suites are the Release directories ("dists/<suite>", or "" for the root
	// of a flat repository) that this mirror has served, which a package is
	// looked for in.
	Suites []string
}

// New returns an Adapter bound to one configured apt upstream.
func New(upstreamBase string) *Adapter {
	return NewForUpstream(upstreamBase, nil)
}

// NewForUpstream returns an Adapter for a mirror registry's repository root
// (trailing slashes are ignored), fetching through client, the SSRF-safe
// upstream client. The adapter holds no state, so it is built per request.
func NewForUpstream(upstream string, client *http.Client) *Adapter {
	if client == nil {
		client = http.DefaultClient
	}
	return &Adapter{Upstream: strings.TrimRight(strings.TrimSpace(upstream), "/"), Client: client}
}

// Name implements registry.Adapter. Shared across every tenant's
// independently configured apt upstream — same posture as
// internal/registry/oci's Name(), which is why UpstreamHost below exists.
func (a *Adapter) Name() string { return "apt" }

// UpstreamHost implements cache.upstreamHoster: distinct tenants'
// (and one tenant's distinct) apt upstreams all share Name() ("apt"), so
// the cache gateway keys upstream rate limiting off the real resolved
// host instead — see internal/registry/oci's identical UpstreamHost.
func (a *Adapter) UpstreamHost() string {
	u, err := url.Parse(a.Upstream)
	if err != nil || u.Host == "" {
		return a.Upstream
	}
	return u.Host
}

// clientFor returns the client a request carrying cred is sent with. A
// credential belongs to the upstream's own origin: a redirect to another
// origin (a CDN a redirector points at) is followed without it.
func (a *Adapter) clientFor(cred *registry.Credential) *http.Client {
	if cred == nil {
		return a.Client
	}
	c := *a.Client
	prev := c.CheckRedirect
	c.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if len(via) > 0 && !sameOrigin(req.URL, via[0].URL) {
			req.Header.Del("Authorization")
		}
		if prev != nil {
			return prev(req, via)
		}
		if len(via) >= 10 {
			return errors.New("apt: stopped after 10 redirects")
		}
		return nil
	}
	return &c
}

func sameOrigin(a, b *url.URL) bool {
	return strings.EqualFold(a.Scheme, b.Scheme) && strings.EqualFold(a.Host, b.Host)
}

// ValidPath reports whether p is a repository-relative path safe to put in an
// upstream URL and a storage key: no empty, "." or ".." segments, no
// space, backslash, query, fragment, percent or control characters. The
// characters Debian names do use (+ ~ : .) are fine.
func ValidPath(p string) bool {
	if p == "" || strings.HasPrefix(p, "/") {
		return false
	}
	for _, seg := range strings.Split(p, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return false
		}
	}
	for _, r := range p {
		if r <= 0x20 || r == 0x7f || r == '\\' || r == '?' || r == '#' || r == '%' {
			return false
		}
	}
	return true
}

// requestURL is the upstream URL of a repository-relative path, escaped the
// way a client would write it.
func (a *Adapter) requestURL(path string) (string, error) {
	u, err := url.Parse(a.Upstream)
	if err != nil {
		return "", fmt.Errorf("apt: upstream URL: %w", err)
	}
	u.Path = strings.TrimRight(u.Path, "/") + "/" + path
	u.RawPath = ""
	u.RawQuery = ""
	return u.String(), nil
}

func (a *Adapter) metadataLimit(path string) int64 {
	if Classify(path) == KindMetadata && IsTrustRoot(path) {
		return MaxTrustRootBytes
	}
	if a.MaxMetadataBytes > 0 {
		return a.MaxMetadataBytes
	}
	return DefaultMaxMetadataBytes
}

// Fetch implements registry.Adapter. art.Path is the full repo-relative
// path (a pool/... filename or a dists/.../by-hash/SHA256/<hash> path) —
// the caller has already done the route parsing, so this is a plain GET,
// same shape as internal/registry/maven's Fetch.
func (a *Adapter) Fetch(ctx context.Context, art registry.Artifact) (io.ReadCloser, error) {
	return a.fetch(ctx, art, nil)
}

// FetchWithCredential implements registry.CredentialedAdapter, attaching
// the registry's upstream credential instead of fetching anonymously — a
// public Debian/Ubuntu mirror needs none; a private vendor repo might.
func (a *Adapter) FetchWithCredential(ctx context.Context, art registry.Artifact, cred registry.Credential) (io.ReadCloser, error) {
	return a.fetch(ctx, art, &cred)
}

// FetchMetadata implements registry.MetadataAdapter, live-proxying the
// repository's mutable files: art.Path is whichever of them the handler
// routed here.
func (a *Adapter) FetchMetadata(ctx context.Context, art registry.Artifact, cred *registry.Credential, etag string) (registry.MetadataResult, error) {
	if !ValidPath(art.Path) {
		return registry.MetadataResult{}, fmt.Errorf("apt: invalid repository path %q", art.Path)
	}
	reqURL, err := a.requestURL(art.Path)
	if err != nil {
		return registry.MetadataResult{}, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, reqURL, nil)
	if err != nil {
		return registry.MetadataResult{}, err
	}
	if cred != nil {
		registry.ApplyCredential(req, *cred)
	}
	if etag != "" {
		req.Header.Set("If-None-Match", etag)
	}

	resp, err := a.clientFor(cred).Do(req)
	if err != nil {
		return registry.MetadataResult{}, err
	}
	defer func() { _ = resp.Body.Close() }()

	// A Release, its signature and the indexes it lists are checked against
	// each other, so only a file named by its checksum is reused unasked.
	revalidate := Classify(art.Path) != KindByHash
	if resp.StatusCode == http.StatusNotModified {
		res := registry.NotModifiedResult(resp)
		res.RevalidateEveryRequest = revalidate
		return res, nil
	}
	// A throttling answer is an error carrying its Retry-After, so the
	// gateway can serve a stale copy and keep away from the upstream.
	if resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode == http.StatusServiceUnavailable {
		return registry.MetadataResult{}, registry.NewErrUpstreamStatus(art, resp)
	}

	body, err := registry.ReadAllBounded(resp.Body, resp.ContentLength, a.metadataLimit(art.Path))
	if err != nil {
		return registry.MetadataResult{}, err
	}
	res := registry.MetadataResultFrom(resp, body)
	res.RevalidateEveryRequest = revalidate
	return res, nil
}

func (a *Adapter) fetch(ctx context.Context, art registry.Artifact, cred *registry.Credential) (io.ReadCloser, error) {
	resp, err := a.get(ctx, art, cred) //nolint:bodyclose // the caller closes the body WithSize returns
	if err != nil {
		return nil, err
	}
	return registry.WithSize(resp), nil
}

// get starts a GET for art and returns the response when it is a 200.
func (a *Adapter) get(ctx context.Context, art registry.Artifact, cred *registry.Credential) (*http.Response, error) {
	if !ValidPath(art.Path) {
		return nil, fmt.Errorf("apt: invalid repository path %q", art.Path)
	}
	reqURL, err := a.requestURL(art.Path)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, reqURL, nil)
	if err != nil {
		return nil, err
	}
	if cred != nil {
		registry.ApplyCredential(req, *cred)
	}

	resp, err := a.clientFor(cred).Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		_ = resp.Body.Close()
		return nil, registry.NewErrUpstreamStatus(art, resp)
	}
	return resp, nil
}

// PeekControl reads the control file of the .deb at art.Path from the
// upstream and drops the rest of the download: just enough bytes to name the
// package, without fetching it into any cache. It is a debfile.ErrInvalid
// error for a package that cannot be read.
func (a *Adapter) PeekControl(ctx context.Context, art registry.Artifact, cred *registry.Credential) ([]byte, error) {
	resp, err := a.get(ctx, art, cred)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	return debfile.ReadControlFile(resp.Body)
}

var (
	_ registry.Adapter             = (*Adapter)(nil)
	_ registry.CredentialedAdapter = (*Adapter)(nil)
	_ registry.MetadataAdapter     = (*Adapter)(nil)
)
