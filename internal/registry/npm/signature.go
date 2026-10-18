package npm

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	"github.com/kurra-dev/kurra/internal/fileversion"
	"github.com/kurra-dev/kurra/internal/registry"
)

// SignatureMetadata implements registry.SignatureAdapter: a tarball's
// signatures are in its package's packument, the document its digest comes
// from.
func (a *Adapter) SignatureMetadata(art registry.Artifact) (registry.Artifact, bool) {
	return a.DigestMetadata(art)
}

// SignedVersion implements registry.SignatureAdapter. The registry signs
// "<name>@<version>:<dist.integrity>".
func (a *Adapter) SignedVersion(art registry.Artifact, body []byte) (registry.SignedVersion, error) {
	version, ok := fileversion.NPM(art.Name, art.Path)
	if !ok {
		return registry.SignedVersion{}, fmt.Errorf("npm: %q is not a tarball", art.Path)
	}
	var doc struct {
		Time     map[string]string `json:"time"`
		Versions map[string]struct {
			Dist struct {
				Integrity  string `json:"integrity"`
				Signatures []struct {
					KeyID string `json:"keyid"`
					Sig   string `json:"sig"`
				} `json:"signatures"`
			} `json:"dist"`
		} `json:"versions"`
	}
	if err := json.Unmarshal(body, &doc); err != nil {
		return registry.SignedVersion{}, fmt.Errorf("npm: parse packument for %s: %w", art.Name, err)
	}
	v, found := doc.Versions[version]
	if !found {
		return registry.SignedVersion{}, fmt.Errorf("npm: packument for %s has no version %s", art.Name, version)
	}

	signed := registry.SignedVersion{Message: []byte(art.Name + "@" + version + ":" + v.Dist.Integrity), Integrity: v.Dist.Integrity}
	if t, err := time.Parse(time.RFC3339, doc.Time[version]); err == nil {
		signed.PublishedAt = t
	}
	for _, s := range v.Dist.Signatures {
		sig, err := base64.StdEncoding.DecodeString(s.Sig)
		if err != nil {
			continue
		}
		signed.Signatures = append(signed.Signatures, registry.Signature{KeyID: s.KeyID, Sig: sig})
	}
	return signed, nil
}

// SigningKeys implements registry.SignatureAdapter from the registry's
// /-/npm/v1/keys document. A 404 means the upstream publishes none.
func (a *Adapter) SigningKeys(ctx context.Context, _ registry.Artifact, cred *registry.Credential) ([]registry.SigningKey, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, a.Upstream+"/-/npm/v1/keys", nil)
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
	defer func() { _ = resp.Body.Close() }()

	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusNotFound:
		return nil, registry.ErrNoSigningKeys
	default:
		return nil, fmt.Errorf("npm: signing keys: upstream status %d", resp.StatusCode)
	}
	body, err := registry.ReadAllBounded(resp.Body, resp.ContentLength, a.metadataLimit())
	if err != nil {
		return nil, err
	}
	var doc struct {
		Keys []struct {
			KeyID   string  `json:"keyid"`
			KeyType string  `json:"keytype"`
			Key     string  `json:"key"`
			Expires *string `json:"expires"`
		} `json:"keys"`
	}
	if err := json.Unmarshal(body, &doc); err != nil {
		return nil, fmt.Errorf("npm: parse signing keys: %w", err)
	}
	if len(doc.Keys) == 0 {
		return nil, registry.ErrNoSigningKeys
	}
	keys := make([]registry.SigningKey, 0, len(doc.Keys))
	for _, k := range doc.Keys {
		der, err := base64.StdEncoding.DecodeString(k.Key)
		if err != nil {
			continue
		}
		key := registry.SigningKey{ID: k.KeyID, Algorithm: k.KeyType, PublicKey: der}
		if k.Expires != nil {
			t, err := time.Parse(time.RFC3339, *k.Expires)
			if err != nil {
				continue
			}
			key.Expires = t
		}
		keys = append(keys, key)
	}
	return keys, nil
}

// KeysExpected implements registry.SignatureAdapter: the public registry
// publishes keys; a mirror of anything else may not.
func (a *Adapter) KeysExpected(registry.Artifact) bool { return IsPublicUpstream(a.Upstream) }

var _ registry.SignatureAdapter = (*Adapter)(nil)
