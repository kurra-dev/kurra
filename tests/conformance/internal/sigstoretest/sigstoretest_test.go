package sigstoretest

import (
	"crypto/sha256"
	"crypto/sha512"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"strconv"
	"testing"

	"github.com/sigstore/sigstore-go/pkg/bundle"
	"github.com/sigstore/sigstore-go/pkg/fulcio/certificate"
	"github.com/sigstore/sigstore-go/pkg/root"
	"github.com/sigstore/sigstore-go/pkg/verify"
)

// verifyAs checks a bundle the way a registry does: a certificate timestamp, a
// transparency-log entry and an observer timestamp, for this artifact digest.
func verifyAs(t *testing.T, trusted, bundleJSON []byte, algorithm string, digest []byte) (*verify.VerificationResult, error) {
	t.Helper()
	tr, err := root.NewTrustedRootFromJSON(trusted)
	if err != nil {
		t.Fatalf("trusted root: %v", err)
	}
	var b bundle.Bundle
	if err := b.UnmarshalJSON(bundleJSON); err != nil {
		t.Fatalf("bundle: %v", err)
	}
	v, err := verify.NewVerifier(tr,
		verify.WithSignedCertificateTimestamps(1), verify.WithTransparencyLog(1), verify.WithObserverTimestamps(1))
	if err != nil {
		t.Fatalf("verifier: %v", err)
	}
	san, _ := verify.NewSANMatcher("", ".*")
	iss, _ := verify.NewIssuerMatcher("", ".*")
	id, err := verify.NewCertificateIdentity(san, iss, certificate.Extensions{})
	if err != nil {
		t.Fatalf("identity: %v", err)
	}
	return v.Verify(&b, verify.NewPolicy(verify.WithArtifactDigest(algorithm, digest), verify.WithCertificateIdentity(id)))
}

func attest(t *testing.T, a *Authority, artifact []byte) (bundleJSON, digest []byte) {
	t.Helper()
	sum := sha512.Sum512(artifact)
	st := Statement("pkg:npm/widget@1.0.0", "sha512", hex.EncodeToString(sum[:]), DefaultIdentity)
	b, err := a.Bundle(DefaultIdentity, st)
	if err != nil {
		t.Fatalf("bundle: %v", err)
	}
	return b, sum[:]
}

