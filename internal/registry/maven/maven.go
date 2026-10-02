// Package maven is a registry.Adapter for the Maven 2 repository layout
// (repo1.maven.org), plus a registry.MetadataAdapter for maven-metadata.xml
// (live-proxied, mutable — see the architecture doc's "Metadata is
// proxied live" decision). Unlike npm/PyPI/NuGet there's no registry API
// to speak — the layout itself is the protocol, so Fetch just requests
// art.Path verbatim. Request parsing (metadata-path detection, Maven 2
// layout parsing) lives in internal/api's maven.go instead.
package maven

import (
	"context"
	"io"
	"net/http"
	"net/url"

	"github.com/kurra-dev/kurra/internal/registry"
)

const defaultUpstream = "https://repo1.maven.org/maven2"

// Adapter fetches artifact files from a Maven 2 layout repository.
type Adapter struct {
	Upstream string
	Client   *http.Client
	// MaxMetadataBytes caps a buffered metadata body; zero means DefaultMaxMetadataBytes.
	MaxMetadataBytes int64
}

// DefaultMaxMetadataBytes bounds maven-metadata.xml and its checksums (UP-MVN-07);
// the 16 MiB figure is the plan's, not measured against a real repository (UNVERIFIED).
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

// Name implements registry.Adapter.
func (a *Adapter) Name() string { return "maven" }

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

func (a *Adapter) fetch(ctx context.Context, art registry.Artifact, cred *registry.Credential) (io.ReadCloser, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, a.upstreamURL(art.Path), nil)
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
		return nil, &registry.ErrUpstreamStatus{Artifact: art, StatusCode: resp.StatusCode}
	}
	return resp.Body, nil
}

// upstreamURL percent-encodes path onto a.Upstream, so a reserved
// character in it stays part of the path (UP-MVN-09).
func (a *Adapter) upstreamURL(path string) string {
	return a.Upstream + "/" + (&url.URL{Path: path}).EscapedPath()
}

var (
	_ registry.Adapter             = (*Adapter)(nil)
	_ registry.CredentialedAdapter = (*Adapter)(nil)
	_ registry.MetadataAdapter     = (*Adapter)(nil)
)
