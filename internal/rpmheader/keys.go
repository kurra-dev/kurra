package rpmheader

import (
	"fmt"
	"io"
	"strings"

	"github.com/ProtonMail/go-crypto/openpgp"

	"github.com/kurra-dev/kurra/internal/signingkeys"
)

// VerifyWithKeys checks the signatures of the package p, read from file,
// against the registered keys that are not revoked, and returns the ids of the
// keys that signed it, comma separated. A package with no signature returns
// "" and no error: whether that is acceptable is the caller's decision. Any
// signature that cannot be read, or that no registered key verifies, is an
// error; one no registered key can be found for wraps signingkeys.ErrUnknownSign.
func VerifyWithKeys(keys []signingkeys.Key, file io.ReaderAt, size int64, p *Package) (string, error) {
	if len(p.Signatures) == 0 {
		return "", nil
	}
	var ids []string
	payloadSigned := false
	for _, s := range p.Signatures {
		if s.Err != nil {
			return "", fmt.Errorf("the package's signature cannot be read: %v", s.Err)
		}
		if !s.HeaderOnly {
			payloadSigned = true
			continue
		}
		header := io.NewSectionReader(file, p.HeaderStart, p.HeaderEnd-p.HeaderStart)
		if _, err := signingkeys.VerifyDetachedReader(keys, header, s.Raw); err != nil {
			return "", fmt.Errorf("the package's signature does not verify against the registry's signing keys: %w", err)
		}
		ids = append(ids, fmt.Sprintf("%016X", s.KeyID))
	}
	if payloadSigned {
		ring, err := keyring(keys)
		if err != nil {
			return "", err
		}
		if len(ring) == 0 {
			return "", fmt.Errorf("the package's signature does not verify against the registry's signing keys: %w", signingkeys.ErrUnknownSign)
		}
		if _, err := Verify(file, size, ring); err != nil {
			return "", fmt.Errorf("the package's signature does not verify against the registry's signing keys: %w", err)
		}
		for _, s := range p.Signatures {
			if !s.HeaderOnly {
				ids = append(ids, fmt.Sprintf("%016X", s.KeyID))
			}
		}
	}
	return strings.Join(uniqueStrings(ids), ","), nil
}

// keyring reads the registered, not revoked OpenPGP keys.
func keyring(keys []signingkeys.Key) (openpgp.EntityList, error) {
	var ring openpgp.EntityList
	for _, k := range keys {
		if k.RevokedAt != nil || k.KeyType == signingkeys.KeyTypeRSA {
			continue
		}
		es, err := openpgp.ReadArmoredKeyRing(strings.NewReader(k.PublicKey))
		if err != nil {
			return nil, fmt.Errorf("registered key %s cannot be read: %v", k.Fingerprint, err)
		}
		ring = append(ring, es...)
	}
	return ring, nil
}

func uniqueStrings(in []string) []string {
	seen := make(map[string]bool, len(in))
	var out []string
	for _, s := range in {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}
