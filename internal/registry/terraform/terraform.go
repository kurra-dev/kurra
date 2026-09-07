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
// Deliberately does not implement registry.CredentialedAdapter, unlike
// every other ecosystem adapter: the URL Fetch requests is opaque and can
// legitimately point at a third-party host unrelated to the tenant's
// Terraform registry (releases.hashicorp.com, an arbitrary CDN). Attaching
// a tenant's registry credential to that fetch would hand it to whatever
// unrelated host the metadata happened to name. See the architecture doc.
package terraform

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/kurra-dev/kurra/internal/registry"
)

// archiveTokenTTL bounds how long an issued archive URL stays fetchable.
// See EncodeUpstreamURL's doc for why this route authenticates off the
// token itself rather than a fresh Authorization header — a real
// `terraform init` fetches the archive within moments of reading
// download-metadata, so this costs nothing for the real client while
// bounding how long a copied/leaked URL keeps working.
const archiveTokenTTL = 5 * time.Minute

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
}

// New returns an Adapter using http.DefaultClient. There's no single
// "upstream" host to default to — see the package doc.
func New() *Adapter {
	return &Adapter{Client: http.DefaultClient}
}

// Name implements registry.Adapter.
func (a *Adapter) Name() string { return "terraform" }

var (
	signingKeyMu sync.Mutex
	signingKey   []byte
)

// SetSigningKey sets the key EncodeUpstreamURL/DecodeUpstreamURL use to
// authenticate an issued archive URL as kurra's own. Call once at
// startup, before serving requests — cmd/kurra does this from
// config.URLSigningKey. In a highly-available deployment (multiple
// instances behind a load balancer), every instance must be given the
// *same* key, or a download request that lands on a different instance
// than the one that issued the URL fails signature verification. If
// never called, a random key is generated on first use — fine for a
// single instance, not for more than one.
func SetSigningKey(key []byte) {
	signingKeyMu.Lock()
	defer signingKeyMu.Unlock()
	signingKey = key
}

func getSigningKey() []byte {
	signingKeyMu.Lock()
	defer signingKeyMu.Unlock()
	if signingKey == nil {
		signingKey = make([]byte, 32)
		if _, err := rand.Read(signingKey); err != nil {
			panic("terraform: generate signing key: " + err.Error())
		}
	}
	return signingKey
}

// EncodeUpstreamURL is the encoding half of this adapter's Artifact.Path
// convention: since a provider/module archive's real location is an opaque
// URL handed back by upstream (not something reconstructable from
// name/version), internal/api/terraform.go base64url-encodes that URL,
// alongside the requesting tenant and an expiry, into the path segment of
// kurra's own download route.
//
// The encoded value is HMAC-signed, not just encoded: kurra's route
// only knows to fetch whatever URL is embedded in the request path, so
// without a signature, a client holding nothing more than a valid API
// token could hand kurra an arbitrary URL directly — including an
// internal address — and get the server to fetch (and cache) it, an SSRF
// primitive. Signing means DecodeUpstreamURL only accepts a value this
// package itself produced a moment earlier in a rewritten response, never
// one a client constructed on its own.
//
// tenantID rides along in the same signed payload because the archive
// route can't require a fresh Authorization header the way every other
// ecosystem's cached-binary route does: real `terraform` never forwards
// the registry's stored credentials to download_url/X-Terraform-Get,
// even when kurra rewrites it to point back at its own host — it treats
// that URL as opaque and possibly third-party (confirmed against a real
// `terraform init`, see tests/terraform/README.md). So this token
// doubles as the archive route's only proof of tenant identity:
// internal/api/terraform.go decodes it directly into an auth.Principal
// instead of verifying a bearer token. The signature is exactly what
// makes that safe — a value this package didn't sign moments earlier for
// a real authenticated caller is rejected the same as a forged one. The
// short expiry (archiveTokenTTL) bounds how long a copied/leaked archive
// URL keeps working, the same role a short TTL plays for any presigned
// URL.
func EncodeUpstreamURL(u, tenantID string) string {
	payload := url.Values{
		"u": {u},
		"t": {tenantID},
		"x": {strconv.FormatInt(time.Now().Add(archiveTokenTTL).Unix(), 10)},
	}.Encode()
	encoded := base64.RawURLEncoding.EncodeToString([]byte(payload))
	return encoded + "." + base64.RawURLEncoding.EncodeToString(sign(payload))
}

// DecodeUpstreamURL reverses EncodeUpstreamURL, rejecting a missing,
// malformed, tampered, or expired token.
func DecodeUpstreamURL(s string) (u, tenantID string, err error) {
	encoded, sigPart, ok := strings.Cut(s, ".")
	if !ok {
		return "", "", errors.New("terraform: malformed archive token")
	}

	raw, err := base64.RawURLEncoding.DecodeString(encoded)
	if err != nil {
		return "", "", fmt.Errorf("terraform: decode archive token: %w", err)
	}
	gotSig, err := base64.RawURLEncoding.DecodeString(sigPart)
	if err != nil {
		return "", "", errors.New("terraform: malformed archive token signature")
	}

	payload := string(raw)
	if !hmac.Equal(gotSig, sign(payload)) {
		return "", "", errors.New("terraform: invalid archive token signature")
	}

	vals, err := url.ParseQuery(payload)
	if err != nil {
		return "", "", errors.New("terraform: malformed archive token payload")
	}
	expiresAt, err := strconv.ParseInt(vals.Get("x"), 10, 64)
	if err != nil {
		return "", "", errors.New("terraform: malformed archive token expiry")
	}
	if time.Now().Unix() > expiresAt {
		return "", "", errors.New("terraform: expired archive token")
	}
	return vals.Get("u"), vals.Get("t"), nil
}

func sign(payload string) []byte {
	mac := hmac.New(sha256.New, getSigningKey())
	mac.Write([]byte(payload))
	return mac.Sum(nil)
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
		return nil, fmt.Errorf("terraform: upstream fetch %s: status %d", upstreamURL, resp.StatusCode)
	}
	return resp.Body, nil
}

var _ registry.Adapter = (*Adapter)(nil)
