// Package npm is a registry.Adapter for npm tarballs (registry.npmjs.org),
// plus a registry.MetadataAdapter for the live-proxied package metadata
// document. Request parsing, tarball-URL rewriting, and the live-proxy
// orchestration itself live in internal/api's npm.go instead.
package npm

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"

	"github.com/kurra-dev/kurra/internal/registry"
)

const defaultUpstream = "https://registry.npmjs.org"

// IsPublicUpstream reports whether upstream is the public npm registry. An
// empty upstream counts as public: it is what an artifact built without a
// mirror carries.
func IsPublicUpstream(upstream string) bool {
	return upstream == "" || strings.EqualFold(strings.TrimRight(upstream, "/"), defaultUpstream)
}

// Adapter fetches tarballs from an upstream npm registry.
type Adapter struct {
	Upstream string
	Client   *http.Client
	// MaxMetadataBytes caps a buffered metadata body; zero means registry.DefaultMaxMetadataBytes.
	MaxMetadataBytes int64
}

func (a *Adapter) metadataLimit() int64 {
	if a.MaxMetadataBytes > 0 {
		return a.MaxMetadataBytes
	}
	return registry.DefaultMaxMetadataBytes
}

// New returns an Adapter pointed at the public npm registry.
func New() *Adapter {
	return &Adapter{Upstream: defaultUpstream, Client: http.DefaultClient}
}

// NewForUpstream returns an Adapter fetching from a mirror registry's own
// upstream through client. The adapter holds no state beyond those two
// values, so callers build one per request.
func NewForUpstream(upstream string, client *http.Client) *Adapter {
	if client == nil {
		client = http.DefaultClient
	}
	return &Adapter{Upstream: strings.TrimRight(upstream, "/"), Client: client}
}

// Name implements registry.Adapter.
func (a *Adapter) Name() string { return "npm" }

// UpstreamHost implements cache.upstreamHoster: the real upstream host,
// parsed out of Upstream, so each mirror registry's upstream (see
// NewForUpstream) gets its own per-upstream rate-limit bucket distinct
// from the registry.npmjs.org one — same reason registry/oci.Adapter
// implements this. Falls back to the raw Upstream string if it doesn't
// parse as a URL — defensive only: Upstream is a registry row's URL,
// validated when the registry was written.
func (a *Adapter) UpstreamHost() string {
	u, err := url.Parse(a.Upstream)
	if err != nil || u.Host == "" {
		return a.Upstream
	}
	return u.Host
}

// ErrUnsafePath is returned for a name, version or file that could not be
// appended to the upstream URL as plain path segments.
var ErrUnsafePath = errors.New("npm: unsafe upstream path")

// SafePath reports whether p can be appended to an upstream URL as path
// segments: no empty, "." or ".." segment, and none of the bytes that let a
// path escape into another path, a query or a fragment ('%', '?', '#', '\\',
// control characters, space).
func SafePath(p string) bool {
	if p == "" {
		return false
	}
	for _, seg := range strings.Split(p, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return false
		}
	}
	for i := 0; i < len(p); i++ {
		switch c := p[i]; {
		case c <= ' ' || c == 0x7f, c == '%', c == '?', c == '#', c == '\\':
			return false
		}
	}
	return !strings.Contains(p, "..")
}

// Fetch implements registry.Adapter.
func (a *Adapter) Fetch(ctx context.Context, art registry.Artifact) (io.ReadCloser, error) {
	return a.fetch(ctx, art, nil)
}

// FetchWithCredential implements registry.CredentialedAdapter, attaching a
// tenant-supplied credential (e.g. a paid npm account's token, to avoid
// the public registry's anonymous rate limit or reach a restricted
// package) instead of fetching anonymously.
func (a *Adapter) FetchWithCredential(ctx context.Context, art registry.Artifact, cred registry.Credential) (io.ReadCloser, error) {
	return a.fetch(ctx, art, &cred)
}

