// Package nuget is a registry.Adapter for the package content of a NuGet v3
// feed (the flat container) and a registry.MetadataAdapter for its live
// documents: the service index, the per-package version list and the
// registration hive. Search is proxied with Search. A feed keeps those at
// locations its service index names, so an Adapter is bound to the service
// index URL of one mirror registry and finds the rest from it (Discover).
// Request parsing is in internal/api's nuget.go instead.
package nuget

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/kurra-dev/kurra/internal/registry"
)

const (
	defaultUpstream      = "https://api.nuget.org/v3-flatcontainer"
	defaultIndexUpstream = "https://api.nuget.org/v3/index.json"
)

// Paths of the documents FetchMetadata serves, as the Path of an Artifact. The
// service index is the Artifact with no Name; a version list is an Artifact
// with a Name and an empty Path (or VersionsPath); a registration document
// has one of the two registration directories as the start of its Path.
const (
	IndexPath              = "v3/index.json"
	VersionsPath           = "index.json"
	RegistrationDir        = "registration/"
	RegistrationSemVer2Dir = "registration-semver2/"
)

// ErrNotOffered is returned when the upstream's service index has no resource
// for what was asked, such as a search service.
var ErrNotOffered = errors.New("nuget: the upstream does not offer this resource")

// Adapter fetches .nupkg files from a flat container and live documents from a
// NuGet v3 feed.
type Adapter struct {
	// Upstream is the flat container's base URL, used when Discover is nil.
	Upstream string
	// IndexUpstream is the URL of the feed's v3 service index, the only
	// origin the credential is sent to when Discover is set.
	IndexUpstream string
	Client        *http.Client
	// MaxMetadataBytes caps a buffered document; zero means
	// registry.DefaultMaxMetadataBytes.
	MaxMetadataBytes int64
	// RateHost, when set, is the key the gateway rate-limits this adapter's
	// requests under instead of the index's host.
	RateHost string
	// Discover returns the resources of the upstream's service index. When
	// nil, only Upstream is known.
	Discover func(ctx context.Context) (Resources, error)
	// TimestampRoots are the roots a timestamp authority's certificate must
	// chain to when a package was signed with a certificate that has since
	// expired; nil means the system's roots.
	TimestampRoots *x509.CertPool
	// Now is the time signatures are judged at; nil means time.Now.
	Now func() time.Time
}

// New returns an Adapter pointed at the public NuGet flat-container host
// and service index.
func New() *Adapter {
	return &Adapter{Upstream: defaultUpstream, IndexUpstream: defaultIndexUpstream, Client: http.DefaultClient}
}

// NewForUpstream returns an Adapter for the mirror registry whose service
// index is at indexURL, fetching through client (the SSRF-safe upstream
// client). It holds no state beyond its fields, so it is built per request;
// set Discover before fetching anything but the service index.
func NewForUpstream(indexURL string, client *http.Client) *Adapter {
	if client == nil {
		client = http.DefaultClient
	}
	return &Adapter{IndexUpstream: strings.TrimSpace(indexURL), Client: client}
}

// Name implements registry.Adapter.
func (a *Adapter) Name() string { return "nuget" }

// UpstreamHost implements cache.upstreamHoster: the host requests go to, so
// each upstream has its own rate-limit bucket.
func (a *Adapter) UpstreamHost() string {
	if a.RateHost != "" {
		return a.RateHost
	}
	for _, raw := range []string{a.IndexUpstream, a.Upstream} {
		if u, err := url.Parse(raw); err == nil && u.Host != "" {
			return u.Host
		}
	}
	return a.IndexUpstream
}

func (a *Adapter) metadataLimit() int64 {
	if a.MaxMetadataBytes > 0 {
		return a.MaxMetadataBytes
	}
	return registry.DefaultMaxMetadataBytes
}

func (a *Adapter) resources(ctx context.Context) (Resources, error) {
	if a.Discover != nil {
		return a.Discover(ctx)
	}
	if a.Upstream != "" {
		return Resources{PackageBase: withSlash(a.Upstream)}, nil
	}
	return Resources{}, ErrNoPackageBase
}

// credentialFor returns cred when it may be sent to target: with discovery,
// only to the service index's own origin, never to a host the index names.
func (a *Adapter) credentialFor(target string, cred *registry.Credential) *registry.Credential {
	if cred == nil || a.Discover == nil {
		return cred
	}
	return a.indexOriginCredential(target, cred)
}

