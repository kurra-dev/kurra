// Package terraform is a registry.Adapter for the provider and module archives
// of a Terraform mirror registry, and a registry.MetadataAdapter for its
// service discovery document, version lists and download metadata. Each
// Adapter is bound to one mirror registry: its upstream URL, the provider and
// module service locations that registry's discovery document names, and the
// registry's id, which scopes what is verified and cached for it.
//
// A provider or module archive's location is not derivable from its name and
// version: the provider protocol's download-metadata document returns an
// opaque download_url (typically releases.hashicorp.com, but not required to be
// the registry's own host), and the module protocol's download endpoint returns
// a go-getter source string. internal/api's Terraform handlers put that URL
// into a signed token (see MirrorTarget) in kurra's own download route, and the
// archive handlers decode the token once, at the HTTP layer, and build the
// registry.Artifact whose Path is the plain upstream URL, never the token: the
// token's expiry would otherwise make every request for the same archive cache
// separately.
//
// The registry's credential is attached only to requests for the registry's
// own origin. A download location on any other host (a CDN, a release server)
// is fetched anonymously, because the metadata that named it is not trusted
// with the credential.
package terraform

import (
	"context"
	"io"
	"net/http"
	"net/url"
	"strings"

	"github.com/kurra-dev/kurra/internal/registry"
)

// Adapter fetches from one Terraform registry.
type Adapter struct {
	Client *http.Client

	// Upstream is the registry's base URL, the one discovery is requested
	// from and the only origin its credential is sent to.
	Upstream string

	// ProvidersURL and ModulesURL are the locations of the provider and
	// module services, absolute and without a trailing slash, as the
	// registry's discovery document names them. Empty means the registry
	// does not offer that service. WithServices sets them.
	ProvidersURL string
	ModulesURL   string

	// RegistryID scopes the verified SHA256SUMS this adapter remembers, so
	// two registries that serve the same provider address never share one.
	RegistryID string

	// Attestations records a successful provider-archive signature
	// verification, if set. A provider archive still verifies and a failed
	// check still blocks it either way.
	Attestations AttestationRecorder

	// MaxFetchBytes caps each small upstream read (download-metadata,
	// SHASUMS, its signature); zero means DefaultMaxFetchBytes.
	MaxFetchBytes int64

	// MaxMetadataBytes caps a buffered discovery, version list or
	// download-metadata document; zero means registry.DefaultMaxMetadataBytes.
	MaxMetadataBytes int64
}

// DefaultMaxFetchBytes is the 1 MiB cap on download-metadata, SHASUMS and
// signature reads; a SHASUMS file is a few KB.
const DefaultMaxFetchBytes int64 = 1 << 20

func (a *Adapter) fetchLimit() int64 {
	if a.MaxFetchBytes > 0 {
		return a.MaxFetchBytes
	}
	return DefaultMaxFetchBytes
}

func (a *Adapter) metadataLimit() int64 {
	if a.MaxMetadataBytes > 0 {
		return a.MaxMetadataBytes
	}
	return registry.DefaultMaxMetadataBytes
}

// New returns an Adapter with no upstream, for the adapter manager. Requests
// are served by adapters NewForUpstream builds per mirror registry.
func New() *Adapter {
	return &Adapter{Client: http.DefaultClient}
}

// NewForUpstream returns an Adapter for the mirror registry whose base URL is
// upstream, fetching through client (the SSRF-safe upstream client). Its
// service locations are unknown until WithServices sets them from the
// registry's discovery document.
func NewForUpstream(upstream string, client *http.Client) *Adapter {
	if client == nil {
		client = http.DefaultClient
	}
	return &Adapter{Client: client, Upstream: strings.TrimRight(strings.TrimSpace(upstream), "/")}
}

// ValidUpstream reports whether u can be the base URL of a registry: an http
// or https URL with a host and no credentials in it.
func ValidUpstream(u string) bool {
	p, err := url.Parse(strings.TrimSpace(u))
	return err == nil && (p.Scheme == "http" || p.Scheme == "https") && p.Host != "" && p.User == nil
}

