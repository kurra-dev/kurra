// Package cargo is a registry.Adapter for the .crate downloads of a Cargo
// mirror and a registry.MetadataAdapter for its sparse-index files and its
// config.json. A sparse registry keeps its index at one location and
// announces where crates are downloaded from in config.json ("dl"), which for
// crates.io is a different host (the download CDN), so the adapter holds both
// locations. The handlers in internal/api's cargo.go build one per mirror
// registry from the registry's upstream URL.
package cargo

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"

	"github.com/kurra-dev/kurra/internal/registry"
)

// defaultUpstream is crates.io's download CDN. Its sparse-index config.json
// advertises this as "dl" with no markers, which per
// https://doc.rust-lang.org/cargo/reference/registry-index.html means
// cargo (and this adapter) append /{crate}/{version}/download themselves.
const defaultUpstream = "https://static.crates.io/crates"

// defaultIndexUpstream is crates.io's sparse-index host.
const defaultIndexUpstream = "https://index.crates.io"

// ConfigPath is the Path of the artifact that stands for an index's
// config.json, which belongs to the registry and not to a crate.
const ConfigPath = "config.json"

// ErrNoDownloadURL is returned when the download location of a crate cannot
// be built: no location was announced, it is not an http(s) URL, or it needs
// a checksum that is not known.
var ErrNoDownloadURL = errors.New("cargo: no usable download location")

// Adapter fetches sparse-index files and config.json from IndexUpstream and
// .crate files from the location Upstream describes.
type Adapter struct {
	// Upstream is the download location: the "dl" of the index's
	// config.json. Markers {crate}, {version}, {prefix}, {lowerprefix} and
	// {sha256-checksum} are substituted; without any marker
	// /{crate}/{version}/download is appended.
	Upstream string
	// IndexUpstream is the base URL of the sparse index.
	IndexUpstream string
	Client        *http.Client
	// MaxMetadataBytes caps a buffered index file or config.json; zero
	// means registry.DefaultMaxMetadataBytes.
	MaxMetadataBytes int64
}

// New returns an Adapter pointed at the public crates.io.
func New() *Adapter {
	return &Adapter{Upstream: defaultUpstream, IndexUpstream: defaultIndexUpstream, Client: http.DefaultClient}
}

// NewForUpstream returns an Adapter for a mirror registry's sparse index at
// indexURL ("sparse+" and a trailing slash are ignored), fetching through
// client. Its download location is unknown until WithDownload sets it from
// the index's config.json.
func NewForUpstream(indexURL string, client *http.Client) *Adapter {
	if client == nil {
		client = http.DefaultClient
	}
	return &Adapter{IndexUpstream: NormalizeIndexURL(indexURL), Client: client}
}

// NormalizeIndexURL strips the "sparse+" marker Cargo puts in front of a
// sparse index URL, and trailing slashes.
func NormalizeIndexURL(u string) string {
	return strings.TrimRight(strings.TrimPrefix(strings.TrimSpace(u), "sparse+"), "/")
}

// WithDownload returns a copy that downloads crates from the location dl
// describes (the "dl" value of the index's config.json).
func (a *Adapter) WithDownload(dl string) *Adapter {
	c := *a
	c.Upstream = dl
	return &c
}

func (a *Adapter) metadataLimit() int64 {
	if a.MaxMetadataBytes > 0 {
		return a.MaxMetadataBytes
	}
	return registry.DefaultMaxMetadataBytes
}

// Name implements registry.Adapter.
func (a *Adapter) Name() string { return "cargo" }

// UpstreamHost implements cache.upstreamHoster: the host requests go to, so
// each upstream has its own rate-limit bucket. An adapter that downloads from
// a host other than the index's (crates.io's CDN) is limited by that host.
func (a *Adapter) UpstreamHost() string {
	if a.Upstream != "" {
		if u, err := url.Parse(a.Upstream); err == nil && u.Host != "" {
			return u.Host
		}
	}
	if u, err := url.Parse(a.IndexUpstream); err == nil && u.Host != "" {
		return u.Host
	}
	return a.IndexUpstream
}

// Fetch implements registry.Adapter.
func (a *Adapter) Fetch(ctx context.Context, art registry.Artifact) (io.ReadCloser, error) {
	return a.fetch(ctx, art, nil)
}

// FetchWithCredential implements registry.CredentialedAdapter, attaching a
// tenant-supplied credential instead of fetching anonymously. The credential
// belongs to the index's origin: a crate downloaded from another origin is
// fetched without it.
func (a *Adapter) FetchWithCredential(ctx context.Context, art registry.Artifact, cred registry.Credential) (io.ReadCloser, error) {
	return a.fetch(ctx, art, &cred)
}

var _ registry.ClientVerifier = (*Adapter)(nil)

// ClientVerifies implements registry.ClientVerifier: cargo checks a crate
// against the cksum its index entry gives, which the request carries.
func (a *Adapter) ClientVerifies(art registry.Artifact) bool {
	return strings.HasSuffix(art.Path, ".crate") && art.ExpectedSHA256 != ""
}

// DownloadURL is where art's .crate is downloaded from. art.ExpectedSHA256
// fills the {sha256-checksum} marker.
func (a *Adapter) DownloadURL(art registry.Artifact) (string, error) {
	return downloadURL(a.Upstream, art.Name, art.Version, art.ExpectedSHA256)
}