// indexOriginCredential returns cred when target is on the service index's
// own origin, and nil otherwise.
func (a *Adapter) indexOriginCredential(target string, cred *registry.Credential) *registry.Credential {
	if cred == nil {
		return nil
	}
	t, err := url.Parse(target)
	if err != nil {
		return nil
	}
	base, err := url.Parse(a.IndexUpstream)
	if err != nil || base.Host == "" {
		return nil
	}
	if strings.EqualFold(t.Scheme, base.Scheme) && strings.EqualFold(t.Host, base.Host) {
		return cred
	}
	return nil
}

// Fetch implements registry.Adapter.
func (a *Adapter) Fetch(ctx context.Context, art registry.Artifact) (io.ReadCloser, error) {
	return a.fetch(ctx, art, nil)
}

// FetchWithCredential implements registry.CredentialedAdapter, attaching a
// tenant-supplied credential instead of fetching anonymously. The credential
// is sent only to the service index's own origin.
func (a *Adapter) FetchWithCredential(ctx context.Context, art registry.Artifact, cred registry.Credential) (io.ReadCloser, error) {
	return a.fetch(ctx, art, &cred)
}

func (a *Adapter) fetch(ctx context.Context, art registry.Artifact, cred *registry.Credential) (io.ReadCloser, error) {
	if !validContentPath(art.Name, art.Path) {
		return nil, fmt.Errorf("nuget: invalid package path %q", art.Name+"/"+art.Path)
	}
	res, err := a.resources(ctx)
	if err != nil {
		return nil, err
	}
	target := res.PackageBase + art.Name + "/" + art.Path

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return nil, err
	}
	if cred = a.credentialFor(target, cred); cred != nil {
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

func validContentPath(name, path string) bool {
	if !ValidID(name) {
		return false
	}
	for _, seg := range strings.Split(path, "/") {
		if !ValidVersion(seg) {
			return false
		}
	}
	return true
}

// ValidRegistrationRest reports whether rest is what may follow the id in a
// registration URL: index.json, page/{lower}/{upper}.json or {version}.json.
func ValidRegistrationRest(rest string) bool {
	parts := strings.Split(rest, "/")
	for _, p := range parts {
		if !ValidVersion(p) {
			return false
		}
	}
	switch {
	case rest == "index.json":
		return true
	case len(parts) == 3:
		return parts[0] == "page" && strings.HasSuffix(parts[2], ".json")
	case len(parts) == 1:
		return strings.HasSuffix(rest, ".json")
	}
	return false
}

// FetchMetadata implements registry.MetadataAdapter, live-proxying one of
// three documents depending on art:
//   - art.Name == "" fetches the v3 service index from IndexUpstream, a single
//     document with no package identity; the caller builds an Artifact with an
//     empty Name for this call.
//   - a Path in one of the registration directories fetches that registration
//     document of package art.Name from the upstream's matching hive.
//   - any other art fetches the package's flat-container version list,
//     lowercased as the flat-container protocol requires.
//
// A response of the gzipped kind some hives are stored in is decompressed.
func (a *Adapter) FetchMetadata(ctx context.Context, art registry.Artifact, cred *registry.Credential, etag string) (registry.MetadataResult, error) {
	target := a.IndexUpstream
	if art.Name != "" {
		if !ValidID(art.Name) {
			return registry.MetadataResult{}, fmt.Errorf("nuget: invalid package id %q", art.Name)
		}
		res, err := a.resources(ctx)
		if err != nil {
			return registry.MetadataResult{}, err
		}
		id := strings.ToLower(art.Name)
		switch {
		case strings.HasPrefix(art.Path, RegistrationDir), strings.HasPrefix(art.Path, RegistrationSemVer2Dir):
			base, rest := res.Registration, strings.TrimPrefix(art.Path, RegistrationDir)
			if strings.HasPrefix(art.Path, RegistrationSemVer2Dir) {
				base, rest = res.RegistrationSemVer2, strings.TrimPrefix(art.Path, RegistrationSemVer2Dir)
			}
			if base == "" {
				return registry.MetadataResult{}, ErrNotOffered
			}
			if !ValidRegistrationRest(rest) {
				return registry.MetadataResult{}, fmt.Errorf("nuget: invalid registration path %q", art.Path)
			}
			target = base + id + "/" + rest
		case art.Path == "" || art.Path == VersionsPath:
			target = res.PackageBase + id + "/index.json"
		default:
			return registry.MetadataResult{}, fmt.Errorf("nuget: invalid metadata path %q", art.Path)
		}
	}
	return a.get(ctx, target, cred, etag)
}

// Search queries the upstream's search service, or its autocomplete service
// when autocomplete is true, with params. The credential is sent only when
// the service is on the index's own origin.
func (a *Adapter) Search(ctx context.Context, autocomplete bool, params url.Values, cred *registry.Credential) (registry.MetadataResult, error) {
	res, err := a.resources(ctx)
	if err != nil {
		return registry.MetadataResult{}, err
	}
	target := res.Search
	if autocomplete {
		target = res.Autocomplete
	}
	if target == "" {
		return registry.MetadataResult{}, ErrNotOffered
	}
	u, err := url.Parse(target)
	if err != nil {
		return registry.MetadataResult{}, err
	}
	q := u.Query()
	for k, vs := range params {
		q[k] = vs
	}
	u.RawQuery = q.Encode()
	return a.get(ctx, u.String(), cred, "")
}

func (a *Adapter) get(ctx context.Context, target string, cred *registry.Credential, etag string) (registry.MetadataResult, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return registry.MetadataResult{}, err
	}
	if cred = a.credentialFor(target, cred); cred != nil {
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
	if resp.StatusCode == http.StatusOK && len(body) > 2 && body[0] == 0x1f && body[1] == 0x8b {
		zr, err := gzip.NewReader(bytes.NewReader(body))
		if err != nil {
			return registry.MetadataResult{}, err
		}
		if body, err = registry.ReadAllBounded(zr, -1, a.metadataLimit()); err != nil {
			return registry.MetadataResult{}, err
		}
	}
	return registry.MetadataResult{StatusCode: resp.StatusCode, Body: body, ContentType: resp.Header.Get("Content-Type"), ETag: resp.Header.Get("ETag")}, nil
}

// existsBodyLimit bounds how much of a probe response is read before the
// connection is dropped; the version list itself is not used.
const existsBodyLimit = 32 << 10

// Exists implements registry.ExistenceAdapter with the flat container's
// version list of the lowercased id (GET {PackageBaseAddress}{id}/index.json).
// An adapter with no discovery of its own reads the flat container's address
// from the service index first, so the probe is two requests; the credential
// then goes only to the service index's own origin. 200 is found, 404 is not
// found, any other status is an *registry.ErrUpstreamStatus.
func (a *Adapter) Exists(ctx context.Context, art registry.Artifact, cred *registry.Credential) (bool, error) {
	if !ValidID(art.Name) {
		return false, nil
	}
	own := a.Discover == nil && a.Upstream == ""
	var res Resources
	var err error
	if own {
		res, err = a.fetchResources(ctx, art, cred)
	} else {
		res, err = a.resources(ctx)
	}
	if err != nil {
		return false, err
	}
	target := res.PackageBase + strings.ToLower(art.Name) + "/" + VersionsPath
	if own {
		cred = a.indexOriginCredential(target, cred)
	} else {
		cred = a.credentialFor(target, cred)
	}
	resp, err := a.probeGet(ctx, target, cred)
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

// fetchResources reads the resources of the service index at IndexUpstream
// with cred, which the index's own origin receives.
func (a *Adapter) fetchResources(ctx context.Context, art registry.Artifact, cred *registry.Credential) (Resources, error) {
	resp, err := a.probeGet(ctx, a.IndexUpstream, cred)
	if err != nil {
		return Resources{}, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return Resources{}, registry.NewErrUpstreamStatus(art, resp)
	}
	body, err := registry.ReadAllBounded(resp.Body, resp.ContentLength, a.metadataLimit())
	if err != nil {
		return Resources{}, err
	}
	return ParseServiceIndex(body)
}

func (a *Adapter) probeGet(ctx context.Context, target string, cred *registry.Credential) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return nil, err
	}
	if cred != nil {
		registry.ApplyCredential(req, *cred)
	}
	return a.Client.Do(req)
}

var (
	_ registry.Adapter             = (*Adapter)(nil)
	_ registry.CredentialedAdapter = (*Adapter)(nil)
	_ registry.MetadataAdapter     = (*Adapter)(nil)
	_ registry.ExistenceAdapter    = (*Adapter)(nil)
)
