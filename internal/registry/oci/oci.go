// Package oci is a registry.Adapter for the OCI Distribution Spec
// (https://github.com/opencontainers/distribution-spec), used for both
// Docker/container-image and Helm OCI-chart mirrors — a Helm OCI repo and
// a container registry speak the exact same pull API, only the client
// differs. See the product scope doc's ecosystem-grouping table.
//
// Unlike npm/PyPI/NuGet's one fixed public upstream, OCI has no single
// canonical registry — Docker Hub, ghcr.io, a private ECR, etc. are all
// equally valid. kurra doesn't proxy an arbitrary, client-chosen
// upstream, though: each Adapter has one fixed Upstream, configured by an
// operator as a named mirror (config.OCIMirror) with its own dedicated
// listening port — see internal/api/oci.go and internal/app/run.go. The
// configured set of mirrors is the allowlist of hosts kurra will ever
// fetch from; earlier versions took the registry host from the request
// path itself, which let any holder of a valid token make the server fetch
// an arbitrary URL (an SSRF primitive) — see the architecture doc.
package oci

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptrace"
	"net/url"
	"regexp"
	"strings"
	"sync/atomic"
	"time"

	"github.com/kurra-dev/kurra/internal/netguard"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/signingkeys"
)

// Adapter fetches blobs and digest-addressed manifests from one fixed OCI
// distribution-spec registry.
type Adapter struct {
	// ecosystem is the value Name() returns — an operator-chosen mirror
	// name (config.OCIMirror.Name), not necessarily "docker" or "helm".
	ecosystem string
	// Upstream is the registry host, e.g. "registry-1.docker.io" (Docker
	// Hub's actual API host — not "docker.io") or "ghcr.io".
	Upstream string
	// Scheme defaults to "https"; override to "http" only for tests
	// against an httptest.Server standing in for a registry.
	Scheme string
	Client *http.Client
	// Lineage lets a manifest inherit the verification of a signed index that
	// lists it. Nil means each manifest stands on its own signature.
	Lineage Lineage
	// Keys returns the signing keys registered on the mirror, which a Helm
	// chart's provenance file is verified against. Nil means the adapter is
	// not bound to a registry and checks no provenance file.
	Keys signingkeys.Provider

	// Tokens keeps the bearer tokens the upstream's token endpoint hands out;
	// nil shares one cache with every other adapter.
	Tokens *TokenCache

	// memo keeps for a moment what was read to find a manifest's signatures.
	memo sigMemo
}

// New returns an Adapter for one configured mirror.
func New(ecosystem, upstream string) *Adapter {
	return &Adapter{ecosystem: ecosystem, Upstream: upstream, Client: http.DefaultClient}
}

// Name implements registry.Adapter.
func (a *Adapter) Name() string { return a.ecosystem }

// UpstreamHost implements cache.upstreamHoster: distinct tenants'
// upstreams share Name() ("docker"/"helm"), so the cache gateway keys
// upstream rate limiting off this instead — see internal/cache.
func (a *Adapter) UpstreamHost() string { return a.Upstream }

// Fetch implements registry.Adapter. art.Name is the repository path
// (e.g. "library/alpine"); art.Path is the distribution-spec suffix after
// it, e.g. "blobs/sha256:<hex>" or "manifests/sha256:<hex>" — see
// internal/api/oci.go for how both are built. The initial request is
// anonymous, but a 401 challenge is followed per the distribution-spec
// token-auth flow (see fetch) — this is what lets a public Docker Hub
// image resolve at all, since Docker Hub 401s an anonymous request even
// for public repos and only hands out a token in response to the
// challenge. cache.Gateway always prefers FetchWithCredential when a
// tenant credential is configured for the upstream — kurra's stated
// target is authenticated-only upstream fetches, see the architecture doc
// — so this path stays for adapters/tests that call it directly and for
// the anonymous-token case above.
func (a *Adapter) Fetch(ctx context.Context, art registry.Artifact) (io.ReadCloser, error) {
	return a.fetch(ctx, art, nil)
}

