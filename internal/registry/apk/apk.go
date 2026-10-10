// Package apk is a registry.Adapter for Alpine Linux package repositories
// (apk-tools v2): {branch}/{repository}/{architecture}/APKINDEX.tar.gz and
// the .apk files beside it. Like internal/registry/apt, each Adapter is bound
// to one mirror registry's repository root.
//
// ParsePath tells the two kinds of path apart:
//   - APKINDEX.tar.gz is live, mutable metadata (FetchMetadata). It carries
//     the signature a real apk client verifies the index with; this adapter
//     and everything above it pass its bytes through unmodified.
//   - a .apk file is immutable once published (Fetch/FetchWithCredential),
//     cached through cache.Gateway.
package apk

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"

	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/signingkeys"
)

// DefaultMaxMetadataBytes bounds a live-proxied index.
const DefaultMaxMetadataBytes int64 = 256 << 20

// Adapter fetches from one Alpine repository.
type Adapter struct {
	// Upstream is the repository's base URL, e.g.
	// "https://dl-cdn.alpinelinux.org/alpine".
	Upstream string
	Client   *http.Client
	// MaxMetadataBytes bounds a live-proxied index; zero means
	// DefaultMaxMetadataBytes.
	MaxMetadataBytes int64
	// Keys returns the RSA signing keys registered on the mirror, which
	// packages are verified against. Nil means the adapter is not bound to a
	// registry and verifies nothing.
	Keys signingkeys.Provider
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
// independently configured upstream, which is why UpstreamHost exists.
func (a *Adapter) Name() string { return "apk" }

// UpstreamHost implements cache.upstreamHoster: upstream rate limiting is
// keyed off the resolved host rather than the shared Name.
func (a *Adapter) UpstreamHost() string {
	u, err := url.Parse(a.Upstream)
	if err != nil || u.Host == "" {
		return a.Upstream
	}
	return u.Host
}

// MirrorArtifact is the artifact a mirror fetches through: scoped to the
// registry for the cache key, stored under the registry's prefix and carrying
// the registry's own upstream credential.
func MirrorArtifact(reg registries.Registry, name, version, p string) registry.Artifact {
	art := registry.Artifact{
		Ecosystem: "apk", Name: name, Version: version, Path: p,
		RegistryID: reg.ID, UpstreamCredentialID: reg.UpstreamCredentialID,
	}
	art.StorageKey = registries.MirrorPrefix(reg) + art.CacheKey()
	return art
}

// clientFor returns the client a request carrying cred is sent with. A
// credential belongs to the upstream's own origin: a redirect to another
// origin (a CDN) is followed without it.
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
			return errors.New("apk: stopped after 10 redirects")
		}
		return nil
	}
	return &c
}

func sameOrigin(a, b *url.URL) bool {
	return strings.EqualFold(a.Scheme, b.Scheme) && strings.EqualFold(a.Host, b.Host)
}

func (a *Adapter) requestURL(path string) (string, error) {
	if ParsePath(path).Kind == KindUnknown {
		return "", fmt.Errorf("apk: invalid repository path %q", path)
	}
	u, err := url.Parse(a.Upstream)
	if err != nil {
		return "", fmt.Errorf("apk: upstream URL: %w", err)
	}
	u.Path = strings.TrimRight(u.Path, "/") + "/" + path
	u.RawPath = ""
	u.RawQuery = ""
	return u.String(), nil
}

// Fetch implements registry.Adapter. art.Path is the full repo-relative path.
func (a *Adapter) Fetch(ctx context.Context, art registry.Artifact) (io.ReadCloser, error) {
	return a.fetch(ctx, art, nil)
}

// FetchWithCredential implements registry.CredentialedAdapter.
func (a *Adapter) FetchWithCredential(ctx context.Context, art registry.Artifact, cred registry.Credential) (io.ReadCloser, error) {
	return a.fetch(ctx, art, &cred)
}

// FetchMetadata implements registry.MetadataAdapter, live-proxying a
// repository's APKINDEX.tar.gz.
func (a *Adapter) FetchMetadata(ctx context.Context, art registry.Artifact, cred *registry.Credential, etag string) (registry.MetadataResult, error) {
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

	if resp.StatusCode == http.StatusNotModified {
		return registry.MetadataResult{StatusCode: http.StatusNotModified, NotModified: true}, nil
	}
	// A throttling answer is an error carrying its Retry-After, so the
	// gateway can serve a stale copy and keep away from the upstream.
	if resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode == http.StatusServiceUnavailable {
		return registry.MetadataResult{}, registry.NewErrUpstreamStatus(art, resp)
	}
	limit := a.MaxMetadataBytes
	if limit <= 0 {
		limit = DefaultMaxMetadataBytes
	}
	body, err := registry.ReadAllBounded(resp.Body, resp.ContentLength, limit)
	if err != nil {
		return registry.MetadataResult{}, err
	}
	return registry.MetadataResult{StatusCode: resp.StatusCode, Body: body, ContentType: resp.Header.Get("Content-Type"), ETag: resp.Header.Get("ETag")}, nil
}

func (a *Adapter) fetch(ctx context.Context, art registry.Artifact, cred *registry.Credential) (io.ReadCloser, error) {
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
	return resp.Body, nil
}

var (
	_ registry.Adapter             = (*Adapter)(nil)
	_ registry.CredentialedAdapter = (*Adapter)(nil)
	_ registry.MetadataAdapter     = (*Adapter)(nil)
)
