// Package sigstoreverify checks a Sigstore bundle offline against a pinned
// trust root and reports who signed it. It makes no network call: the public
// good trust root is embedded, and a caller passes any other as bytes.
//
// It proves a bundle is a genuine Sigstore attestation of one exact artifact
// digest (a real signature, a Fulcio certificate chaining to the root, a
// transparency-log entry). It does not decide whether the signer is one worth
// trusting; the Identity it returns is for a policy to judge.
package sigstoreverify

import (
	"crypto/sha256"
	"crypto/sha512"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"sync"

	_ "embed"

	"github.com/sigstore/sigstore-go/pkg/bundle"
	"github.com/sigstore/sigstore-go/pkg/fulcio/certificate"
	"github.com/sigstore/sigstore-go/pkg/root"
	"github.com/sigstore/sigstore-go/pkg/verify"
)

//go:embed trusted_root.json
var publicGoodTrustedRoot []byte

// ErrInvalid wraps every reason a bundle does not vouch for the artifact: it is
// malformed, its signature or certificate chain does not verify, or it attests
// a different digest.
var ErrInvalid = errors.New("sigstoreverify: bundle does not verify")

// Input is what to verify.
type Input struct {
	// Bundle is the Sigstore bundle JSON.
	Bundle []byte
	// Algorithm and Digest are the artifact's digest ("sha256" and its raw
	// bytes, for instance). The bundle must attest exactly this.
	Algorithm string
	Digest    []byte
	// TrustedRoot is a trust root JSON document; nil means Sigstore's public
	// good instance.
	TrustedRoot []byte
}

// Identity is the signer a verified bundle names, read from its Fulcio
// certificate.
type Identity struct {
	// Issuer is the OIDC issuer that vouched for the signer, such as
	// "https://token.actions.githubusercontent.com".
	Issuer string
	// Subject is the certificate's subject alternative name, which for a CI
	// workflow is its workflow URI.
	Subject string
	// Repository, Ref and Workflow locate the build that produced the
	// artifact; Workflow is the workflow file and ref that signed.
	Repository string
	Ref        string
	Workflow   string
	RunURI     string
	// PredicateType is the in-toto statement's predicate type.
	PredicateType string
}

// Label is the identity in one line for a screen or a log: the workflow when
// the certificate names one, else the subject.
func (i Identity) Label() string {
	switch {
	case i.Workflow != "":
		return i.Workflow
	case i.Repository != "":
		return i.Repository
	}
	return i.Subject
}

var (
	defaultRootOnce sync.Once
	defaultRoot     *root.TrustedRoot
	defaultRootErr  error
)

func trustedRoot(raw []byte) (*root.TrustedRoot, error) {
	if raw != nil {
		return root.NewTrustedRootFromJSON(raw)
	}
	defaultRootOnce.Do(func() {
		defaultRoot, defaultRootErr = root.NewTrustedRootFromJSON(publicGoodTrustedRoot)
	})
	return defaultRoot, defaultRootErr
}

// Verify checks in.Bundle attests in.Digest and returns the signer. A bundle
// that does not vouch for the artifact is an error wrapping ErrInvalid. Any
// other error means verification could not run (an unusable trust root), which
// says nothing about the bundle.
func Verify(in Input) (Identity, error) {
	tr, err := trustedRoot(in.TrustedRoot)
	if err != nil {
		return Identity{}, fmt.Errorf("sigstoreverify: trust root: %w", err)
	}
	var b bundle.Bundle
	if err := b.UnmarshalJSON(in.Bundle); err != nil {
		return Identity{}, fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	// A GitHub Actions attestation carries a short-lived certificate with an
	// SCT and a transparency-log entry, and no separate timestamp.
	sev, err := verify.NewVerifier(tr,
		verify.WithSignedCertificateTimestamps(1),
		verify.WithTransparencyLog(1),
		verify.WithObserverTimestamps(1),
	)
	if err != nil {
		return Identity{}, fmt.Errorf("sigstoreverify: build verifier: %w", err)
	}

	// Any signer is accepted here: which identities are acceptable is a policy
	// decision made on the Identity returned. Matching everything, rather than
	// skipping identity checks, is what makes the verified identity available.
	san, err := verify.NewSANMatcher("", ".*")
	if err != nil {
		return Identity{}, err
	}
	issuer, err := verify.NewIssuerMatcher("", ".*")
	if err != nil {
		return Identity{}, err
	}
	anyone, err := verify.NewCertificateIdentity(san, issuer, certificate.Extensions{})
	if err != nil {
		return Identity{}, err
	}
	policy := verify.NewPolicy(verify.WithArtifactDigest(in.Algorithm, in.Digest), verify.WithCertificateIdentity(anyone))

	res, err := sev.Verify(&b, policy)
	if err != nil {
		return Identity{}, fmt.Errorf("%w: %v", ErrInvalid, err)
	}

	var id Identity
	if res.Statement != nil {
		id.PredicateType = res.Statement.PredicateType
	}
	// The observed identity is the leaf certificate's; VerifiedIdentity only
	// echoes the catch-all matcher above.
	if res.Signature != nil && res.Signature.Certificate != nil {
		c := res.Signature.Certificate
		id.Issuer = c.Issuer
		id.Subject = c.SubjectAlternativeName
		id.Repository = c.SourceRepositoryURI
		id.Ref = c.SourceRepositoryRef
		id.Workflow = c.BuildSignerURI
		id.RunURI = c.RunInvocationURI
	}
	return id, nil
}

// FileSHA256 is the SHA-256 of the file at path, for Input.Digest.
func FileSHA256(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return nil, err
	}
	return h.Sum(nil), nil
}

// FileSHA512 is the SHA-512 of the file at path, for Input.Digest.
func FileSHA512(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	h := sha512.New()
	if _, err := io.Copy(h, f); err != nil {
		return nil, err
	}
	return h.Sum(nil), nil
}

// DigestFromHex decodes a hex digest for Input.Digest.
func DigestFromHex(s string) ([]byte, error) {
	b, err := hex.DecodeString(s)
	if err != nil {
		return nil, fmt.Errorf("sigstoreverify: digest is not hex: %w", err)
	}
	return b, nil
}
