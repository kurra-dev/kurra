// Package gomod is a registry.Adapter for a specific module version's
// content on a Go module proxy, plus a registry.MetadataAdapter for the
// live-proxied @latest/@v/list listing endpoints. @latest and @v/list are
// mutable — new versions get published — so they're never cached; only
// .info/.mod/.zip for an already-known version are immutable per the
// GOPROXY protocol (https://go.dev/ref/mod#goproxy-protocol) and safe to
// cache. Request parsing (which of @latest/@v/list/@v/{version}.{ext} a
// path is) lives in internal/api's gomod.go instead.
package gomod

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"

	"github.com/kurra-dev/kurra/internal/gomodpath"
	"github.com/kurra-dev/kurra/internal/registry"
)

const defaultUpstream = "https://proxy.golang.org"

// defaultMaxMetadataBytes caps a buffered @latest or @v/list document; both
// are tiny in practice.
const defaultMaxMetadataBytes int64 = 8 << 20

// Adapter fetches a module version's .info/.mod/.zip content from an
// upstream Go module proxy.
type Adapter struct {
	Upstream string
	Client   *http.Client
	// MaxMetadataBytes caps a buffered @latest or @v/list document; zero
	// means defaultMaxMetadataBytes.
	MaxMetadataBytes int64
	// ChecksumDB judges downloaded modules; nil means the public checksum
	// database for the public proxy and none for any other upstream.
	ChecksumDB *ChecksumDB
}

// New returns an Adapter pointed at the public Go module proxy.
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

// Name implements registry.Adapter.
func (a *Adapter) Name() string { return "go" }

// UpstreamHost implements cache.upstreamHoster: the host requests go to, so
// each upstream has its own rate-limit bucket.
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
	return defaultMaxMetadataBytes
}

// ObjectKey is the key, below a mirror's storage prefix, of a module file. It
// is built from the escaped spelling, so a file cached earlier is still found
// and two modules that differ only in letter case never share a key.
func ObjectKey(registryID, modulePath, version, path string) string {
	return registry.Artifact{
		Ecosystem:  "go",
		RegistryID: registryID,
		Name:       gomodpath.Escape(modulePath),
		Version:    gomodpath.Escape(version),
		Path:       path,
	}.CacheKey()
}

// Fetch implements registry.Adapter. art.Name and art.Version are the
// module's own spelling ("github.com/Azure/x"); the adapter writes them in the
// wire spelling, and leaves an already-escaped value as it is. art.Path is one
// of "info", "mod", "zip".
func (a *Adapter) Fetch(ctx context.Context, art registry.Artifact) (io.ReadCloser, error) {
	return a.fetch(ctx, art, nil)
}

// FetchWithCredential implements registry.CredentialedAdapter, attaching a
// tenant-supplied credential instead of fetching anonymously.
func (a *Adapter) FetchWithCredential(ctx context.Context, art registry.Artifact, cred registry.Credential) (io.ReadCloser, error) {
	return a.fetch(ctx, art, &cred)
}

// validMetadataPath reports whether p names a live-proxied document: the
// module's "@latest", its "@v/list", or the ".info" of a version query
// ("@v/master.info").
func validMetadataPath(p string) bool {
	if p == "@latest" || p == "@v/list" {
		return true
	}
	q, ok := strings.CutPrefix(p, "@v/")
	if !ok {
		return false
	}
	q, ok = strings.CutSuffix(q, ".info")
	return ok && q != "" && q != "." && !strings.Contains(q, "/") && !strings.Contains(q, "..")
}

// FetchMetadata implements registry.MetadataAdapter, live-proxying
// art.Name's @latest or @v/list document, or the .info of a version query.
// Unlike Fetch (a release's .info/.mod/.zip, always under @v/), these
// aren't distinguishable from Name/Version alone — art.Path carries which
// one this call is for ("@latest", "@v/list" or "@v/<query>.info", matching
// goModHandler's own suffix check that routes here in the first place). Same
// upstream host as versioned-content downloads (a.Upstream).
func (a *Adapter) FetchMetadata(ctx context.Context, art registry.Artifact, cred *registry.Credential, etag string) (registry.MetadataResult, error) {
	if !validMetadataPath(art.Path) {
		return registry.MetadataResult{}, fmt.Errorf("gomod: invalid metadata path %q", art.Path)
	}
	name := gomodpath.Escape(art.Name)
	if !validName(name) {
		return registry.MetadataResult{}, fmt.Errorf("gomod: invalid module path %q", art.Name)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, a.upstreamURL(name+"/"+gomodpath.Escape(art.Path)), nil)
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

// Exists implements registry.ExistenceAdapter with the module's version list
// request (GET {upstream}/{module}/@v/list). 200 is found, an empty list
// included: the proxy knows the module but has no tagged version. 404 and 410,
// which the go command reads as "no such module", are not found; any other
// status is a *registry.ErrUpstreamStatus.
func (a *Adapter) Exists(ctx context.Context, art registry.Artifact, cred *registry.Credential) (bool, error) {
	name := gomodpath.Escape(art.Name)
	if !validName(name) {
		return false, nil
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, a.upstreamURL(name+"/@v/list"), nil)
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
	case http.StatusNotFound, http.StatusGone:
		return false, nil
	}
	return false, registry.NewErrUpstreamStatus(art, resp)
}

