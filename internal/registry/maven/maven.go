// Package maven is a registry.Adapter for the Maven 2 repository layout
// (repo1.maven.org), plus a registry.MetadataAdapter for maven-metadata.xml
// (live-proxied because it is mutable). Unlike npm/PyPI/NuGet there's no registry API
// to speak — the layout itself is the protocol, so Fetch just requests
// art.Path verbatim. Request parsing (metadata-path detection, Maven 2
// layout parsing) lives in internal/api's maven.go instead. The handlers
// build one Adapter per mirror registry from the registry's upstream URL.
package maven

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"

	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/signingkeys"
)

const defaultUpstream = "https://repo1.maven.org/maven2"

// Adapter fetches artifact files from a Maven 2 layout repository.
type Adapter struct {
	Upstream string
	Client   *http.Client
	// MaxMetadataBytes caps a buffered metadata body; zero means DefaultMaxMetadataBytes.
	MaxMetadataBytes int64
	// Keys returns the signing keys registered on the mirror, which files are
	// verified against. Nil means the adapter is not bound to a registry and
	// verifies nothing.
	Keys signingkeys.Provider
}

// DefaultMaxMetadataBytes bounds maven-metadata.xml and its checksums;
// the 16 MiB figure is a generous ceiling, not measured against a real repository.
const DefaultMaxMetadataBytes int64 = 16 << 20

func (a *Adapter) metadataLimit() int64 {
	if a.MaxMetadataBytes > 0 {
		return a.MaxMetadataBytes
	}
	return DefaultMaxMetadataBytes
}

// New returns an Adapter pointed at Maven Central.
func New() *Adapter {
	return &Adapter{Upstream: defaultUpstream, Client: http.DefaultClient}
}

// NewForUpstream returns an Adapter for a mirror registry's repository root
// (trailing slashes are ignored), fetching through client.
func NewForUpstream(upstream string, client *http.Client) *Adapter {
	if client == nil {
		client = http.DefaultClient
	}
	return &Adapter{Upstream: strings.TrimRight(strings.TrimSpace(upstream), "/"), Client: client}
}

// Name implements registry.Adapter.
func (a *Adapter) Name() string { return "maven" }

// UpstreamHost implements cache.upstreamHoster: the host requests go to, so
// each upstream has its own rate-limit bucket and throttle window.
func (a *Adapter) UpstreamHost() string {
	if u, err := url.Parse(a.Upstream); err == nil && u.Host != "" {
		return u.Host
	}
	return a.Upstream
}

// clientFor returns the client a request carrying cred is sent with. A
// credential belongs to the upstream's own origin: a redirect to another
// origin is followed without it.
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
			return errors.New("maven: stopped after 10 redirects")
		}
		return nil
	}
	return &c
}

func sameOrigin(a, b *url.URL) bool {
	return strings.EqualFold(a.Scheme, b.Scheme) && strings.EqualFold(a.Host, b.Host)
}

// Fetch implements registry.Adapter. art.Path is the full repo-relative
// path (groupPath/artifactId/version/filename) — the caller has already
// done the Maven-layout parsing, so this is a plain GET.
func (a *Adapter) Fetch(ctx context.Context, art registry.Artifact) (io.ReadCloser, error) {
	return a.fetch(ctx, art, nil)
}

// FetchWithCredential implements registry.CredentialedAdapter, attaching a
// tenant-supplied credential instead of fetching anonymously.
func (a *Adapter) FetchWithCredential(ctx context.Context, art registry.Artifact, cred registry.Credential) (io.ReadCloser, error) {
	return a.fetch(ctx, art, &cred)
}

