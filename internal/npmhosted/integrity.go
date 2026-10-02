package npmhosted

import (
	"bytes"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
)

// checkClientDist compares the "dist" object of a published manifest with
// the digests of the tarball that came with it. npm clients send both
// dist.shasum (sha1, hex) and dist.integrity (SRI, usually sha512); a value
// that disagrees with the bytes means a corrupted or tampered request, so
// the publish is refused. Absent values are fine (other tools may omit
// them), and algorithms kurra does not compute are ignored. The client's
// values are never stored: the caller derives dist from the bytes.
func checkClientDist(dist any, sha1Sum, sha512Sum []byte) error {
	if dist == nil {
		return nil
	}
	obj, ok := dist.(map[string]any)
	if !ok {
		return errors.New("dist must be an object")
	}
	if raw, present := obj["shasum"]; present && raw != nil {
		s, ok := raw.(string)
		if !ok {
			return errors.New("dist.shasum must be a string")
		}
		if s != "" && !strings.EqualFold(s, hex.EncodeToString(sha1Sum)) {
			return fmt.Errorf("dist.shasum %q does not match the tarball (sha1 %s); nothing was published", s, hex.EncodeToString(sha1Sum))
		}
	}
	if raw, present := obj["integrity"]; present && raw != nil {
		s, ok := raw.(string)
		if !ok {
			return errors.New("dist.integrity must be a string")
		}
		if err := checkSRI(s, map[string][]byte{"sha1": sha1Sum, "sha512": sha512Sum}); err != nil {
			return err
		}
	}
	return nil
}

// checkSRI checks a space-separated Subresource Integrity string against the
// digests of the algorithms in known: when the string names an algorithm in
// known, at least one of its entries for that algorithm must match.
func checkSRI(sri string, known map[string][]byte) error {
	seen := make(map[string]bool)
	matched := make(map[string]bool)
	for _, tok := range strings.Fields(sri) {
		algo, rest, found := strings.Cut(tok, "-")
		want, isKnown := known[algo]
		if !found || !isKnown {
			continue
		}
		seen[algo] = true
		digest, _, _ := strings.Cut(rest, "?")
		got, err := base64.StdEncoding.DecodeString(digest)
		if err != nil {
			return fmt.Errorf("dist.integrity %q is not valid: %v", sri, err)
		}
		if bytes.Equal(got, want) {
			matched[algo] = true
		}
	}
	for algo := range seen {
		if !matched[algo] {
			return fmt.Errorf("dist.integrity %q does not match the tarball (%s); nothing was published", sri, algo)
		}
	}
	return nil
}