// FetchWithCredential implements registry.CredentialedAdapter, attaching
// cred (per the distribution-spec token-auth flow — see fetch) rather
// than sending it straight on the resource request the way a plain
// reverse proxy would: real registries, Docker Hub included even for
// public images, 401 the resource request regardless and expect the
// credential presented to the challenge's token endpoint instead.
func (a *Adapter) FetchWithCredential(ctx context.Context, art registry.Artifact, cred registry.Credential) (io.ReadCloser, error) {
	return a.fetch(ctx, art, &cred)
}

// fetch runs fetchResponseWith and, unlike FetchMetadata, treats anything but
// a 200 as an error — the contract Fetch/FetchWithCredential's
// io.ReadCloser-only signature has always had.
func (a *Adapter) fetch(ctx context.Context, art registry.Artifact, cred *registry.Credential) (io.ReadCloser, error) {
	resp, err := a.fetchResponseWith(ctx, art, cred, nil)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		_ = resp.Body.Close()
		return nil, registry.NewErrUpstreamStatus(art, resp)
	}
	return registry.WithSize(resp), nil
}

// fetchResponseWith implements the OCI distribution-spec pull flow: request
// the resource; if that 401s with a Bearer WWW-Authenticate challenge,
// exchange it for a token at the challenge's realm (attaching cred there,
// not on the resource request — see FetchWithCredential) and retry once
// with that token. cred is nil for the anonymous path, which still runs
// the same exchange with no credential attached to the token request —
// Docker Hub (and other public registries) hand back an anonymous
// pull-scoped token for that case, which is what makes a public image
// resolve at all. A registry that accepts cred directly on the resource
// request without ever challenging (some private registries gated by
// plain HTTP Basic) still works too, since cred is attached to that
// first request as well — the retry only fires on an actual 401.
// extra are additional request headers (a conditional request's
// If-None-Match), sent on the retry too. Returns whatever response it ends up
// with regardless of status — callers decide what a non-200 means (fetch: an
// error; FetchMetadata: a result or a typed error).
func (a *Adapter) fetchResponseWith(ctx context.Context, art registry.Artifact, cred *registry.Credential, extra http.Header) (*http.Response, error) {
	return a.requestResponse(ctx, http.MethodGet, art, cred, extra)
}

