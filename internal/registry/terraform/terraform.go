// Package terraform is a registry.Adapter for Terraform provider and module
// archives. Unlike npm/PyPI/NuGet, a provider or module's download location
// isn't derivable from its name/version — the provider registry protocol's
// download-metadata endpoint returns an opaque download_url (typically
// releases.hashicorp.com, but not required to be), and the module registry
// protocol's download endpoint returns an opaque go-getter source string in
// a response header. internal/api/terraform.go base64url-encodes that
// upstream URL — plus the requesting tenant and a short expiry — into
// kurra's own download route. See EncodeUpstreamURL's doc for the full
// convention, including why the encoded value is HMAC-signed and carries
// tenant identity at all.
//
// That encoded value is a route-authentication artifact, not this
// adapter's cache key: internal/api/terraform.go calls DecodeUpstreamURL
// once, at the HTTP layer, to authenticate the request and recover the
// plain upstream URL, then builds this adapter's registry.Artifact.Path
// from that plain URL — never the token itself. Fetch's doc explains why:
// the embedded expiry would otherwise make every independent request for
// the same upstream URL cache separately.
//
// EncodeUpstreamURL/DecodeUpstreamURL/SetSigningKey are thin,
// purpose-scoped wrappers around registry.EncodeOpaqueUpstreamURL et al
// — internal/registry/composer needs the identical opaque-third-party-URL
// mechanism for dist tarball downloads, so the encoding/signing/expiry
// logic itself lives there now, shared, rather than duplicated per
// ecosystem. See that package's doc for the full convention.
//
// Deliberately does not implement registry.CredentialedAdapter, unlike
// every other ecosystem adapter: the URL Fetch requests is opaque and can
// legitimately point at a third-party host unrelated to the tenant's
// Terraform registry (releases.hashicorp.com, an arbitrary CDN). Attaching
// a tenant's registry credential to that fetch would hand it to whatever
// unrelated host the metadata happened to name. See the architecture doc.
package terraform

import (
	"context"
	"io"
	"net/http"

	"github.com/kurra-dev/kurra/internal/registry"
)

// archiveURLPurpose scopes this package's opaque-URL tokens to
// terraform-archive downloads — see registry.EncodeOpaqueUpstreamURL's
// doc on why a fixed, ecosystem-specific purpose string matters.
const archiveURLPurpose = "terraform-archive"

// Adapter fetches provider/module archives from whatever upstream URL is
// encoded into an Artifact's Path.
type Adapter struct {
	Client *http.Client

	// ProvidersUpstream overrides where a provider archive's signature
	// verification re-fetches download-metadata from (see attestation.go)
	// — a var, not a const, so tests can point it at a fake server, same
	// reason internal/api/terraform.go's terraformProvidersUpstream is a
	// var. Empty means defaultProvidersUpstream.
	ProvidersUpstream string

	// Attestations records a successful provider-archive signature
	// verification, if set — see AttestationRecorder's doc. nil in every
	// build until cmd/kurra wires a concrete recorder; a provider archive
	// still verifies and still blocks a failed check either way.
	Attestations AttestationRecorder

	// MaxFetchBytes caps each small upstream read (download-metadata,
	// SHASUMS, its signature); zero means DefaultMaxFetchBytes.
	MaxFetchBytes int64
}

// DefaultMaxFetchBytes is the plan's 1 MiB cap on download-metadata,
// SHASUMS and signature reads (UP-TF-03); not measured against a real
// registry (UNVERIFIED), though a SHASUMS file is a few KB.
const DefaultMaxFetchBytes int64 = 1 << 20

func (a *Adapter) fetchLimit() int64 {
	if a.MaxFetchBytes > 0 {
		return a.MaxFetchBytes
	}
	return DefaultMaxFetchBytes
}

// New returns an Adapter using http.DefaultClient. There's no single
// "upstream" host to default to — see the package doc.
func New() *Adapter {
	return &Adapter{Client: http.DefaultClient}
}

// Name implements registry.Adapter.
func (a *Adapter) Name() string { return "terraform" }

// SetSigningKey sets the key EncodeUpstreamURL/DecodeUpstreamURL use to
// authenticate an issued archive URL as kurra's own — a thin wrapper
// around registry.SetOpaqueURLSigningKey; see that function's doc for the
// operational detail (call once at startup, same key across every
// instance in an HA deployment).
func SetSigningKey(key []byte) {
	registry.SetOpaqueURLSigningKey(key)
}

// EncodeUpstreamURL is the encoding half of this adapter's Artifact.Path
// convention: since a provider/module archive's real location is an
// opaque URL handed back by upstream (not something reconstructable from
// name/version), internal/api/terraform.go encodes that URL, alongside
// the requesting tenant, into the path segment of kurra's own download
// route — see registry.EncodeOpaqueUpstreamURL's doc for the full
// mechanism (signing, expiry, why tenantID rides along).
//
// tenantID doubles as the archive route's only proof of tenant identity:
// real `terraform` never forwards the registry's stored credentials to
// download_url/X-Terraform-Get, even when kurra rewrites it to point
// back at its own host — it treats that URL as opaque and possibly
// third-party (confirmed against a real `terraform init`, see
// tests/terraform/README.md). So internal/api/terraform.go decodes this
// token directly into an auth.Principal instead of verifying a bearer
// token; the signature is what makes that safe.
func EncodeUpstreamURL(u, tenantID string) string {
	return registry.EncodeOpaqueUpstreamURL(archiveURLPurpose, u, tenantID)
}

// DecodeUpstreamURL reverses EncodeUpstreamURL, rejecting a missing,
// malformed, tampered, or expired token.
func DecodeUpstreamURL(s string) (u, tenantID string, err error) {
	return registry.DecodeOpaqueUpstreamURL(archiveURLPurpose, s)
}

// Fetch implements registry.Adapter. art.Path is expected to be the plain
// upstream URL — internal/api/terraform.go's archive handlers already
// called DecodeUpstreamURL once (as part of authenticating the request off
// the signed {enc} route value; see terraformProviderArchiveHandler's doc)
// before constructing art, so Fetch trusts it directly rather than
// decoding again. Deliberately NOT the signed token itself: that embeds an
// expiry, which would make every independent request for the same
// upstream URL mint a different Path — and therefore a different
// registry.Artifact.CacheKey() — defeating the whole point of caching it.
//
// A provider archive (art.Name "providers/{namespace}/{type}", art.Platform
// set — see terraformProviderArchiveHandler's construction of art) is
// verified against its SHA256SUMS+signature before being returned at all;
// see attestation.go's package doc for why, and
// fetchVerifiedProviderArchive for how. A module archive has no such
// scheme to verify against and falls through to the plain fetch below,
// same as before.
func (a *Adapter) Fetch(ctx context.Context, art registry.Artifact) (io.ReadCloser, error) {
	if namespace, typ, ok := ParseProviderName(art.Name); ok && art.Platform != "" {
		return a.fetchVerifiedProviderArchive(ctx, art, namespace, typ)
	}

	upstreamURL := art.Path

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, upstreamURL, nil)
	if err != nil {
		return nil, err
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

var _ registry.Adapter = (*Adapter)(nil)
