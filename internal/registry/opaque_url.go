package registry

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

// opaqueURLTokenTTL bounds how long an issued opaque-upstream-URL token
// stays fetchable — see EncodeOpaqueUpstreamURL's doc for why a short
// expiry matters even when a caller also re-checks tenant identity via
// an ordinary bearer/basic principal on the same route.
const opaqueURLTokenTTL = 5 * time.Minute

var (
	opaqueURLSigningKeyMu sync.Mutex
	opaqueURLSigningKey   []byte
)

// SetOpaqueURLSigningKey sets the key EncodeOpaqueUpstreamURL/
// DecodeOpaqueUpstreamURL use to authenticate an issued token as kurra's
// own. Call once at startup, before serving requests — cmd/kurra does
// this from config.URLSigningKey, same as every other signing key this
// process holds. In a highly-available deployment (multiple instances
// behind a load balancer), every instance must be given the *same* key,
// or a token minted by one instance fails verification on another. If
// never called, a random key is generated on first use — fine for a
// single instance, not for more than one.
func SetOpaqueURLSigningKey(key []byte) {
	opaqueURLSigningKeyMu.Lock()
	defer opaqueURLSigningKeyMu.Unlock()
	opaqueURLSigningKey = key
}

func getOpaqueURLSigningKey() []byte {
	opaqueURLSigningKeyMu.Lock()
	defer opaqueURLSigningKeyMu.Unlock()
	if opaqueURLSigningKey == nil {
		opaqueURLSigningKey = make([]byte, 32)
		if _, err := rand.Read(opaqueURLSigningKey); err != nil {
			panic("registry: generate opaque-url signing key: " + err.Error())
		}
	}
	return opaqueURLSigningKey
}

// EncodeOpaqueUpstreamURL is the encoding half of the "an ecosystem's own
// metadata hands back an opaque URL, possibly on a third-party host
// unrelated to the tenant's configured registry" convention.
// internal/registry/terraform (provider/module archives, typically
// releases.hashicorp.com but not required to be) and
// internal/registry/composer (dist tarballs, often actually hosted on
// GitHub/GitLab rather than Packagist itself) both need this: neither
// can reconstruct the real download location from name/version alone,
// and neither should attach a tenant's registry credential to whatever
// unrelated host the metadata happened to name — see each adapter's own
// package doc. The caller base64url-encodes the real upstream URL,
// alongside the requesting tenant and a short expiry, into a path
// segment of kurra's own download route; DecodeOpaqueUpstreamURL
// reverses it.
//
// purpose is mixed into the signed payload so a token minted for one
// ecosystem (e.g. "terraform-archive") can never be replayed as
// another's ("composer-dist") — callers should pass a fixed,
// ecosystem-specific constant, never user input.
//
// The encoded value is HMAC-signed, not just encoded: kurra's route only
// knows to fetch whatever URL is embedded in the request path, so
// without a signature, a client holding nothing more than a valid API
// token could hand kurra an arbitrary URL directly — including an
// internal address — and get the server to fetch (and cache) it, an SSRF
// primitive. Signing means DecodeOpaqueUpstreamURL only accepts a value
// this package itself produced a moment earlier in a rewritten response,
// never one a client constructed on its own.
//
// tenantID rides along in the same signed payload so a caller can
// recover which tenant a token was minted for even when the download
// route's own principal comes from somewhere else (or nowhere else, as
// for Terraform's archive route — see registry/terraform's doc) — or so
// a route that *does* otherwise authenticate the request can cheaply
// double-check the token wasn't lifted from a different tenant's
// rewritten response. The short expiry (opaqueURLTokenTTL) bounds how
// long a copied/leaked download URL keeps working, the same role a short
// TTL plays for any presigned URL.
func EncodeOpaqueUpstreamURL(purpose, u, tenantID string) string {
	payload := url.Values{
		"p": {purpose},
		"u": {u},
		"t": {tenantID},
		"x": {strconv.FormatInt(time.Now().Add(opaqueURLTokenTTL).Unix(), 10)},
	}.Encode()
	encoded := base64.RawURLEncoding.EncodeToString([]byte(payload))
	return encoded + "." + base64.RawURLEncoding.EncodeToString(signOpaqueURLPayload(payload))
}

// DecodeOpaqueUpstreamURL reverses EncodeOpaqueUpstreamURL, rejecting a
// missing, malformed, tampered, or expired token, or one minted for a
// different purpose.
func DecodeOpaqueUpstreamURL(purpose, s string) (u, tenantID string, err error) {
	encoded, sigPart, ok := strings.Cut(s, ".")
	if !ok {
		return "", "", errors.New("registry: malformed opaque upstream-url token")
	}

	raw, err := base64.RawURLEncoding.DecodeString(encoded)
	if err != nil {
		return "", "", fmt.Errorf("registry: decode opaque upstream-url token: %w", err)
	}
	gotSig, err := base64.RawURLEncoding.DecodeString(sigPart)
	if err != nil {
		return "", "", errors.New("registry: malformed opaque upstream-url token signature")
	}

	payload := string(raw)
	if !hmac.Equal(gotSig, signOpaqueURLPayload(payload)) {
		return "", "", errors.New("registry: invalid opaque upstream-url token signature")
	}

	vals, err := url.ParseQuery(payload)
	if err != nil {
		return "", "", errors.New("registry: malformed opaque upstream-url token payload")
	}
	if vals.Get("p") != purpose {
		return "", "", errors.New("registry: opaque upstream-url token minted for a different purpose")
	}
	expiresAt, err := strconv.ParseInt(vals.Get("x"), 10, 64)
	if err != nil {
		return "", "", errors.New("registry: malformed opaque upstream-url token expiry")
	}
	if time.Now().Unix() > expiresAt {
		return "", "", errors.New("registry: expired opaque upstream-url token")
	}
	return vals.Get("u"), vals.Get("t"), nil
}

func signOpaqueURLPayload(payload string) []byte {
	mac := hmac.New(sha256.New, getOpaqueURLSigningKey())
	mac.Write([]byte(payload))
	return mac.Sum(nil)
}
