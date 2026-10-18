package sigstoretest

import (
	"crypto/sha512"
	"encoding/hex"
	"testing"

	"github.com/sigstore/sigstore-go/pkg/bundle"
	"github.com/sigstore/sigstore-go/pkg/fulcio/certificate"
	"github.com/sigstore/sigstore-go/pkg/root"
	"github.com/sigstore/sigstore-go/pkg/verify"
)

// verifyAs checks a bundle the way a registry does: a certificate timestamp, a
// transparency-log entry and an observer timestamp, for this artifact digest.
func verifyAs(t *testing.T, trusted, bundleJSON []byte, digest []byte) (*verify.VerificationResult, error) {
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
	return v.Verify(&b, verify.NewPolicy(verify.WithArtifactDigest("sha512", digest), verify.WithCertificateIdentity(id)))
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

func TestBundleVerifiesAgainstItsOwnTrustRoot(t *testing.T) {
	a, err := New()
	if err != nil {
		t.Fatal(err)
	}
	trusted, err := a.TrustedRootJSON()
	if err != nil {
		t.Fatal(err)
	}
	b, digest := attest(t, a, []byte("the tarball"))
	res, err := verifyAs(t, trusted, b, digest)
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
	a, _ := New()
	trusted, _ := a.TrustedRootJSON()
	b, _ := attest(t, a, []byte("the tarball"))
	other := sha512.Sum512([]byte("another tarball"))
	if _, err := verifyAs(t, trusted, b, other[:]); err == nil {
		t.Error("verified for a digest it does not name")
	}
}

func TestBundleDoesNotVerifyAgainstAnotherAuthority(t *testing.T) {
	a, _ := New()
	other, _ := New()
	otherRoot, _ := other.TrustedRootJSON()
	b, digest := attest(t, a, []byte("the tarball"))
	if _, err := verifyAs(t, otherRoot, b, digest); err == nil {
		t.Error("verified against a trust root that does not hold its authority")
	}
}
