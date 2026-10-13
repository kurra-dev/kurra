// Package helmrepo is a registry.Adapter for classic Helm chart repositories:
// a base URL that serves an index.yaml and the chart archives (and optional
// .prov provenance files) its entries point at
// (https://helm.sh/docs/topics/chart_repository/). Each Adapter is bound to
// the upstream URL of one mirror registry and built per request.
//
// Two shapes:
//   - index.yaml is a mutable document, live-proxied through FetchMetadata and
//     kept only as the last good copy for stale serving.
//   - a chart archive or .prov file is downloaded from the URL the index names
//     for it, which may be relative to the repository or on another host. Fetch
//     takes that URL from the Resolve function the caller sets, never from the
//     client, and refuses a host the registry does not list.
//
// The registry's credential goes only to a URL with the repository's own
// scheme, host and port.
package helmrepo

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/signingkeys"
)

// DefaultMaxIndexBytes caps a buffered index.yaml. A repository's full history
// is in the order of 15 MB (the largest public ones). Parsing and rewriting an
// index of 9.5 MB with 15,000 entries takes about 1.2 seconds and allocates
// about 80 times its size (BenchmarkParse15kEntries), so the cap leaves room
// above the largest public index without letting one parse allocate more than
// about 2 GB; at most two parses run at once.
const DefaultMaxIndexBytes int64 = 24 << 20

// IndexPath is the path of the repository index, relative to the upstream.
const IndexPath = "index.yaml"

var (
	// ErrChartNotFound is what a Resolve function returns when the index lists
	// no such chart version; Fetch reports it as an upstream 404.
	ErrChartNotFound = errors.New("helmrepo: chart not found in the index")
	// ErrChartHostNotAllowed reports a chart URL on a host that is neither the
	// repository's own nor one of the registry's chart hosts.
	ErrChartHostNotAllowed = errors.New("helmrepo: chart host is not allowed")
)

// Adapter fetches from one classic Helm repository.
type Adapter struct {
	// Upstream is the repository's base URL, e.g. "https://charts.example.com/stable":
	// index.yaml is resolved relative to it, and it is the only origin the
	// credential is sent to.
	Upstream string
	Client   *http.Client
	// MaxMetadataBytes caps a buffered index; zero means DefaultMaxIndexBytes.
	MaxMetadataBytes int64
	// ChartHosts are hosts (host or host:port) besides the upstream's own that
	// chart URLs may point at.
	ChartHosts []string
	// Resolve finds the URL Fetch downloads for an artifact: the index's
	// (absolute) URL of the chart, with ".prov" added for a provenance file.
	Resolve func(ctx context.Context, art registry.Artifact) (string, error)
	// Keys returns the OpenPGP keys registered on the mirror, which a chart's
	// provenance file is verified against. Nil means the adapter is not bound to
	// a registry and verifies nothing.
	Keys signingkeys.Provider
}

// NewForUpstream returns an Adapter for one mirror registry's upstream, using
// client (the SSRF-safe upstream client).
func NewForUpstream(upstream string, client *http.Client) *Adapter {
	if client == nil {
		client = http.DefaultClient
	}
	return &Adapter{Upstream: strings.TrimRight(strings.TrimSpace(upstream), "/"), Client: client}
}

// Name implements registry.Adapter.
func (a *Adapter) Name() string { return "helm" }

// UpstreamHost implements cache's upstream host interface: the host requests
// go to, so each upstream has its own rate-limit bucket and backoff window.
func (a *Adapter) UpstreamHost() string {
	if u, err := url.Parse(a.Upstream); err == nil && u.Host != "" {
		return u.Host
	}
	return a.Upstream
}

func (a *Adapter) metadataLimit() int64 {
	if a.MaxMetadataBytes > 0 {
		return a.MaxMetadataBytes
	}
	return DefaultMaxIndexBytes
}

// Origin is the scheme, host and port of u, with a default port dropped, in
// lower case: two URLs are the same origin when their Origins are equal.
func Origin(u *url.URL) string {
	host := strings.ToLower(u.Hostname())
	port := u.Port()
	scheme := strings.ToLower(u.Scheme)
	if port == "" || (scheme == "https" && port == "443") || (scheme == "http" && port == "80") {
		return scheme + "://" + host
	}
	return scheme + "://" + host + ":" + port
}

// SameOrigin reports whether u has the same scheme, host and port as base.
func SameOrigin(u, base *url.URL) bool { return Origin(u) == Origin(base) }