func (a *Adapter) fetch(ctx context.Context, art registry.Artifact, cred *registry.Credential) (io.ReadCloser, error) {
	switch art.Path {
	case "info", "mod", "zip":
	default:
		return nil, fmt.Errorf("gomod: invalid file type %q", art.Path)
	}
	name, version := gomodpath.Escape(art.Name), gomodpath.Escape(art.Version)
	if !validName(name) || version == "" || strings.Contains(version, "/") || strings.Contains(version, "..") {
		return nil, fmt.Errorf("gomod: invalid module %q or version %q", art.Name, art.Version)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, a.upstreamURL(name+"/@v/"+version+"."+art.Path), nil)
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

// validName reports whether s can be put into an upstream URL as an
// (escaped) module path: non-empty, no dot segments, no empty segments.
func validName(s string) bool {
	if s == "" || strings.Contains(s, "..") {
		return false
	}
	for _, e := range strings.Split(s, "/") {
		if e == "" || e == "." {
			return false
		}
	}
	return true
}

// upstreamURL percent-encodes p onto a.Upstream, so a "#", "?" or "%" in
// a version stays part of the path.
func (a *Adapter) upstreamURL(p string) string {
	return a.Upstream + "/" + (&url.URL{Path: p}).EscapedPath()
}

var (
	_ registry.Adapter             = (*Adapter)(nil)
	_ registry.CredentialedAdapter = (*Adapter)(nil)
	_ registry.MetadataAdapter     = (*Adapter)(nil)
	_ registry.ExistenceAdapter    = (*Adapter)(nil)
)

// SumDBHosts are the checksum databases a mirror proxies. Each is a public
// service that takes no credential.
var SumDBHosts = []string{"sum.golang.org", "sum.golang.google.cn"}

// SumDB is a registry.MetadataAdapter for one public checksum database
// (https://go.dev/ref/mod#checksum-database). It never sends a credential:
// the database is public and a mirror's credential belongs to its own
// upstream. art.Path is the request path under the database ("latest",
// "lookup/...", "tile/...").
type SumDB struct {
	// Host is the database's name, also the host it is fetched from.
	Host string
	// BaseURL overrides "https://"+Host (tests only).
	BaseURL string
	Client  *http.Client
	// MaxMetadataBytes caps a buffered response; zero means
	// defaultMaxMetadataBytes.
	MaxMetadataBytes int64
}

// NewSumDB returns a SumDB for host using client (the SSRF-safe upstream
// client).
func NewSumDB(host string, client *http.Client) *SumDB {
	if client == nil {
		client = http.DefaultClient
	}
	return &SumDB{Host: host, Client: client}
}

// Name implements registry.Adapter.
func (s *SumDB) Name() string { return "go" }

// UpstreamHost implements cache.upstreamHoster, so the database has its own
// rate-limit bucket apart from the module proxy's.
func (s *SumDB) UpstreamHost() string { return s.Host }

// Fetch implements registry.Adapter. A database is read through
// FetchMetadata only.
func (s *SumDB) Fetch(context.Context, registry.Artifact) (io.ReadCloser, error) {
	return nil, fmt.Errorf("gomod: checksum database responses are fetched as metadata")
}

// FetchMetadata implements registry.MetadataAdapter. The credential is
// ignored.
func (s *SumDB) FetchMetadata(ctx context.Context, art registry.Artifact, _ *registry.Credential, etag string) (registry.MetadataResult, error) {
	base := s.BaseURL
	if base == "" {
		base = "https://" + s.Host
	}
	u := strings.TrimRight(base, "/") + "/" + (&url.URL{Path: art.Path}).EscapedPath()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return registry.MetadataResult{}, err
	}
	if etag != "" {
		req.Header.Set("If-None-Match", etag)
	}
	resp, err := s.Client.Do(req)
	if err != nil {
		return registry.MetadataResult{}, err
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode == http.StatusNotModified {
		return registry.MetadataResult{StatusCode: http.StatusNotModified, NotModified: true}, nil
	}
	limit := s.MaxMetadataBytes
	if limit <= 0 {
		limit = defaultMaxMetadataBytes
	}
	body, err := registry.ReadAllBounded(resp.Body, resp.ContentLength, limit)
	if err != nil {
		return registry.MetadataResult{}, err
	}
	return registry.MetadataResult{StatusCode: resp.StatusCode, Body: body, ContentType: resp.Header.Get("Content-Type"), ETag: resp.Header.Get("ETag")}, nil
}

var _ registry.MetadataAdapter = (*SumDB)(nil)
