// Package composer is a registry.Adapter for the Composer/Packagist
// repository protocol (https://getcomposer.org/doc/05-repositories.md#
// composer). A Composer repository can be Packagist itself, a private
// Packagist instance or a Satis-generated static repo, so each Adapter is
// bound to the upstream URL of one mirror registry and built per request.
//
// Two structurally different shapes:
//   - packages.json (the repo root) and p2/{vendor}/{package}[~dev].json
//     (Packagist's "provider v2" per-package metadata): small mutable
//     documents, live-proxied through FetchMetadata and kept only as the
//     last good copy for stale serving.
//   - the dist archive a p2 document's dist.url points at. That URL is
//     frequently not on the repository's host at all (Packagist is mostly
//     an index; open-source code lives on GitHub or GitLab), so Fetch
//     downloads a URL the caller names or Resolve finds, and the registry's
//     credential goes only to a URL on the repository's own origin.
package composer

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/kurra-dev/kurra/internal/registry"
)

// defaultMaxMetadataBytes caps a buffered packages.json or p2 document.
const defaultMaxMetadataBytes int64 = 32 << 20

// ErrDistNotFound is what a Resolve function returns when the repository
// names no such dist; Fetch reports it as an upstream 404.
var ErrDistNotFound = errors.New("composer: dist not found")

// p2Path matches a provider document path, p2/{vendor}/{package}[~dev].json.
var p2Path = regexp.MustCompile(`^p2/[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+(?:~dev)?\.json$`)

// Adapter fetches from one Composer repository.
type Adapter struct {
	// Upstream is the repository's base URL, e.g.
	// "https://repo.packagist.org": packages.json and p2/... are resolved
	// relative to it, and it is the only origin the credential is sent to.
	Upstream string
	Client   *http.Client
	// MaxMetadataBytes caps a buffered metadata document; zero means
	// defaultMaxMetadataBytes.
	MaxMetadataBytes int64
	// RateHost, when set, is the host the gateway rate-limits and backs
	// off Fetch under instead of the repository's own.
	RateHost string
	// Resolve, when set, finds the dist URL Fetch downloads instead of
	// taking it from art.Path.
	Resolve func(ctx context.Context, art registry.Artifact) (string, error)
}

// NewForUpstream returns an Adapter for one mirror registry's upstream,
// using client (the SSRF-safe upstream client). The adapter holds no state
// beyond its fields, so it is built per request.
func NewForUpstream(upstream string, client *http.Client) *Adapter {
	if client == nil {
		client = http.DefaultClient
	}
	return &Adapter{Upstream: strings.TrimRight(strings.TrimSpace(upstream), "/"), Client: client}
}

// Name implements registry.Adapter.
func (a *Adapter) Name() string { return "composer" }

// UpstreamHost implements cache.upstreamHoster: the host requests go to, so
// each upstream has its own rate-limit bucket.
func (a *Adapter) UpstreamHost() string {
	if a.RateHost != "" {
		return a.RateHost
	}
	return hostOf(a.Upstream)
}

func hostOf(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return raw
	}
	return u.Host
}

func (a *Adapter) metadataLimit() int64 {
	if a.MaxMetadataBytes > 0 {
		return a.MaxMetadataBytes
	}
	return defaultMaxMetadataBytes
}

// Fetch implements registry.Adapter for a dist archive download, anonymously.
func (a *Adapter) Fetch(ctx context.Context, art registry.Artifact) (io.ReadCloser, error) {
	return a.fetch(ctx, art, nil)
}

// FetchWithCredential implements registry.CredentialedAdapter. The
// credential is attached only when the dist URL is on the repository's own
// origin: a dist on GitHub or any other host never receives it.
func (a *Adapter) FetchWithCredential(ctx context.Context, art registry.Artifact, cred registry.Credential) (io.ReadCloser, error) {
	return a.fetch(ctx, art, &cred)
}

func (a *Adapter) fetch(ctx context.Context, art registry.Artifact, cred *registry.Credential) (io.ReadCloser, error) {
	target := art.Path
	if a.Resolve != nil {
		var err error
		if target, err = a.Resolve(ctx, art); err != nil {
			if errors.Is(err, ErrDistNotFound) {
				return nil, &registry.ErrUpstreamStatus{Artifact: art, StatusCode: http.StatusNotFound}
			}
			return nil, err
		}
	}
	u, err := url.Parse(target)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, fmt.Errorf("composer: invalid dist url")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, err
	}
	if cred != nil && a.sameOrigin(u) {
		registry.ApplyCredential(req, *cred)
	}

	resp, err := a.Client.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		_ = resp.Body.Close()
		return nil, distStatusError(art, resp)
	}
	return resp.Body, nil
}