// requestResponse is fetchResponseWith for any method; a HEAD answers whether a
// resource exists without a body, and without counting as a pull on a registry
// that meters them.
//
// A manifest request takes a ticket from the context's registry.QuotaReserver
// just before it is sent: a GET reserves one pull, refused when none is left,
// and a HEAD only marks its place, so its answer's quota headers resync the
// count. The challenge and the retry with a token are one request to the
// count; the 401 that asks for a token is not a pull.
//
// A token the endpoint handed out for the same repository, host and
// credential is sent on the first request while it is valid (see TokenCache),
// so the request is sent once; a 401 to it drops it and runs the exchange.
func (a *Adapter) requestResponse(ctx context.Context, method string, art registry.Artifact, cred *registry.Credential, extra http.Header) (*http.Response, error) {
	url := a.resourceURL(art)
	client := a.Client
	if client == nil {
		client = http.DefaultClient
	}
	tokens, tokenKey := a.tokens(), tokenKey(a.Upstream, art, cred)
	first := cred
	if token, ok := tokens.get(tokenKey); ok {
		first = &registry.Credential{Scheme: "bearer", Token: token}
	}

	var ticket registry.QuotaTicket
	if reserver, ok := registry.QuotaReserverFromContext(ctx); ok && strings.HasPrefix(art.Path, "manifests/") {
		if method == http.MethodGet {
			var err error
			if ticket, err = reserver.Reserve(ctx); err != nil {
				return nil, err
			}
		} else {
			ticket = reserver.Mark(ctx)
		}
	}
	var wrote atomic.Bool
	if ticket != nil {
		ctx = httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{WroteRequest: func(httptrace.WroteRequestInfo) { wrote.Store(true) }})
	}
	failed := func(err error) (*http.Response, error) {
		if ticket != nil {
			ticket.Settle(nil, wrote.Load())
		}
		return nil, err
	}

	resp, err := a.doResourceRequest(ctx, method, client, url, art, first, extra)
	if err != nil {
		return failed(err)
	}
	if resp.StatusCode == http.StatusUnauthorized {
		if first != cred {
			tokens.drop(tokenKey)
		}
		if challenge, ok := parseBearerChallenge(resp.Header.Get("WWW-Authenticate")); ok {
			_ = resp.Body.Close()
			if token, lifetime, tokErr := a.exchangeBearerToken(ctx, client, challenge, art, cred); tokErr == nil && token != "" {
				tokens.put(tokenKey, token, lifetime)
				bearerCred := registry.Credential{Scheme: "bearer", Token: token}
				wrote.Store(false)
				resp, err = a.doResourceRequest(ctx, method, client, url, art, &bearerCred, extra)
				if err != nil {
					return failed(err)
				}
			}
			// A failed/empty token exchange falls through with the
			// original 401 response still in resp.
		}
	}

	// Reported regardless of status — a 429's headers (Retry-After plus,
	// on Docker Hub, RateLimit-Remaining: 0) are exactly the signal
	// registry.QuotaObserver exists to capture.
	if ticket != nil {
		ticket.Settle(resp.Header, resp.StatusCode != http.StatusUnauthorized)
	} else if observer, ok := registry.QuotaObserverFromContext(ctx); ok {
		observer.ObserveQuota(resp.Header)
	}
	return resp, nil
}

// resourceURL builds the upstream URL for art.
func (a *Adapter) resourceURL(art registry.Artifact) string {
	scheme := a.Scheme
	if scheme == "" {
		scheme = "https"
	}
	return fmt.Sprintf("%s://%s/v2/%s/%s", scheme, a.Upstream, art.Name, art.Path)
}

// doResourceRequest issues one GET against a manifest/blob URL, attaching
// cred directly (see fetch's doc for why this is still tried before any
// challenge).
func (a *Adapter) doResourceRequest(ctx context.Context, method string, client *http.Client, url string, art registry.Artifact, cred *registry.Credential, extra http.Header) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, method, url, nil)
	if err != nil {
		return nil, err
	}
	if strings.HasPrefix(art.Path, "manifests/") {
		req.Header.Set("Accept", acceptManifests)
	}
	for k, v := range extra {
		req.Header[k] = v
	}
	if cred != nil {
		registry.ApplyCredential(req, *cred)
	}
	return client.Do(req)
}

// ErrDigestMismatch is returned for a manifest whose bytes do not hash to the
// digest the upstream claimed for it (or the digest it was asked for).
var ErrDigestMismatch = errors.New("oci: manifest does not match its digest")

// Bounds on a buffered upstream answer: the distribution spec's manifest
// ceiling, and a generous one for a tag or referrers listing.
const (
	maxManifestBytes = 4 << 20
	maxListingBytes  = 1 << 20
	// maxErrorBodyBytes bounds the body kept of a non-200 answer.
	maxErrorBodyBytes = 64 << 10
)