func authority(t *testing.T, seed string) *Authority {
	t.Helper()
	a, err := New(seed)
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func trustRoot(t *testing.T, a *Authority) []byte {
	t.Helper()
	doc, err := a.TrustedRootJSON()
	if err != nil {
		t.Fatal(err)
	}
	return doc
}

func TestBundleVerifiesAgainstItsOwnTrustRoot(t *testing.T) {
	a := authority(t, "a")
	b, digest := attest(t, a, []byte("the tarball"))
	res, err := verifyAs(t, trustRoot(t, a), b, "sha512", digest)
	if err != nil {
		t.Fatalf("verify: %v", err)
	}
	if res.Signature == nil || res.Signature.Certificate == nil {
		t.Fatal("no certificate in the result")
	}
	ext := res.Signature.Certificate.Extensions
	if ext.SourceRepositoryURI != DefaultIdentity.Repository || ext.SourceRepositoryRef != DefaultIdentity.Ref ||
		ext.BuildSignerURI != DefaultIdentity.Workflow {
		t.Errorf("identity read back as %+v", ext)
	}
	if res.Statement == nil || res.Statement.PredicateType != "https://slsa.dev/provenance/v1" {
		t.Errorf("statement = %+v", res.Statement)
	}
}

func TestBundleDoesNotVerifyForOtherBytes(t *testing.T) {
	a := authority(t, "a")
	b, _ := attest(t, a, []byte("the tarball"))
	other := sha512.Sum512([]byte("another tarball"))
	if _, err := verifyAs(t, trustRoot(t, a), b, "sha512", other[:]); err == nil {
		t.Error("verified for a digest it does not name")
	}
}

func TestBundleDoesNotVerifyAgainstAnotherAuthority(t *testing.T) {
	b, digest := attest(t, authority(t, "a"), []byte("the tarball"))
	if _, err := verifyAs(t, trustRoot(t, authority(t, "b")), b, "sha512", digest); err == nil {
		t.Error("verified against a trust root that does not hold its authority")
	}
}

// The harness that configures a registry and the fixture that signs for it are
// different processes, so two Authorities of one seed have to be one Sigstore.
func TestAuthoritiesOfOneSeedAreOneSigstore(t *testing.T) {
	b, digest := attest(t, authority(t, "a"), []byte("the tarball"))
	if _, err := verifyAs(t, trustRoot(t, authority(t, "a")), b, "sha512", digest); err != nil {
		t.Fatalf("a bundle of one Authority against the trust root of another with its seed: %v", err)
	}
}

// bundleFromCosign is how kurra reads a cosign signature manifest: the
// annotations become a bundle of a signature over the payload's digest.
func bundleFromCosign(t *testing.T, c Cosign, digest []byte) []byte {
	t.Helper()
	block, _ := pem.Decode([]byte(c.Certificate))
	if block == nil {
		t.Fatal("certificate is not PEM")
	}
	var rb struct {
		SignedEntryTimestamp string `json:"SignedEntryTimestamp"`
		Payload              struct {
			Body           string `json:"body"`
			IntegratedTime int64  `json:"integratedTime"`
			LogIndex       int64  `json:"logIndex"`
			LogID          string `json:"logID"`
		} `json:"Payload"`
	}
	if err := json.Unmarshal([]byte(c.Bundle), &rb); err != nil {
		t.Fatal(err)
	}
	logID, err := hex.DecodeString(rb.Payload.LogID)
	if err != nil {
		t.Fatal(err)
	}
	out, err := json.Marshal(map[string]any{
		"mediaType": "application/vnd.dev.sigstore.bundle+json;version=0.1",
		"verificationMaterial": map[string]any{
			"x509CertificateChain": map[string]any{"certificates": []map[string]any{{"rawBytes": base64.StdEncoding.EncodeToString(block.Bytes)}}},
			"tlogEntries": []map[string]any{{
				"logIndex":          strconv.FormatInt(rb.Payload.LogIndex, 10),
				"logId":             map[string]any{"keyId": base64.StdEncoding.EncodeToString(logID)},
				"kindVersion":       map[string]any{"kind": "hashedrekord", "version": "0.0.1"},
				"integratedTime":    strconv.FormatInt(rb.Payload.IntegratedTime, 10),
				"inclusionPromise":  map[string]any{"signedEntryTimestamp": rb.SignedEntryTimestamp},
				"canonicalizedBody": rb.Payload.Body,
			}},
		},
		"messageSignature": map[string]any{
			"messageDigest": map[string]any{"algorithm": "SHA2_256", "digest": base64.StdEncoding.EncodeToString(digest)},
			"signature":     c.Signature,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestCosignSignatureVerifiesAsKurraReadsIt(t *testing.T) {
	a := authority(t, "a")
	payload := []byte(`{"critical":{"image":{"docker-manifest-digest":"sha256:00"}}}`)
	c, err := a.CosignSignature(DefaultIdentity, payload)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(payload)
	b := bundleFromCosign(t, c, sum[:])
	if _, err := verifyAs(t, trustRoot(t, a), b, "sha256", sum[:]); err != nil {
		t.Fatalf("verify: %v", err)
	}
	if _, err := verifyAs(t, trustRoot(t, authority(t, "b")), b, "sha256", sum[:]); err == nil {
		t.Error("verified against a trust root that does not hold its authority")
	}
	other := sha256.Sum256([]byte("another payload"))
	if _, err := verifyAs(t, trustRoot(t, a), b, "sha256", other[:]); err == nil {
		t.Error("verified for a payload it does not sign")
	}
}
