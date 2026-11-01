// Package rpm is a registry.Adapter for the yum/dnf repository format
// (https://linux.die.net/man/8/createrepo, the "repodata" convention used by
// RPM-based distros). RPM has no single canonical public upstream: EPEL,
// Fedora, CentOS, Rocky and countless vendor repositories all speak the same
// protocol from different hosts, so each Adapter is bound to the repository
// root of one mirror registry.
//
// Three kinds of path reach it, told apart by internal/api/rpm.go and not by
// anything this package inspects itself:
//   - repodata/repomd.xml, its detached signature repomd.xml.asc and the
//     public key repomd.xml.key: the small, mutable index a client verifies
//     everything else against (FetchMetadata). The bytes pass through exactly
//     as the upstream sent them: kurra is not a party to that trust chain and
//     must never try to be, since the signature covers the exact bytes.
//   - the other repodata/ files, named by the checksum of their content under
//     createrepo's default (content-addressed, immutable), and the package
//     files repomd.xml's primary file names by a repository-relative path
//     (Fetch, cached through cache.Gateway like any versioned artifact).
//   - repodata/ files without a checksum in their name, which change in place
//     and are live-proxied like repomd.xml.
package rpm

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"

	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/signingkeys"
)

// DefaultMaxMetadataBytes bounds one live-proxied repodata file. Repository
// metadata of a large distribution is tens of megabytes compressed, so the
// ceiling is generous.
const DefaultMaxMetadataBytes int64 = 256 << 20

// Adapter fetches from one yum/dnf repository.
type Adapter struct {
	// Upstream is the repository's base URL, e.g.
	// "https://mirror.example/pub/epel/9/Everything/x86_64". repodata/ and
	// package paths are resolved relative to it.
	Upstream string
	Client   *http.Client
	// MaxMetadataBytes bounds a live-proxied file; zero means
	// DefaultMaxMetadataBytes.
	MaxMetadataBytes int64
	// Keys returns the signing keys registered on the mirror, which packages
	// are verified against. Nil means the adapter is not bound to a registry
	// and verifies nothing.
	Keys signingkeys.Provider
}

// New returns an Adapter bound to one repository, fetching with
// http.DefaultClient.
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

// Name implements registry.Adapter.
func (a *Adapter) Name() string { return "rpm" }

// UpstreamHost implements cache.upstreamHoster: distinct registries'
// upstreams all share Name(), so the gateway keys upstream rate limiting and
// the throttle window off the real host instead.
func (a *Adapter) UpstreamHost() string {
	u, err := url.Parse(a.Upstream)
	if err != nil || u.Host == "" {
		return a.Upstream
	}
	return u.Host
}

func (a *Adapter) metadataLimit() int64 {
	if a.MaxMetadataBytes > 0 {
		return a.MaxMetadataBytes
	}
	return DefaultMaxMetadataBytes
}

// clientFor returns the client a request carrying cred is sent with. A
// credential belongs to the upstream's own origin: a redirect to another
// origin (a mirror a redirector points at) is followed without it.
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
			return errors.New("rpm: stopped after 10 redirects")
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
// space, backslash, query, fragment, percent or control characters.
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

func (a *Adapter) requestURL(path string) string { return a.Upstream + "/" + path }

// Fetch implements registry.Adapter. art.Path is the full repo-relative path
// (a checksum-named repodata/ file or a package's relative path): the caller
// has already done the route parsing, so this is a plain GET.
func (a *Adapter) Fetch(ctx context.Context, art registry.Artifact) (io.ReadCloser, error) {
	return a.fetch(ctx, art, nil)
}

// FetchWithCredential implements registry.CredentialedAdapter, attaching the
// registry's upstream credential instead of fetching anonymously: a public
// mirror needs none, a private vendor repository does.
func (a *Adapter) FetchWithCredential(ctx context.Context, art registry.Artifact, cred registry.Credential) (io.ReadCloser, error) {
	return a.fetch(ctx, art, &cred)
}

// FetchMetadata implements registry.MetadataAdapter, live-proxying the
// repository's mutable files: art.Path is whichever repodata/ path the
// handler routed here.
func (a *Adapter) FetchMetadata(ctx context.Context, art registry.Artifact, cred *registry.Credential, etag string) (registry.MetadataResult, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, a.requestURL(art.Path), nil)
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

	// repomd.xml, its detached signature and the files it lists are checked
	// against each other, so none is reused without asking.
	if resp.StatusCode == http.StatusNotModified {
		res := registry.NotModifiedResult(resp)
		res.RevalidateEveryRequest = true
		return res, nil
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
	res := registry.MetadataResultFrom(resp, body)
	res.RevalidateEveryRequest = true
	return res, nil
}

func (a *Adapter) fetch(ctx context.Context, art registry.Artifact, cred *registry.Credential) (io.ReadCloser, error) {
	if !ValidPath(art.Path) {
		return nil, fmt.Errorf("rpm: invalid repository path %q", art.Path)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, a.requestURL(art.Path), nil)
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

var (
	_ registry.Adapter             = (*Adapter)(nil)
	_ registry.CredentialedAdapter = (*Adapter)(nil)
	_ registry.MetadataAdapter     = (*Adapter)(nil)
)