// FetchMetadata implements registry.MetadataAdapter for the live, mutable
// routes of a mirror: a tag-addressed manifest, a tag listing and a referrers
// listing (art.Path is the distribution-spec suffix after the repository,
// query included). The request is conditional when etag is set. A 429 or 503
// is an *registry.ErrUpstreamStatus carrying Retry-After so the gateway can
// back off; every other status is a result. A manifest is hashed: bytes that
// do not match the Docker-Content-Digest the upstream sent, or the digest in
// the path, are ErrDigestMismatch and never reach a client or the cache.
func (a *Adapter) FetchMetadata(ctx context.Context, art registry.Artifact, cred *registry.Credential, etag string) (registry.MetadataResult, error) {
	var extra http.Header
	if etag != "" {
		extra = http.Header{"If-None-Match": {etag}}
	}
	resp, err := a.fetchResponseWith(ctx, art, cred, extra)
	if err != nil {
		return registry.MetadataResult{}, err
	}
	defer func() { _ = resp.Body.Close() }()

	switch resp.StatusCode {
	case http.StatusNotModified:
		res := registry.NotModifiedResult(resp)
		res.NotModified = etag != ""
		return res, nil
	case http.StatusTooManyRequests, http.StatusServiceUnavailable:
		return registry.MetadataResult{}, registry.NewErrUpstreamStatus(art, resp)
	case http.StatusOK:
	default:
		// Only the status and, for a 404, kurra's relay of the error body
		// matter; an oversized or unreadable one is dropped.
		body, _ := registry.ReadAllBounded(resp.Body, resp.ContentLength, maxErrorBodyBytes)
		return registry.MetadataResult{StatusCode: resp.StatusCode, Body: body, ContentType: resp.Header.Get("Content-Type")}, nil
	}

	limit := int64(maxListingBytes)
	manifest := strings.HasPrefix(art.Path, "manifests/")
	if manifest {
		limit = maxManifestBytes
	}
	body, err := registry.ReadAllBounded(resp.Body, resp.ContentLength, limit)
	if err != nil {
		return registry.MetadataResult{}, fmt.Errorf("oci: reading %s: %w", art.Path, err)
	}
	if manifest {
		if err := verifyManifestDigest(art, resp.Header.Get("Docker-Content-Digest"), body); err != nil {
			return registry.MetadataResult{}, err
		}
	}
	return registry.MetadataResult{
		StatusCode:   http.StatusOK,
		Body:         body,
		ContentType:  resp.Header.Get("Content-Type"),
		ETag:         resp.Header.Get("ETag"),
		Link:         resp.Header.Get("Link"),
		CacheControl: registry.CacheControlHeader(resp.Header),
		Age:          resp.Header.Get("Age"),
	}, nil
}

// IsTag implements registry.TagAdapter: a manifest named by a tag rather than
// a digest.
func (a *Adapter) IsTag(art registry.Artifact) bool {
	ref, ok := strings.CutPrefix(art.Path, "manifests/")
	return ok && ref != "" && !strings.Contains(ref, ":")
}

// ByDigest implements registry.TagAdapter.
func (a *Adapter) ByDigest(art registry.Artifact, digest string) registry.Artifact {
	art.Path, art.Version = "manifests/"+digest, ""
	return art
}

// sha256DigestPattern matches a "sha256:<hex>" digest.
var sha256DigestPattern = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)

// ResolveTag implements registry.TagAdapter with a HEAD of the tag's manifest,
// which a registry that meters pulls does not count as one. It asks with the
// same Accept as a GET, so the digest is the one a GET would return. The
// distribution spec makes Docker-Content-Digest on a HEAD a SHOULD: without
// one, digest is "".
func (a *Adapter) ResolveTag(ctx context.Context, art registry.Artifact, cred *registry.Credential) (string, int64, error) {
	resp, err := a.requestResponse(ctx, http.MethodHead, art, cred, nil)
	if err != nil {
		return "", -1, err
	}
	_ = resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusTooManyRequests, http.StatusServiceUnavailable:
		return "", -1, registry.NewErrUpstreamStatus(art, resp)
	default:
		return "", -1, nil
	}
	digest := resp.Header.Get("Docker-Content-Digest")
	if !sha256DigestPattern.MatchString(digest) {
		return "", -1, nil
	}
	return digest, resp.ContentLength, nil
}

