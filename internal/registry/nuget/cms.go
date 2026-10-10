package nuget

import (
	"bytes"
	"crypto"
	"crypto/ecdsa"
	"crypto/rsa"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/asn1"
	"errors"
	"fmt"
	"math/big"
)

// A NuGet signature is a CMS (RFC 5652) SignedData, DER encoded. This reads
// just what it uses: one signer, optional countersignatures and an RFC 3161
// timestamp as unsigned attributes. Anything else (BER with indefinite
// lengths, RSA-PSS, a weak digest) is refused rather than guessed at.

var (
	oidSignedData     = asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 7, 2}
	oidMessageDigest  = asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 9, 4}
	oidCommitment     = asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 9, 16, 2, 16}
	oidCounterSig     = asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 9, 6}
	oidTimestampToken = asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 9, 16, 2, 14}
	oidProofOfOrigin  = asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 9, 16, 6, 1}
	oidProofOfReceipt = asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 9, 16, 6, 2}
)

var (
	oidSHA256 = asn1.ObjectIdentifier{2, 16, 840, 1, 101, 3, 4, 2, 1}
	oidSHA384 = asn1.ObjectIdentifier{2, 16, 840, 1, 101, 3, 4, 2, 2}
	oidSHA512 = asn1.ObjectIdentifier{2, 16, 840, 1, 101, 3, 4, 2, 3}
)

var (
	oidRSAEncryption = asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 1, 1}
	oidSHA256WithRSA = asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 1, 11}
	oidSHA384WithRSA = asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 1, 12}
	oidSHA512WithRSA = asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 1, 13}
	oidECDSASHA256   = asn1.ObjectIdentifier{1, 2, 840, 10045, 4, 3, 2}
	oidECDSASHA384   = asn1.ObjectIdentifier{1, 2, 840, 10045, 4, 3, 3}
	oidECDSASHA512   = asn1.ObjectIdentifier{1, 2, 840, 10045, 4, 3, 4}
)

type contentInfo struct {
	Type    asn1.ObjectIdentifier
	Content asn1.RawValue `asn1:"explicit,tag:0"`
}

type signedData struct {
	Version int
	Digests []pkix.AlgorithmIdentifier `asn1:"set"`
	Encap   struct {
		Type    asn1.ObjectIdentifier
		Content asn1.RawValue `asn1:"explicit,optional,tag:0"`
	}
	Certs   asn1.RawValue `asn1:"optional,tag:0"`
	CRLs    asn1.RawValue `asn1:"optional,tag:1"`
	Signers []signer      `asn1:"set"`
}

// signer is a SignerInfo.
type signer struct {
	Version       int
	SID           asn1.RawValue
	DigestAlg     pkix.AlgorithmIdentifier
	SignedAttrs   asn1.RawValue `asn1:"optional,tag:0"`
	SigAlg        pkix.AlgorithmIdentifier
	Signature     []byte
	UnsignedAttrs asn1.RawValue `asn1:"optional,tag:1"`
}

type attribute struct {
	Type   asn1.ObjectIdentifier
	Values []asn1.RawValue `asn1:"set"`
}

// cms is a parsed SignedData.
type cms struct {
	content []byte
	certs   []*x509.Certificate
	signers []signer
}

// parseCMS reads a DER SignedData.
func parseCMS(der []byte) (*cms, error) {
	var ci contentInfo
	if rest, err := asn1.Unmarshal(der, &ci); err != nil || len(rest) > 0 {
		return nil, errors.New("not a DER CMS structure")
	}
	if !ci.Type.Equal(oidSignedData) {
		return nil, errors.New("not a SignedData")
	}
	var sd signedData
	if _, err := asn1.Unmarshal(ci.Content.Bytes, &sd); err != nil {
		return nil, fmt.Errorf("unreadable SignedData: %w", err)
	}
	out := &cms{signers: sd.Signers}
	if c := sd.Encap.Content; len(c.FullBytes) > 0 {
		// The content is an OCTET STRING inside the [0] wrapper.
		var octets []byte
		if _, err := asn1.Unmarshal(c.Bytes, &octets); err != nil {
			return nil, errors.New("unreadable signed content")
		}
		out.content = octets
	}
	certs, err := parseCertificates(sd.Certs.Bytes)
	if err != nil {
		return nil, err
	}
	out.certs = certs
	return out, nil
}

// parseCertificates reads the certificates in a CMS certificate set, skipping
// any it cannot parse.
func parseCertificates(set []byte) ([]*x509.Certificate, error) {
	var certs []*x509.Certificate
	for len(set) > 0 {
		var raw asn1.RawValue
		rest, err := asn1.Unmarshal(set, &raw)
		if err != nil {
			return nil, errors.New("unreadable certificate set")
		}
		set = rest
		if c, err := x509.ParseCertificate(raw.FullBytes); err == nil {
			certs = append(certs, c)
		}
	}
	return certs, nil
}