// FetchMetadata implements registry.MetadataAdapter, fetching the package
// metadata document for art.Name. If etag is non-empty it's sent as
// If-None-Match; a 304 comes back as registry.MetadataResult.NotModified
// rather than an error. Any other status code (including error statuses
// like 404) is returned as-is in the result, not treated as a Go error —
// kurra relays upstream's response rather than interpreting it, same
// as the metadata proxy this replaces. A non-empty art.Version asks for
// that one version's document instead of the whole packument.
func (a *Adapter) FetchMetadata(ctx context.Context, art registry.Artifact, cred *registry.Credential, etag string) (registry.MetadataResult, error) {
	if !SafePath(art.Name) || (art.Version != "" && !SafePath(art.Version)) {
		return registry.MetadataResult{}, ErrUnsafePath
	}
	url := fmt.Sprintf("%s/%s", a.Upstream, art.Name)
	if art.Version != "" {
		url += "/" + art.Version
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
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

// Exists implements registry.ExistenceAdapter with the packument request
// (GET {upstream}/{name}) in its abbreviated form, which keeps the body
// small. A scoped name is sent as @scope%2fname. 200 is found, 404 is not
// found; any other status is an *registry.ErrUpstreamStatus.
func (a *Adapter) Exists(ctx context.Context, art registry.Artifact, cred *registry.Credential) (bool, error) {
	if !SafePath(art.Name) {
		return false, ErrUnsafePath
	}
	target := a.Upstream + "/" + strings.Replace(art.Name, "/", "%2f", 1)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return false, err
	}
	req.Header.Set("Accept", "application/vnd.npm.install-v1+json")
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
	case http.StatusNotFound:
		return false, nil
	}
	return false, registry.NewErrUpstreamStatus(art, resp)
}

// FetchSecurityJSON POSTs body to Upstream + "/-/npm/v1/security/" + path
// (e.g. "advisories/bulk", "audits/quick") and relays whatever upstream
// sends back — status included, same "kurra has no opinion on non-200s"
// posture as FetchMetadata.
func (a *Adapter) FetchSecurityJSON(ctx context.Context, cred *registry.Credential, path string, body []byte) (registry.MetadataResult, error) {
	url := fmt.Sprintf("%s/-/npm/v1/security/%s", a.Upstream, path)

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return registry.MetadataResult{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	if cred != nil {
		registry.ApplyCredential(req, *cred)
	}

	resp, err := a.Client.Do(req)
	if err != nil {
		return registry.MetadataResult{}, err
	}
	defer func() { _ = resp.Body.Close() }()

	respBody, err := registry.ReadAllBounded(resp.Body, resp.ContentLength, a.metadataLimit())
	if err != nil {
		return registry.MetadataResult{}, err
	}
	return registry.MetadataResult{StatusCode: resp.StatusCode, Body: respBody, ContentType: resp.Header.Get("Content-Type")}, nil
}

// FetchVersionManifest fetches one version's own manifest document — GET
// Upstream + "/" + name + "/" + version, npm's real per-version endpoint
// (distinct from FetchMetadata's whole-packument document, which lists
// every version at once). Same client/credential/response-shape
// conventions as FetchMetadata/FetchSecurityJSON: cred applied when
// given, any status code (including a non-200) relayed as-is in the
// result rather than treated as a Go error.
//
// name is interpolated exactly as FetchMetadata already does for a
// scoped package (e.g. "@babel/core") — no additional URL-escaping:
// there is no dedicated escaping helper elsewhere in this adapter to
// reuse (checked; FetchMetadata itself does a bare fmt.Sprintf), and
// registry.npmjs.org accepts a literal "/" in a scoped name's path
// segment directly.
func (a *Adapter) FetchVersionManifest(ctx context.Context, cred *registry.Credential, name, version string) (registry.MetadataResult, error) {
	if !SafePath(name) || !SafePath(version) {
		return registry.MetadataResult{}, ErrUnsafePath
	}
	url := fmt.Sprintf("%s/%s/%s", a.Upstream, name, version)

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return registry.MetadataResult{}, err
	}
	if cred != nil {
		registry.ApplyCredential(req, *cred)
	}

	resp, err := a.Client.Do(req)
	if err != nil {
		return registry.MetadataResult{}, err
	}
	defer func() { _ = resp.Body.Close() }()

	body, err := registry.ReadAllBounded(resp.Body, resp.ContentLength, a.metadataLimit())
	if err != nil {
		return registry.MetadataResult{}, err
	}
	return registry.MetadataResult{StatusCode: resp.StatusCode, Body: body, ContentType: resp.Header.Get("Content-Type"), ETag: resp.Header.Get("ETag")}, nil
}

func (a *Adapter) fetch(ctx context.Context, art registry.Artifact, cred *registry.Credential) (io.ReadCloser, error) {
	if !SafePath(art.Name) || !SafePath(art.Path) {
		return nil, ErrUnsafePath
	}
	url := fmt.Sprintf("%s/%s/-/%s", a.Upstream, art.Name, art.Path)

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	if cred != nil {
		registry.ApplyCredential(req, *cred)
	}

	resp, err := a.Client.Do(req)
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
	_ registry.ExistenceAdapter    = (*Adapter)(nil)
)
