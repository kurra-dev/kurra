// Package rubygems is a registry.Adapter for RubyGems' modern "compact
// index" protocol (https://guides.rubygems.org/rubygems-org-compact-index-api/)
// — the incremental-fetch-friendly format `bundler`/`gem` default to
// today — plus plain .gem file downloads. Unlike apt/composer/rpm,
// RubyGems has exactly one canonical public host, and unlike PyPI's
// split index-host/file-CDN, rubygems.org serves both compact-index
// metadata and .gem files from the same host — so this is a single
// fixed Upstream, same shape as internal/registry/npm, even simpler
// than internal/registry/pypi's two-Upstream-field split.
//
// Only the compact index (`versions`, `info/<gem>`) and .gem downloads
// are implemented — RubyGems' legacy per-version "quick spec"
// (`quick/Marshal.4.8/<name>-<version>.gemspec.rz`) and the bulk
// `api/v1/dependencies` endpoint are both Ruby's own Marshal binary
// format, which would mean either a net-new Go Marshal encoder or
// shelling out to a real `ruby`/`gem` — neither fits "single deployable
// Go service, no exec." Both are legacy-client-compat paths only (pre-
// 2.x `gem`, or an old deployment pinned to them); deferred, a
// documented gap, not silently dropped.
//
// Neither `versions` (one global, gem-agnostic flat file) nor
// `info/<gem>` embeds a download URL at all — a real client derives a
// .gem's URL itself, from a fixed `gems/<name>-<version>[-<platform>].gem`
// naming convention against whatever source it's configured to use. So,
// unlike Composer's p2 documents, nothing here ever needs URL rewriting.
package rubygems

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"

	"github.com/kurra-dev/kurra/internal/registry"
)

const defaultUpstream = "https://rubygems.org"

// Adapter fetches from an upstream RubyGems-compatible source.
type Adapter struct {
	Upstream string
	Client   *http.Client
	// MaxMetadataBytes caps a buffered index document; zero means
	// registry.DefaultMaxMetadataBytes.
	MaxMetadataBytes int64
}

// New returns an Adapter pointed at the public RubyGems source.
func New() *Adapter {
	return &Adapter{Upstream: defaultUpstream, Client: http.DefaultClient}
}

// NewForUpstream returns an Adapter for one mirror registry's upstream, using
// client (the SSRF-safe upstream client). The adapter holds no state, so it
// is built per request.
func NewForUpstream(upstream string, client *http.Client) *Adapter {
	if client == nil {
		client = http.DefaultClient
	}
	return &Adapter{Upstream: strings.TrimRight(strings.TrimSpace(upstream), "/"), Client: client}
}

var (
	namePattern     = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,127}$`)
	filenamePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.+-]{0,254}\.gem$`)
)

// ValidName reports whether s can be a gem name. A name is put into upstream
// URLs, so anything else is refused.
func ValidName(s string) bool { return namePattern.MatchString(s) }

// ValidFilename reports whether s can be a .gem file name
// ("name-version[-platform].gem"): no path separators, no dot segments.
func ValidFilename(s string) bool {
	return filenamePattern.MatchString(s) && !strings.Contains(s, "..")
}

// validIndexPath reports whether p is one of the compact index documents:
// versions, names or info/<gem>.
func validIndexPath(p string) bool {
	if p == "versions" || p == "names" {
		return true
	}
	name, ok := strings.CutPrefix(p, "info/")
	return ok && ValidName(name)
}

func (a *Adapter) metadataLimit() int64 {
	if a.MaxMetadataBytes > 0 {
		return a.MaxMetadataBytes
	}
	return registry.DefaultMaxMetadataBytes
}

// Name implements registry.Adapter.
func (a *Adapter) Name() string { return "rubygems" }

// UpstreamHost implements cache.upstreamHoster — same reasoning as
// internal/registry/npm's identical method: a tenant-configured private
// gem source (Gemfury, geminabox, ...) gets its own per-upstream
// rate-limit bucket distinct from the shared rubygems.org one.
func (a *Adapter) UpstreamHost() string {
	u, err := url.Parse(a.Upstream)
	if err != nil || u.Host == "" {
		return a.Upstream
	}
	return u.Host
}

// Fetch implements registry.Adapter for a .gem file download. art.Path
// is the exact filename (e.g. "nokogiri-1.15.0-x86_64-linux.gem") —
// internal/api/rubygems.go's route parsing has already validated it, so
// this just resolves it under Upstream + "/gems/".
func (a *Adapter) Fetch(ctx context.Context, art registry.Artifact) (io.ReadCloser, error) {
	return a.fetch(ctx, art, nil)
}

// FetchWithCredential implements registry.CredentialedAdapter, attaching
// a tenant-supplied credential instead of fetching anonymously — the
// public rubygems.org needs none; a private gem source might.
func (a *Adapter) FetchWithCredential(ctx context.Context, art registry.Artifact, cred registry.Credential) (io.ReadCloser, error) {
	return a.fetch(ctx, art, &cred)
}

func (a *Adapter) fetch(ctx context.Context, art registry.Artifact, cred *registry.Credential) (io.ReadCloser, error) {
	if !ValidFilename(art.Path) {
		return nil, fmt.Errorf("rubygems: invalid gem file name %q", art.Path)
	}
	reqURL := fmt.Sprintf("%s/gems/%s", a.Upstream, art.Path)

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, reqURL, nil)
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

// FetchMetadata implements registry.MetadataAdapter, live-proxying
// `versions` (art.Path == "versions", art.Name empty — one global,
// gem-agnostic document, same "empty Name" convention NuGet's own
// service-index Artifact uses) and `info/<gem>` (art.Path ==
// "info/"+name). art.Path is whichever of those
// internal/api/rubygems.go's route parsing resolved, same
// single-shape-keyed-by-Path convention as apt/composer/rpm's own
// FetchMetadata.
func (a *Adapter) FetchMetadata(ctx context.Context, art registry.Artifact, cred *registry.Credential, etag string) (registry.MetadataResult, error) {
	if !validIndexPath(art.Path) {
		return registry.MetadataResult{}, fmt.Errorf("rubygems: invalid index path %q", art.Path)
	}
	reqURL := fmt.Sprintf("%s/%s", a.Upstream, art.Path)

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

// Exists implements registry.ExistenceAdapter with the gem's compact-index
// request (GET {upstream}/info/{name}), in exactly the spelling art.Name has.
// 200 is found; 404, 410 and 451, which bundler reads as "no such gem", are
// not found; any other status is an *registry.ErrUpstreamStatus.
func (a *Adapter) Exists(ctx context.Context, art registry.Artifact, cred *registry.Credential) (bool, error) {
	if !ValidName(art.Name) {
		return false, nil
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, a.Upstream+"/info/"+art.Name, nil)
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