// attributes reads a signer's signed or unsigned attributes.
func attributes(set asn1.RawValue) ([]attribute, error) {
	var out []attribute
	rest := set.Bytes
	for len(rest) > 0 {
		var a attribute
		var err error
		if rest, err = asn1.Unmarshal(rest, &a); err != nil {
			return nil, errors.New("unreadable attributes")
		}
		out = append(out, a)
	}
	return out, nil
}

func findAttr(attrs []attribute, oid asn1.ObjectIdentifier) []asn1.RawValue {
	for _, a := range attrs {
		if a.Type.Equal(oid) {
			return a.Values
		}
	}
	return nil
}

// commitment is the commitment type a signer states: proof of origin for an
// author, proof of receipt for a repository.
func commitment(attrs []attribute) asn1.ObjectIdentifier {
	for _, v := range findAttr(attrs, oidCommitment) {
		var ct struct {
			Type asn1.ObjectIdentifier
		}
		if _, err := asn1.Unmarshal(v.FullBytes, &ct); err == nil {
			return ct.Type
		}
	}
	return nil
}

func (s signer) isRepository(attrs []attribute) bool {
	return commitment(attrs).Equal(oidProofOfReceipt)
}

// certFor finds the certificate a signer identifies, by issuer and serial or by
// subject key identifier.
func (c *cms) certFor(sid asn1.RawValue) *x509.Certificate {
	if sid.Class == asn1.ClassContextSpecific && sid.Tag == 0 {
		for _, cert := range c.certs {
			if bytes.Equal(cert.SubjectKeyId, sid.Bytes) {
				return cert
			}
		}
		return nil
	}
	var is struct {
		Issuer asn1.RawValue
		Serial *big.Int
	}
	if _, err := asn1.Unmarshal(sid.FullBytes, &is); err != nil {
		return nil
	}
	for _, cert := range c.certs {
		if cert.SerialNumber.Cmp(is.Serial) == 0 && bytes.Equal(cert.RawIssuer, is.Issuer.FullBytes) {
			return cert
		}
	}
	return nil
}

func hashOf(alg asn1.ObjectIdentifier) (crypto.Hash, bool) {
	switch {
	case alg.Equal(oidSHA256):
		return crypto.SHA256, true
	case alg.Equal(oidSHA384):
		return crypto.SHA384, true
	case alg.Equal(oidSHA512):
		return crypto.SHA512, true
	}
	return 0, false
}

// verifySigner checks that s signed content: the message digest it states is
// the digest of content, and its signature over its signed attributes verifies
// with cert's key. It does not judge whether cert is trusted.
func verifySigner(s signer, cert *x509.Certificate, content []byte) error {
	h, ok := hashOf(s.DigestAlg.Algorithm)
	if !ok {
		return errors.New("a digest algorithm weaker than SHA-256")
	}
	attrs, err := attributes(s.SignedAttrs)
	if err != nil || len(s.SignedAttrs.FullBytes) == 0 {
		return errors.New("a signer without signed attributes")
	}
	md := findAttr(attrs, oidMessageDigest)
	if len(md) != 1 {
		return errors.New("a signer without a message digest")
	}
	var want []byte
	if _, err := asn1.Unmarshal(md[0].FullBytes, &want); err != nil {
		return errors.New("an unreadable message digest")
	}
	hasher := h.New()
	hasher.Write(content)
	if !bytes.Equal(hasher.Sum(nil), want) {
		return errors.New("the signed content does not match its digest")
	}

	// The signature is over the attributes re-encoded as an ordinary SET.
	toSign := bytes.Clone(s.SignedAttrs.FullBytes)
	toSign[0] = 0x31
	hasher = h.New()
	hasher.Write(toSign)
	sum := hasher.Sum(nil)

	switch pub := cert.PublicKey.(type) {
	case *rsa.PublicKey:
		if !isRSAAlg(s.SigAlg.Algorithm) {
			return errors.New("an unsupported RSA signature scheme")
		}
		if err := rsa.VerifyPKCS1v15(pub, h, sum, s.Signature); err != nil {
			return errors.New("the signature does not verify")
		}
	case *ecdsa.PublicKey:
		if !isECDSAAlg(s.SigAlg.Algorithm) || !ecdsa.VerifyASN1(pub, sum, s.Signature) {
			return errors.New("the signature does not verify")
		}
	default:
		return errors.New("an unsupported key type")
	}
	return nil
}

func isRSAAlg(a asn1.ObjectIdentifier) bool {
	return a.Equal(oidRSAEncryption) || a.Equal(oidSHA256WithRSA) || a.Equal(oidSHA384WithRSA) || a.Equal(oidSHA512WithRSA)
}

func isECDSAAlg(a asn1.ObjectIdentifier) bool {
	return a.Equal(oidECDSASHA256) || a.Equal(oidECDSASHA384) || a.Equal(oidECDSASHA512)
}