// FetchMetadata implements registry.MetadataAdapter, live-proxying
// maven-metadata.xml (and its checksum siblings — internal/api's
// mavenIsMetadataPath already routed those here, so art.Path is whatever
// repo-relative path it validated). Maven has one metadata call shape,
// not two — there's no separate Name/Version to key off of the way
// gomod's @latest/@v/list needs, so art.Path (the full path) is all this
// needs, same as Fetch/fetch use for a versioned artifact. Same upstream
// host as file downloads (a.Upstream), unlike pypi/cargo's adapters.
func (a *Adapter) FetchMetadata(ctx context.Context, art registry.Artifact, cred *registry.Credential, etag string) (registry.MetadataResult, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, a.upstreamURL(art.Path), nil)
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

	if resp.StatusCode == http.StatusNotModified {
		return registry.NotModifiedResult(resp), nil
	}
	// A throttling answer is an error carrying its Retry-After, so the
	// gateway can serve a stale copy and keep away from the upstream.
	if resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode == http.StatusServiceUnavailable {
		return registry.MetadataResult{}, registry.NewErrUpstreamStatus(art, resp)
	}

	body, err := registry.ReadAllBounded(resp.Body, resp.ContentLength, a.metadataLimit())
	if err != nil {
		return registry.MetadataResult{}, err
	}
	return registry.MetadataResultFrom(resp, body), nil
}

func (a *Adapter) fetch(ctx context.Context, art registry.Artifact, cred *registry.Credential) (io.ReadCloser, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, a.upstreamURL(art.Path), nil)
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
	return registry.WithSize(resp), nil
}

// existsBodyLimit bounds how much of a probe response is read before the
// connection is dropped; the document itself is not used.
const existsBodyLimit = 32 << 10

// Exists implements registry.ExistenceAdapter with a GET of art.Path, the
// artifact's maven-metadata.xml: 200 is found, 404 is not found, any other
// status is an *registry.ErrUpstreamStatus.
func (a *Adapter) Exists(ctx context.Context, art registry.Artifact, cred *registry.Credential) (bool, error) {
	if art.Path == "" || strings.Contains(art.Path, "..") {
		return false, nil
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, a.upstreamURL(art.Path), nil)
	if err != nil {
		return false, err
	}
	if cred != nil {
		registry.ApplyCredential(req, *cred)
	}
	resp, err := a.clientFor(cred).Do(req)
	if err != nil {
		return false, err
	}
	defer func() { _ = resp.Body.Close() }()
	_, _ = io.CopyN(io.Discard, resp.Body, existsBodyLimit)
	switch resp.StatusCode {
	case http.StatusOK:
		return true, nil
	case http.StatusNotFound:
		return false, nil
	}
	return false, registry.NewErrUpstreamStatus(art, resp)
}

// Head implements registry.HeadAdapter with a HEAD of art.Path.
func (a *Adapter) Head(ctx context.Context, art registry.Artifact, cred *registry.Credential) (registry.Head, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodHead, a.upstreamURL(art.Path), nil)
	if err != nil {
		return registry.Head{}, err
	}
	if cred != nil {
		registry.ApplyCredential(req, *cred)
	}
	resp, err := a.clientFor(cred).Do(req)
	if err != nil {
		return registry.Head{}, err
	}
	_ = resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusOK:
		return registry.Head{ContentLength: resp.ContentLength}, nil
	case http.StatusMethodNotAllowed, http.StatusNotImplemented:
		return registry.Head{}, registry.ErrHeadUnsupported
	}
	return registry.Head{}, registry.NewErrUpstreamStatus(art, resp)
}

// upstreamURL percent-encodes path onto a.Upstream, so a reserved
// character in it stays part of the path.
func (a *Adapter) upstreamURL(path string) string {
	return a.Upstream + "/" + (&url.URL{Path: path}).EscapedPath()
}

var (
	_ registry.Adapter             = (*Adapter)(nil)
	_ registry.CredentialedAdapter = (*Adapter)(nil)
	_ registry.MetadataAdapter     = (*Adapter)(nil)
	_ registry.ExistenceAdapter    = (*Adapter)(nil)
	_ registry.HeadAdapter         = (*Adapter)(nil)
)