// WithServices returns a copy that talks to the provider and module services
// at the given locations.
func (a *Adapter) WithServices(providers, modules string) *Adapter {
	c := *a
	c.ProvidersURL = strings.TrimRight(providers, "/")
	c.ModulesURL = strings.TrimRight(modules, "/")
	return &c
}

// WithRegistryID returns a copy scoped to the registry with the given id.
func (a *Adapter) WithRegistryID(id string) *Adapter {
	c := *a
	c.RegistryID = id
	return &c
}

// WithAttestations returns a copy that records provider verifications to r.
func (a *Adapter) WithAttestations(r AttestationRecorder) *Adapter {
	c := *a
	c.Attestations = r
	return &c
}

// Name implements registry.Adapter.
func (a *Adapter) Name() string { return "terraform" }

// UpstreamHost implements cache.upstreamHoster: the host requests go to, so
// each registry has its own rate-limit bucket.
func (a *Adapter) UpstreamHost() string {
	if u, err := url.Parse(a.Upstream); err == nil && u.Host != "" {
		return u.Host
	}
	return a.Upstream
}

// SetSigningKey sets the key the download tokens are signed with, a thin
// wrapper around registry.SetOpaqueURLSigningKey; see that function's doc for
// the operational detail (call once at startup, the same key on every
// instance of a highly available deployment).
func SetSigningKey(key []byte) {
	registry.SetOpaqueURLSigningKey(key)
}

// Fetch implements registry.Adapter, anonymously. art.Path is the plain
// upstream URL: the archive handlers already decoded the signed token (see the
// package doc) before building art, so Fetch trusts it directly.
//
// A provider archive (art.Name "providers/{namespace}/{type}", art.Platform
// set) is verified against its SHA256SUMS and signature before being returned
// at all; see attestation.go. Other files, a module archive, SHA256SUMS and
// its signature among them, are passed through.
func (a *Adapter) Fetch(ctx context.Context, art registry.Artifact) (io.ReadCloser, error) {
	return a.fetch(ctx, art, nil)
}

// FetchWithCredential implements registry.CredentialedAdapter. The credential
// belongs to the registry's origin: a file on another origin is fetched
// without it.
func (a *Adapter) FetchWithCredential(ctx context.Context, art registry.Artifact, cred registry.Credential) (io.ReadCloser, error) {
	return a.fetch(ctx, art, &cred)
}

func (a *Adapter) fetch(ctx context.Context, art registry.Artifact, cred *registry.Credential) (io.ReadCloser, error) {
	if namespace, typ, ok := ParseProviderName(art.Name); ok && art.Platform != "" {
		return a.fetchVerifiedProviderArchive(ctx, art, namespace, typ, cred)
	}
	resp, err := a.do(ctx, art.Path, cred)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		_ = resp.Body.Close()
		return nil, registry.NewErrUpstreamStatus(art, resp)
	}
	return registry.WithSize(resp), nil
}

// do requests target, with cred only when target is on the registry's origin.
func (a *Adapter) do(ctx context.Context, target string, cred *registry.Credential) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return nil, err
	}
	if cred != nil && a.sameOrigin(target) {
		registry.ApplyCredential(req, *cred)
	}
	return a.Client.Do(req)
}

// sameOrigin reports whether target has the registry's scheme and host (port
// included).
func (a *Adapter) sameOrigin(target string) bool {
	t, err := url.Parse(target)
	if err != nil {
		return false
	}
	base, err := url.Parse(a.Upstream)
	if err != nil || base.Host == "" {
		return false
	}
	return strings.EqualFold(t.Scheme, base.Scheme) && strings.EqualFold(t.Host, base.Host)
}

var (
	_ registry.Adapter             = (*Adapter)(nil)
	_ registry.CredentialedAdapter = (*Adapter)(nil)
	_ registry.MetadataAdapter     = (*Adapter)(nil)
)