func downloadURL(template, name, version, cksum string) (string, error) {
	if template == "" || name == "" || version == "" {
		return "", ErrNoDownloadURL
	}
	prefix := dirPrefix(name)
	if strings.Contains(template, "{sha256-checksum}") && cksum == "" {
		return "", fmt.Errorf("%w: the location needs a checksum the index does not give", ErrNoDownloadURL)
	}
	markers := []string{"{crate}", "{version}", "{prefix}", "{lowerprefix}", "{sha256-checksum}"}
	target := template
	hasMarker := false
	for _, m := range markers {
		if strings.Contains(target, m) {
			hasMarker = true
		}
	}
	if !hasMarker {
		target = strings.TrimRight(target, "/") + "/{crate}/{version}/download"
	}
	target = strings.NewReplacer(
		"{crate}", url.PathEscape(name),
		"{version}", url.PathEscape(version),
		"{prefix}", prefix,
		"{lowerprefix}", strings.ToLower(prefix),
		"{sha256-checksum}", url.PathEscape(cksum),
	).Replace(target)

	u, err := url.Parse(target)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil {
		return "", ErrNoDownloadURL
	}
	return target, nil
}

func (a *Adapter) fetch(ctx context.Context, art registry.Artifact, cred *registry.Credential) (io.ReadCloser, error) {
	target, err := a.DownloadURL(art)
	if err != nil {
		return nil, err
	}
	if cred != nil && !sameOrigin(target, a.IndexUpstream) {
		cred = nil
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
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
	return registry.WithSize(resp), nil
}

// sameOrigin reports whether two URLs share scheme and host.
func sameOrigin(a, b string) bool {
	ua, err := url.Parse(a)
	if err != nil {
		return false
	}
	ub, err := url.Parse(b)
	if err != nil {
		return false
	}
	return strings.EqualFold(ua.Scheme, ub.Scheme) && strings.EqualFold(ua.Host, ub.Host)
}

// FetchMetadata implements registry.MetadataAdapter, fetching art.Name's
// sparse-index file from IndexUpstream, or the index's config.json when
// art.Path is ConfigPath. The index file lines carry no upstream URLs, so
// there is nothing for the caller to rewrite there.
func (a *Adapter) FetchMetadata(ctx context.Context, art registry.Artifact, cred *registry.Credential, etag string) (registry.MetadataResult, error) {
	target := a.IndexUpstream + "/" + IndexPath(art.Name)
	if art.Path == ConfigPath {
		target = a.IndexUpstream + "/" + ConfigPath
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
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
		return registry.NotModifiedResult(resp), nil
	}

	body, err := registry.ReadAllBounded(resp.Body, resp.ContentLength, a.metadataLimit())
	if err != nil {
		return registry.MetadataResult{}, err
	}
	return registry.MetadataResultFrom(resp, body), nil
}

// existsBodyLimit bounds how much of a probe response is read before the
// connection is dropped; the body itself is not used.
const existsBodyLimit = 32 << 10

// Exists implements registry.ExistenceAdapter with the crate's index-file
// request (GET {index}/{prefix}/{name}), exactly the spelling art.Name has
// apart from case. 200 is found; 404, 410 and 451, which cargo itself reads
// as "no such crate", are not found; any other status is an
// *registry.ErrUpstreamStatus.
func (a *Adapter) Exists(ctx context.Context, art registry.Artifact, cred *registry.Credential) (bool, error) {
	if !ValidName(art.Name) {
		return false, nil
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, a.IndexUpstream+"/"+IndexPath(art.Name), nil)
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

// IndexPath computes a crate's sparse-index path from its name, per
// https://doc.rust-lang.org/cargo/reference/registry-index.html: 1- and
// 2-character names sit directly under a directory named for their
// length, 3-character names get an extra directory for their first
// character, and longer names nest under their first four characters
// split into two two-character directories. Always lowercase, regardless
// of the crate's own name. Exported so internal/api's handlers can validate
// a request path against the same rules FetchMetadata uses to build one.
func IndexPath(name string) string {
	lower := strings.ToLower(name)
	if lower == "" {
		return ""
	}
	return dirPrefix(lower) + "/" + lower
}

// dirPrefix is the directory part of a crate's index path (the {prefix}
// marker), in the case name has.
func dirPrefix(name string) string {
	switch len(name) {
	case 0:
		return ""
	case 1:
		return "1"
	case 2:
		return "2"
	case 3:
		return "3/" + name[:1]
	default:
		return name[:2] + "/" + name[2:4]
	}
}

// ValidName reports whether s can be a crate name: ASCII letters, digits,
// '-' and '_', as crates.io requires. A name is put into URLs and storage
// keys, so anything else is refused outright.
func ValidName(s string) bool {
	if s == "" || len(s) > 64 {
		return false
	}
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_':
		default:
			return false
		}
	}
	return true
}

// ValidVersion reports whether s can be a crate version: the characters of a
// semantic version, with no path separators or dot segments.
func ValidVersion(s string) bool {
	if s == "" || len(s) > 128 || strings.Contains(s, "..") {
		return false
	}
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '.', r == '+':
		default:
			return false
		}
	}
	return true
}

var (
	_ registry.Adapter             = (*Adapter)(nil)
	_ registry.CredentialedAdapter = (*Adapter)(nil)
	_ registry.MetadataAdapter     = (*Adapter)(nil)
	_ registry.ExistenceAdapter    = (*Adapter)(nil)
)