// hostAllowed reports whether u is on the repository's own origin or on one of
// the chart hosts.
func (a *Adapter) hostAllowed(u *url.URL) bool {
	base, err := url.Parse(a.Upstream)
	if err == nil && base.Host != "" && SameOrigin(u, base) {
		return true
	}
	host := strings.ToLower(u.Host)
	bare := strings.ToLower(u.Hostname())
	return slices.Contains(a.ChartHosts, host) || slices.Contains(a.ChartHosts, bare)
}

func (a *Adapter) sameOrigin(u *url.URL) bool {
	base, err := url.Parse(a.Upstream)
	return err == nil && base.Host != "" && SameOrigin(u, base)
}

// clientFor returns the client a request carrying cred is sent with. A
// credential belongs to the upstream's own origin: a redirect to another
// origin, including the same host on another port, is followed without it.
func (a *Adapter) clientFor(cred *registry.Credential) *http.Client {
	if cred == nil {
		return a.Client
	}
	c := *a.Client
	prev := c.CheckRedirect
	c.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if len(via) > 0 && !SameOrigin(req.URL, via[0].URL) {
			req.Header.Del("Authorization")
		}
		if prev != nil {
			return prev(req, via)
		}
		if len(via) >= 10 {
			return errors.New("helmrepo: stopped after 10 redirects")
		}
		return nil
	}
	return &c
}

// Fetch implements registry.Adapter for a chart or provenance download,
// anonymously.
func (a *Adapter) Fetch(ctx context.Context, art registry.Artifact) (io.ReadCloser, error) {
	return a.fetch(ctx, art, nil)
}

// FetchWithCredential implements registry.CredentialedAdapter. The credential
// is attached only when the chart URL has the repository's own scheme, host
// and port.
func (a *Adapter) FetchWithCredential(ctx context.Context, art registry.Artifact, cred registry.Credential) (io.ReadCloser, error) {
	return a.fetch(ctx, art, &cred)
}

func (a *Adapter) fetch(ctx context.Context, art registry.Artifact, cred *registry.Credential) (io.ReadCloser, error) {
	if a.Resolve == nil {
		return nil, errors.New("helmrepo: no way to find the chart's URL")
	}
	target, err := a.Resolve(ctx, art)
	if err != nil {
		if errors.Is(err, ErrChartNotFound) {
			return nil, &registry.ErrUpstreamStatus{Artifact: art, StatusCode: http.StatusNotFound}
		}
		return nil, err
	}
	u, err := url.Parse(target)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil {
		return nil, fmt.Errorf("helmrepo: invalid chart url")
	}
	if !a.hostAllowed(u) {
		return nil, ErrChartHostNotAllowed
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, err
	}
	if cred != nil && a.sameOrigin(u) {
		registry.ApplyCredential(req, *cred)
	} else {
		cred = nil
	}
	resp, err := a.clientFor(cred).Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		_ = resp.Body.Close()
		return nil, registry.NewErrUpstreamStatus(art, resp)
	}
	return resp.Body, nil
}

// FetchMetadata implements registry.MetadataAdapter for index.yaml. It resolves
// against Upstream and sends the registry's credential there.
func (a *Adapter) FetchMetadata(ctx context.Context, art registry.Artifact, cred *registry.Credential, etag string) (registry.MetadataResult, error) {
	if art.Path != IndexPath {
		return registry.MetadataResult{}, fmt.Errorf("helmrepo: invalid metadata path %q", art.Path)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, a.Upstream+"/"+IndexPath, nil)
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
		return registry.MetadataResult{StatusCode: http.StatusNotModified, NotModified: true}, nil
	}
	// A throttling answer is an error carrying its Retry-After, so the
	// gateway can serve the last good index and keep away from the upstream.
	if resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode == http.StatusServiceUnavailable {
		return registry.MetadataResult{}, registry.NewErrUpstreamStatus(art, resp)
	}
	body, err := registry.ReadAllBounded(resp.Body, resp.ContentLength, a.metadataLimit())
	if err != nil {
		return registry.MetadataResult{}, err
	}
	return registry.MetadataResult{StatusCode: resp.StatusCode, Body: body, ContentType: resp.Header.Get("Content-Type"), ETag: resp.Header.Get("ETag")}, nil
}

var (
	_ registry.Adapter             = (*Adapter)(nil)
	_ registry.CredentialedAdapter = (*Adapter)(nil)
	_ registry.MetadataAdapter     = (*Adapter)(nil)
)
