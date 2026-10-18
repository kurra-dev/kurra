package sigstoreverify

import (
	"bytes"
	"crypto"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/sigstore/sigstore-go/pkg/bundle"
	"github.com/sigstore/sigstore-go/pkg/root"
	"github.com/sigstore/sigstore-go/pkg/verify"
	"github.com/sigstore/sigstore/pkg/signature"
)

// ErrNoKeys is returned when VerifyKeyed has no key to check a bundle against.
// It says nothing about the bundle.
var ErrNoKeys = errors.New("sigstoreverify: no keys to verify against")

// KeyedResult is what a bundle signed with a key says once it verifies.
type KeyedResult struct {
	// Key is the index in the keys passed of the one that verified it.
	Key int
	// PredicateType is the type of the in-toto statement the bundle wraps, when
	// it wraps one.
	PredicateType string
}

// VerifyKeyed checks a bundle signed with a key, not a Fulcio certificate,
// against public keys the caller trusts, and that it attests exactly the
// artifact digest. A key-based bundle carries only a hint of its key, so every
// key is tried; the trust is in the keys given, which is why no transparency
// log or timestamp is required of it. A bundle no key verifies, that is
// malformed, or that attests another digest is ErrInvalid.
func VerifyKeyed(bundleJSON []byte, algorithm string, digest []byte, keys []crypto.PublicKey) (KeyedResult, error) {
	if len(keys) == 0 {
		return KeyedResult{}, ErrNoKeys
	}
	var b bundle.Bundle
	if err := b.UnmarshalJSON(bundleJSON); err != nil {
		return KeyedResult{}, fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	verifiers := make([]signature.Verifier, 0, len(keys))
	for _, k := range keys {
		v, err := signature.LoadVerifier(k, crypto.SHA256)
		if err != nil {
			return KeyedResult{}, fmt.Errorf("sigstoreverify: key: %w", err)
		}
		verifiers = append(verifiers, v)
	}
	any := &anyKey{verifiers: verifiers, matched: -1}
	material := root.NewTrustedPublicKeyMaterial(func(string) (root.TimeConstrainedVerifier, error) { return any, nil })
	sev, err := verify.NewVerifier(material, verify.WithNoObserverTimestamps())
	if err != nil {
		return KeyedResult{}, fmt.Errorf("sigstoreverify: build verifier: %w", err)
	}
	res, err := sev.Verify(&b, verify.NewPolicy(verify.WithArtifactDigest(algorithm, digest), verify.WithKey()))
	if err != nil {
		return KeyedResult{}, fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	out := KeyedResult{Key: any.matched}
	if res.Statement != nil {
		out.PredicateType = res.Statement.PredicateType
	}
	return out, nil
}

// anyKey is a verifier that accepts a signature any of its keys made, and notes
// which.
type anyKey struct {
	verifiers []signature.Verifier
	matched   int
}

func (a *anyKey) ValidAtTime(time.Time) bool { return true }

func (a *anyKey) PublicKey(opts ...signature.PublicKeyOption) (crypto.PublicKey, error) {
	return a.verifiers[0].PublicKey(opts...)
}

func (a *anyKey) VerifySignature(sig, message io.Reader, opts ...signature.VerifyOption) error {
	// A reader can be read once, and each key reads it.
	sigBytes, err := io.ReadAll(sig)
	if err != nil {
		return err
	}
	msgBytes, err := io.ReadAll(message)
	if err != nil {
		return err
	}
	var last error
	for i, v := range a.verifiers {
		err := v.VerifySignature(bytes.NewReader(sigBytes), bytes.NewReader(msgBytes), opts...)
		if err == nil {
			a.matched = i
			return nil
		}
		last = err
	}
	return last
}