// sameOrigin reports whether u has the repository's scheme and host (port
// included).
func (a *Adapter) sameOrigin(u *url.URL) bool {
	base, err := url.Parse(a.Upstream)
	if err != nil || base.Host == "" {
		return false
	}
	return strings.EqualFold(u.Scheme, base.Scheme) && strings.EqualFold(u.Host, base.Host)
}

// distStatusError is the error for a non-200 dist response. GitHub answers a
// rate-limited anonymous download with 403 (or 429) and X-RateLimit-Remaining
// 0; that becomes a 503 carrying the reset time as its retry delay, the
// status Composer retries on.
func distStatusError(art registry.Artifact, resp *http.Response) *registry.ErrUpstreamStatus {
	st := registry.NewErrUpstreamStatus(art, resp)
	if resp.StatusCode != http.StatusForbidden && resp.StatusCode != http.StatusTooManyRequests {
		return st
	}
	if resp.Header.Get("X-RateLimit-Remaining") != "0" && resp.Header.Get("Retry-After") == "" {
		return st
	}
	st.StatusCode = http.StatusServiceUnavailable
	if st.RetryAfter == 0 {
		if reset, err := strconv.ParseInt(resp.Header.Get("X-RateLimit-Reset"), 10, 64); err == nil {
			st.RetryAfter = max(time.Until(time.Unix(reset, 0)), 0)
		}
	}
	return st
}

// FetchMetadata implements registry.MetadataAdapter, live-proxying
// packages.json and p2/{vendor}/{package}[~dev].json. It resolves against
// Upstream and accepts the registry's credential.
func (a *Adapter) FetchMetadata(ctx context.Context, art registry.Artifact, cred *registry.Credential, etag string) (registry.MetadataResult, error) {
	if art.Path != "packages.json" && !p2Path.MatchString(art.Path) {
		return registry.MetadataResult{}, fmt.Errorf("composer: invalid metadata path %q", art.Path)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, a.Upstream+"/"+art.Path, nil)
	if err != nil {
		return registry.MetadataResult{}, err
	}
	if cred != nil {
		registry.ApplyCredential(req, *cred)
	}
	if etag != "" {
		req.Header.Set("If-None-Match", etag)
	}

	resp, err := a.Client.Do(req)
	if err != nil {
		return registry.MetadataResult{}, err
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode == http.StatusNotModified {
		return registry.MetadataResult{StatusCode: http.StatusNotModified, NotModified: true}, nil
	}

	body, err := registry.ReadAllBounded(resp.Body, resp.ContentLength, a.metadataLimit())
	if err != nil {
		return registry.MetadataResult{}, err
	}
	return registry.MetadataResult{StatusCode: resp.StatusCode, Body: body, ContentType: resp.Header.Get("Content-Type"), ETag: resp.Header.Get("ETag")}, nil
}

// existsBodyLimit bounds how much of a probe response is read before the
// connection is dropped; the body itself is not used.
const existsBodyLimit = 32 << 10

// packageName matches a vendor/name pair as the p2 path spells it.
var packageName = regexp.MustCompile(`^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$`)

// Exists implements registry.ExistenceAdapter with the package's provider
// request (GET {upstream}/p2/{vendor}/{package}.json). 200 is found; 404, 410
// and 451, which Composer reads as "not in this repository", are not found;
// any other status is an *registry.ErrUpstreamStatus. art.Name is the
// package's vendor/name.
func (a *Adapter) Exists(ctx context.Context, art registry.Artifact, cred *registry.Credential) (bool, error) {
	if !packageName.MatchString(art.Name) || strings.Contains(art.Name, "..") {
		return false, nil
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, a.Upstream+"/p2/"+art.Name+".json", nil)
	if err != nil {
		return false, err
	}
	if cred != nil {
		registry.ApplyCredential(req, *cred)
	}
	resp, err := a.Client.Do(req)
	if err != nil {
		return false, err
	}
	defer func() { _ = resp.Body.Close() }()
	_, _ = io.CopyN(io.Discard, resp.Body, existsBodyLimit)

	switch resp.StatusCode {
	case http.StatusOK:
		return true, nil
	case http.StatusNotFound, http.StatusGone, http.StatusUnavailableForLegalReasons:
		return false, nil
	}
	return false, registry.NewErrUpstreamStatus(art, resp)
}

var (
	_ registry.Adapter             = (*Adapter)(nil)
	_ registry.CredentialedAdapter = (*Adapter)(nil)
	_ registry.MetadataAdapter     = (*Adapter)(nil)
	_ registry.ExistenceAdapter    = (*Adapter)(nil)
)