// verifyManifestDigest checks body against the sha256 digest the upstream
// claimed and against the one in the path, when either is a sha256 digest.
func verifyManifestDigest(art registry.Artifact, claimed string, body []byte) error {
	sum := sha256.Sum256(body)
	computed := "sha256:" + hex.EncodeToString(sum[:])
	if strings.HasPrefix(claimed, "sha256:") && claimed != computed {
		return fmt.Errorf("%w: upstream claimed %s, bytes hash to %s", ErrDigestMismatch, claimed, computed)
	}
	if ref := strings.TrimPrefix(art.Path, "manifests/"); strings.HasPrefix(ref, "sha256:") && ref != computed {
		return fmt.Errorf("%w: asked for %s, bytes hash to %s", ErrDigestMismatch, ref, computed)
	}
	return nil
}

// bearerChallenge is a parsed `WWW-Authenticate: Bearer ...` header, per
// the distribution-spec token-auth spec
// (distribution.github.io/distribution/spec/auth/token) — the same shape
// internal/api/oci.go's ociChallenge builds for kurra's own inbound
// side of this handshake.
type bearerChallenge struct {
	realm   string
	service string
	scope   string
}

// challengeParamRe pulls out key="value" pairs from a WWW-Authenticate
// header value regardless of comma placement — real challenges quote a
// scope like `scope="repository:foo/bar:pull,push"`, so a naive split on
// top-level commas would cut that value in half.
var challengeParamRe = regexp.MustCompile(`(\w+)="([^"]*)"`)

// parseBearerChallenge parses a WWW-Authenticate header value. Only the
// Bearer scheme is understood — a Basic challenge isn't retried here,
// since cred (if any) is already attached to the resource request that
// triggered it (see fetch). ok is false for anything else, including an
// empty header or a Bearer challenge with no realm (nothing to exchange
// a token at).
func parseBearerChallenge(header string) (bearerChallenge, bool) {
	scheme, params, ok := strings.Cut(strings.TrimSpace(header), " ")
	if !ok || !strings.EqualFold(scheme, "Bearer") {
		return bearerChallenge{}, false
	}
	var c bearerChallenge
	for _, m := range challengeParamRe.FindAllStringSubmatch(params, -1) {
		switch m[1] {
		case "realm":
			c.realm = m[2]
		case "service":
			c.service = m[2]
		case "scope":
			c.scope = m[2]
		}
	}
	if c.realm == "" {
		return bearerChallenge{}, false
	}
	return c, true
}

// tokenResponse is the token endpoint's JSON body. "token" is the
// distribution-spec field; "access_token" is an OAuth2-style alias some
// registries (Docker Hub included) send instead — the exact two fields
// internal/api/oci_token.go's own handler populates for the same reason,
// on kurra's inbound side of this handshake.
type tokenResponse struct {
	Token       string `json:"token"`
	AccessToken string `json:"access_token"`
	// ExpiresIn is the token's lifetime in seconds.
	ExpiresIn int `json:"expires_in"`
}

