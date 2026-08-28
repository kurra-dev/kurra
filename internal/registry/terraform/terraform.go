// Package terraform is a registry.Adapter for Terraform provider and module
// archives. Unlike npm/PyPI/NuGet, a provider or module's download location
// isn't derivable from its name/version — the provider registry protocol's
// download-metadata endpoint returns an opaque download_url (typically
// releases.hashicorp.com, but not required to be), and the module registry
// protocol's download endpoint returns an opaque go-getter source string in
// a response header. internal/api/terraform.go base64url-encodes that
// upstream URL into cachegate's own download route; this adapter decodes it
// back via DecodeUpstreamURL. See EncodeUpstreamURL's doc for the full
// convention, including why the encoded value is HMAC-signed.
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
	"strings"
	"sync"

	"github.com/therealgambo/cachegate/internal/registry"
)

// Adapter fetches provider/module archives from whatever upstream URL is
// encoded into an Artifact's Path.
type Adapter struct {
	Client *http.Client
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
// authenticate an issued archive URL as cachegate's own. Call once at
// startup, before serving requests — cmd/cachegate does this from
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
// name/version), internal/api/terraform.go base64url-encodes that URL into
// the path segment of cachegate's own download route.
//
// The encoded value is HMAC-signed, not just encoded: cachegate's route
// only knows to fetch whatever URL is embedded in the request path, so
// without a signature, a client holding nothing more than a valid API
// token could hand cachegate an arbitrary URL directly — including an
// internal address — and get the server to fetch (and cache) it, an SSRF
// primitive. Signing means DecodeUpstreamURL only accepts a value this
// package itself produced a moment earlier in a rewritten response, never
// one a client constructed on its own.
func EncodeUpstreamURL(u string) string {
	encoded := base64.RawURLEncoding.EncodeToString([]byte(u))
	return encoded + "." + base64.RawURLEncoding.EncodeToString(sign(u))
}

// DecodeUpstreamURL reverses EncodeUpstreamURL, rejecting a missing,
// malformed, or invalid signature.
func DecodeUpstreamURL(s string) (string, error) {
	encoded, sigPart, ok := strings.Cut(s, ".")
	if !ok {
		return "", errors.New("terraform: malformed archive token")
	}

	raw, err := base64.RawURLEncoding.DecodeString(encoded)
	if err != nil {
		return "", fmt.Errorf("terraform: decode upstream url: %w", err)
	}
	gotSig, err := base64.RawURLEncoding.DecodeString(sigPart)
	if err != nil {
		return "", errors.New("terraform: malformed archive token signature")
	}

	u := string(raw)
	if !hmac.Equal(gotSig, sign(u)) {
		return "", errors.New("terraform: invalid archive token signature")
	}
	return u, nil
}

func sign(u string) []byte {
	mac := hmac.New(sha256.New, getSigningKey())
	mac.Write([]byte(u))
	return mac.Sum(nil)
}

// Fetch implements registry.Adapter. art.Path is expected to be an
// EncodeUpstreamURL-encoded upstream URL, as set by
// internal/api/terraform.go's archive handlers.
func (a *Adapter) Fetch(ctx context.Context, art registry.Artifact) (io.ReadCloser, error) {
	url, err := DecodeUpstreamURL(art.Path)
	if err != nil {
		return nil, err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}

	resp, err := a.Client.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		return nil, fmt.Errorf("terraform: upstream fetch %s: status %d", url, resp.StatusCode)
	}
	return resp.Body, nil
}

var _ registry.Adapter = (*Adapter)(nil)
