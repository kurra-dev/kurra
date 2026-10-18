// Package notationverify checks a Notation signature of an image, a Notary
// Project envelope kept as an OCI referrer, against certificates a caller
// trusts. The Notary Project's own library reads the envelope, checks its
// signature against the signing certificate and the certificate profile of its
// chain; what is trusted, when the chain is valid, whether the signature has
// expired and which image it is about are decided here.
//
// Revocation of the signing certificate is not checked, and neither is a
// timestamp countersignature: a signature without an authentic signing time is
// judged by whether its chain is valid now.
package notationverify

import (
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/notaryproject/notation-core-go/signature"
	_ "github.com/notaryproject/notation-core-go/signature/cose" // registers the COSE envelope
	_ "github.com/notaryproject/notation-core-go/signature/jws"  // registers the JWS envelope
)

// Envelope media types of a Notation signature.
const (
	MediaTypeJWS  = "application/jose+json"
	MediaTypeCOSE = "application/cose"
)

// PayloadMediaType is the content type of what a Notation signature signs.
const PayloadMediaType = "application/vnd.cncf.notary.payload.v1+json"

var (
	// ErrInvalid wraps every reason a signature does not hold up as a signature
	// of the image: it is malformed, does not verify, has expired, is about
	// another image, or its certificates are not valid.
	ErrInvalid = errors.New("notationverify: signature does not hold up")
	// ErrUntrusted is returned for a signature that holds up and whose chain
	// contains none of the trusted certificates.
	ErrUntrusted = errors.New("notationverify: signed by a certificate that is not trusted")
)

// Target is the image the signature must be about.
type Target struct {
	// Digest is the image manifest's digest, sha256:<hex>.
	Digest string
	// Size is its size in bytes, when known; zero skips the check.
	Size int64
}

// Result is what a signature that verifies says.
type Result struct {
	// Trusted is the index in the trusted certificates of the one the signature
	// was trusted from: the one of them nearest the signing certificate.
	Trusted int
	// SigningScheme is notary.x509 or notary.x509.signingAuthority.
	SigningScheme string
	// SigningTime is the time the signature claims; the signing authority's own
	// word for it under notary.x509.signingAuthority.
	SigningTime time.Time
}

// Verify checks envelope, of media type mediaType, against trusted: it must be
// a signature of target whose certificate chain contains one of them, with the
// chain valid at now (at the authentic signing time, under the signing
// authority scheme), and not expired. A signature that is not trusted is
// ErrUntrusted, and any other failure to hold up is ErrInvalid.
func Verify(mediaType string, envelope []byte, trusted []*x509.Certificate, target Target, now time.Time) (Result, error) {
	env, err := signature.ParseEnvelope(mediaType, envelope)
	if err != nil {
		return Result{}, fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	content, err := env.Verify()
	if err != nil {
		return Result{}, fmt.Errorf("%w: %v", ErrInvalid, err)
	}

	if err := checkTarget(content.Payload, target); err != nil {
		return Result{}, err
	}
	info := content.SignerInfo
	if exp := info.SignedAttributes.Expiry; !exp.IsZero() && now.After(exp) {
		return Result{}, fmt.Errorf("%w: the signature expired at %s", ErrInvalid, exp.UTC().Format(time.RFC3339))
	}

	// The chain is trusted from the certificate of it nearest the signer that is
	// one of the trusted. The library has checked that each certificate of the
	// chain was issued by the next.
	chain := info.CertificateChain
	at, which := -1, -1
	for i, c := range chain {
		for j, t := range trusted {
			if c.Equal(t) {
				at, which = i, j
				break
			}
		}
		if at >= 0 {
			break
		}
	}
	if at < 0 {
		return Result{}, ErrUntrusted
	}

	// Without a signing time a signing authority vouches for, the chain has to be
	// valid now.
	when := now
	if info.SignedAttributes.SigningScheme == signature.SigningSchemeX509SigningAuthority {
		authentic, err := info.AuthenticSigningTime()
		if err != nil {
			return Result{}, fmt.Errorf("%w: %v", ErrInvalid, err)
		}
		when = authentic
	}
	for _, c := range chain[:at+1] {
		if when.Before(c.NotBefore) || when.After(c.NotAfter) {
			return Result{}, fmt.Errorf("%w: the certificate %q is not valid at %s", ErrInvalid, c.Subject.String(), when.UTC().Format(time.RFC3339))
		}
	}
	return Result{Trusted: which, SigningScheme: string(info.SignedAttributes.SigningScheme), SigningTime: info.SignedAttributes.SigningTime}, nil
}

// checkTarget holds the payload to the image: it is a Notation payload, and its
// target artifact is the image's digest.
func checkTarget(p signature.Payload, target Target) error {
	if p.ContentType != PayloadMediaType {
		return fmt.Errorf("%w: the payload is %q, not a Notation payload", ErrInvalid, p.ContentType)
	}
	var doc struct {
		TargetArtifact struct {
			Digest string `json:"digest"`
			Size   int64  `json:"size"`
		} `json:"targetArtifact"`
	}
	if err := json.Unmarshal(p.Content, &doc); err != nil {
		return fmt.Errorf("%w: the payload is malformed", ErrInvalid)
	}
	if doc.TargetArtifact.Digest != target.Digest {
		return fmt.Errorf("%w: the signature is about another image", ErrInvalid)
	}
	if target.Size > 0 && doc.TargetArtifact.Size > 0 && doc.TargetArtifact.Size != target.Size {
		return fmt.Errorf("%w: the signature is about an image of another size", ErrInvalid)
	}
	return nil
}