// exchangeBearerToken hits challenge's realm for a bearer token, per the
// distribution-spec token-auth flow. cred (if non-nil) authenticates to
// the token endpoint itself, not to the resource being fetched — that's
// the whole point of the challenge dance. A nil cred still makes the
// request, unauthenticated, which is exactly what earns a public Docker
// Hub image its anonymous pull-scoped token. lifetime is the token's, zero
// when the endpoint gave none.
func (a *Adapter) exchangeBearerToken(ctx context.Context, client *http.Client, c bearerChallenge, art registry.Artifact, cred *registry.Credential) (token string, lifetime time.Duration, err error) {
	scope := c.scope
	if scope == "" {
		// Not every registry echoes scope back on the challenge; when it
		// doesn't, build the one this fetch actually needs — Fetch/
		// FetchWithCredential are read-only, so "pull" always suffices.
		scope = fmt.Sprintf("repository:%s:pull", art.Name)
	}

	reqURL, err := url.Parse(c.realm)
	if err != nil {
		return "", 0, fmt.Errorf("oci: parsing token realm %q: %w", c.realm, err)
	}
	// The realm is the upstream's own value, not kurra's — the
	// distribution-spec protocol legitimately allows it to name a
	// different host than the registry itself (Docker Hub's realm is
	// auth.docker.io, distinct from registry-1.docker.io), so it can't
	// just be checked against a.Upstream. But that also means a tenant
	// who registers a real, publicly-resolvable upstream host (passing
	// config-time validation — see internal/api.IsSafeUpstreamHost) can
	// still have that host's 401 response redirect this token fetch to
	// an internal address at request time. Re-checking here, not just
	// at config time, is what actually closes that gap.
	//
	// IsSafeHostContext, not plain IsSafeHost: a.Client is the same
	// shared registry.NewUpstreamHTTPClient() instance every ecosystem
	// adapter uses, whose safeDialContext would already consult an
	// organization's private-network allowlist via the org ID
	// cache.Gateway attached to ctx — this is a fail-fast pre-check with
	// a clearer error message, using the same ctx-carried org ID rather
	// than a second, independent source of truth.
	if !netguard.IsSafeHostContext(ctx, reqURL.Hostname()) {
		return "", 0, fmt.Errorf("oci: token realm %q is not a safe fetch target", c.realm)
	}
	if cred != nil && !a.realmMayReceiveCredential(reqURL) {
		cred = nil
	}
	q := reqURL.Query()
	if c.service != "" {
		q.Set("service", c.service)
	}
	q.Set("scope", scope)
	reqURL.RawQuery = q.Encode()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, reqURL.String(), nil)
	if err != nil {
		return "", 0, err
	}
	if cred != nil {
		registry.ApplyCredential(req, *cred)
	}

	resp, err := client.Do(req)
	if err != nil {
		return "", 0, fmt.Errorf("oci: token request to %s: %w", c.realm, err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return "", 0, fmt.Errorf("oci: token request to %s: status %d", c.realm, resp.StatusCode)
	}

	var tr tokenResponse
	if err := json.NewDecoder(resp.Body).Decode(&tr); err != nil {
		return "", 0, fmt.Errorf("oci: decoding token response from %s: %w", c.realm, err)
	}
	lifetime = time.Duration(tr.ExpiresIn) * time.Second
	if tr.Token != "" {
		return tr.Token, lifetime, nil
	}
	return tr.AccessToken, lifetime, nil
}

// realmMayReceiveCredential reports whether the stored credential may be
// sent to the token realm: only the upstream's own host, over https unless
// the upstream itself is plain http. Any other realm gets an anonymous request.
func (a *Adapter) realmMayReceiveCredential(realm *url.URL) bool {
	if realm.Scheme == "https" && strings.EqualFold(realm.Host, "auth.docker.io") {
		switch strings.ToLower(a.Upstream) {
		case "registry-1.docker.io", "index.docker.io", "registry.docker.io":
			return true
		}
	}
	if !strings.EqualFold(realm.Host, a.Upstream) && !strings.EqualFold(realm.Hostname(), a.Upstream) {
		return false
	}
	return realm.Scheme == "https" || (realm.Scheme == "http" && a.Scheme == "http")
}

// acceptManifests lists both OCI and legacy Docker manifest media types,
// including the multi-arch index/list types, so single-arch and
// multi-arch repos both resolve.
const acceptManifests = "application/vnd.oci.image.manifest.v1+json, " +
	"application/vnd.oci.image.index.v1+json, " +
	"application/vnd.docker.distribution.manifest.v2+json, " +
	"application/vnd.docker.distribution.manifest.list.v2+json, */*"

var (
	_ registry.Adapter             = (*Adapter)(nil)
	_ registry.CredentialedAdapter = (*Adapter)(nil)
	_ registry.MetadataAdapter     = (*Adapter)(nil)
	_ registry.TagAdapter          = (*Adapter)(nil)
)
