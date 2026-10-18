package sigstoreverify

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"testing"
)

const cosignSignPredicate = "https://sigstore.dev/cosign/sign/v1"

// keyedBundle is what `cosign sign --key ... --new-bundle-format` writes: an
// in-toto statement about the image's digest, in a DSSE envelope signed with the
// key, and a hint of the key where a certificate would be.
func keyedBundle(t *testing.T, key *ecdsa.PrivateKey, digest []byte, predicate string) []byte {
	t.Helper()
	statement := []byte(`{"_type":"https://in-toto.io/Statement/v1","subject":[{"digest":{"sha256":"` + hex.EncodeToString(digest) + `"}}],"predicateType":"` + predicate + `","predicate":{}}`)
	const payloadType = "application/vnd.in-toto+json"
	// DSSE signs the pre-authentication encoding of the payload, not the payload.
	pae := fmt.Sprintf("DSSEv1 %d %s %d %s", len(payloadType), payloadType, len(statement), statement)
	sum := sha256.Sum256([]byte(pae))
	sig, err := ecdsa.SignASN1(rand.Reader, key, sum[:])
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKIXPublicKey(&key.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	hint := sha256.Sum256(der)
	out, err := json.Marshal(map[string]any{
		"mediaType":            "application/vnd.dev.sigstore.bundle.v0.3+json",
		"verificationMaterial": map[string]any{"publicKey": map[string]string{"hint": base64.StdEncoding.EncodeToString(hint[:])}},
		"dsseEnvelope": map[string]any{
			"payload":     base64.StdEncoding.EncodeToString(statement),
			"payloadType": payloadType,
			"signatures":  []map[string]string{{"sig": base64.StdEncoding.EncodeToString(sig)}},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func newKey(t *testing.T) *ecdsa.PrivateKey {
	t.Helper()
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return k
}

func TestVerifyKeyed(t *testing.T) {
	sum := sha256.Sum256([]byte("an image manifest"))
	signer, other := newKey(t), newKey(t)
	bundle := keyedBundle(t, signer, sum[:], cosignSignPredicate)

	// Verified by the key that signed it, wherever it is among the keys given.
	for name, keys := range map[string][]crypto.PublicKey{
		"alone":  {&signer.PublicKey},
		"second": {&other.PublicKey, &signer.PublicKey},
	} {
		got, err := VerifyKeyed(bundle, "sha256", sum[:], keys)
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if got.PredicateType != cosignSignPredicate || keys[got.Key] != crypto.PublicKey(&signer.PublicKey) {
			t.Errorf("%s: %+v", name, got)
		}
	}

	// Not by another key, not for another digest, not when malformed.
	if _, err := VerifyKeyed(bundle, "sha256", sum[:], []crypto.PublicKey{&other.PublicKey}); !errors.Is(err, ErrInvalid) {
		t.Errorf("another key: %v", err)
	}
	wrong := sha256.Sum256([]byte("another image"))
	if _, err := VerifyKeyed(bundle, "sha256", wrong[:], []crypto.PublicKey{&signer.PublicKey}); !errors.Is(err, ErrInvalid) {
		t.Errorf("another digest: %v", err)
	}
	if _, err := VerifyKeyed([]byte(`{"mediaType":`), "sha256", sum[:], []crypto.PublicKey{&signer.PublicKey}); !errors.Is(err, ErrInvalid) {
		t.Errorf("malformed: %v", err)
	}

	// With no key there is nothing to say about the bundle.
	if _, err := VerifyKeyed(bundle, "sha256", sum[:], nil); !errors.Is(err, ErrNoKeys) || errors.Is(err, ErrInvalid) {
		t.Errorf("no keys: %v", err)
	}
}

// A statement altered after it was signed no longer matches its signature.
func TestVerifyKeyed_AnAlteredStatementIsInvalid(t *testing.T) {
	sum := sha256.Sum256([]byte("an image manifest"))
	signer := newKey(t)
	var doc map[string]any
	if err := json.Unmarshal(keyedBundle(t, signer, sum[:], cosignSignPredicate), &doc); err != nil {
		t.Fatal(err)
	}
	other := sha256.Sum256([]byte("another image"))
	altered := `{"_type":"https://in-toto.io/Statement/v1","subject":[{"digest":{"sha256":"` + hex.EncodeToString(other[:]) + `"}}],"predicateType":"` + cosignSignPredicate + `","predicate":{}}`
	doc["dsseEnvelope"].(map[string]any)["payload"] = base64.StdEncoding.EncodeToString([]byte(altered))
	bundle, _ := json.Marshal(doc)

	// The statement now names another image, and the signature is for the old one.
	for _, d := range [][]byte{sum[:], other[:]} {
		if _, err := VerifyKeyed(bundle, "sha256", d, []crypto.PublicKey{&signer.PublicKey}); !errors.Is(err, ErrInvalid) {
			t.Errorf("an altered bundle for %x: %v", d[:4], err)
		}
	}
}

// The statement's type is reported, so a caller can tell a signature from some
// other attestation about the same image.
func TestVerifyKeyed_ReportsThePredicateType(t *testing.T) {
	sum := sha256.Sum256([]byte("an image manifest"))
	key := newKey(t)
	got, err := VerifyKeyed(keyedBundle(t, key, sum[:], "https://slsa.dev/provenance/v1"), "sha256", sum[:], []crypto.PublicKey{&key.PublicKey})
	if err != nil || got.PredicateType != "https://slsa.dev/provenance/v1" {
		t.Fatalf("%+v, %v", got, err)
	}
}
