package oci

import (
	"crypto/sha256"
	"encoding/hex"
	"sync"
	"time"

	"github.com/kurra-dev/kurra/internal/registry"
)

// Bearer tokens a registry's token endpoint handed out are kept until shortly
// before they expire, so a request that would otherwise be sent, refused with
// a challenge, exchanged for a token and sent again is sent once.
const (
	// tokenMargin is how long before its expiry a token stops being used.
	tokenMargin = 30 * time.Second
	// defaultTokenLifetime is a token's lifetime when the endpoint gives none,
	// as the distribution spec's token authentication says.
	defaultTokenLifetime = 60 * time.Second
	// maxTokens bounds the cache.
	maxTokens = 4096
)

// TokenCache holds bearer tokens by the upstream host, the credential that
// asked for them (its id and a hash of its secret, so a rotated or replaced
// credential never reuses a token minted for the old one) and their scope.
// The zero value is not usable; NewTokenCache makes one. Safe for concurrent
// use.
type TokenCache struct {
	mu      sync.Mutex
	entries map[string]cachedToken
	now     func() time.Time
}

type cachedToken struct {
	token string
	until time.Time
}

// NewTokenCache returns an empty TokenCache.
func NewTokenCache() *TokenCache {
	return &TokenCache{entries: map[string]cachedToken{}, now: time.Now}
}

// sharedTokens is the cache of every Adapter that has none of its own: a
// mirror's adapter is built per request.
var sharedTokens = NewTokenCache()

// tokenKey is the key of the tokens art's requests to host, with cred, take.
func tokenKey(host string, art registry.Artifact, cred *registry.Credential) string {
	secret := ""
	if cred != nil {
		sum := sha256.Sum256([]byte(cred.Scheme + "\x00" + cred.Username + "\x00" + cred.Password + "\x00" + cred.Token))
		secret = hex.EncodeToString(sum[:])
	}
	return registry.HostKey(host) + "\x00" + art.UpstreamCredentialID + "\x00" + secret + "\x00repository:" + art.Name + ":pull"
}

func (c *TokenCache) get(key string) (string, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.entries[key]
	if !ok {
		return "", false
	}
	if !c.now().Before(e.until) {
		delete(c.entries, key)
		return "", false
	}
	return e.token, true
}

// put keeps token, valid for lifetime (defaultTokenLifetime when zero), until
// tokenMargin before it expires.
func (c *TokenCache) put(key, token string, lifetime time.Duration) {
	if lifetime <= 0 {
		lifetime = defaultTokenLifetime
	}
	if lifetime <= tokenMargin {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	now := c.now()
	if len(c.entries) >= maxTokens {
		for k, e := range c.entries {
			if !now.Before(e.until) {
				delete(c.entries, k)
			}
		}
		for k := range c.entries {
			if len(c.entries) < maxTokens {
				break
			}
			delete(c.entries, k)
		}
	}
	c.entries[key] = cachedToken{token: token, until: now.Add(lifetime - tokenMargin)}
}

func (c *TokenCache) drop(key string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.entries, key)
}

// tokens is the adapter's token cache.
func (a *Adapter) tokens() *TokenCache {
	if a.Tokens != nil {
		return a.Tokens
	}
	return sharedTokens
}
