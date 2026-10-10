package nuget

import (
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/asn1"
	"math/big"
	"time"
)

// Most signed packages outlive the certificate they were signed with, which is
// fine: a timestamp from an authority proves the signature was made while the
// certificate was valid. So a signature by a certificate that has expired is
// accepted only with a timestamp that is itself checked all the way: the
// authority signed it, the authority's certificate chains to a trusted root as
// of that moment, and it covers this signature and falls inside the
// certificate's validity.

// tstInfo is the part of an RFC 3161 TSTInfo that is read.
type tstInfo struct {
	Version        int
	Policy         asn1.ObjectIdentifier
	MessageImprint struct {
		HashAlgorithm pkix.AlgorithmIdentifier
		HashedMessage []byte
	}
	SerialNumber *big.Int
	GenTime      time.Time `asn1:"generalized"`
}

// checkTimestamp reports ok when s carries a timestamp that proves its
// signature was made while cert was valid. Otherwise j says why not.
func checkTimestamp(s signer, cert *x509.Certificate, roots *x509.CertPool) (j judgement, ok bool) {
	attrs, err := attributes(s.UnsignedAttrs)
	if err != nil {
		return invalid("the repository's certificate has expired and its timestamp is unreadable"), false
	}
	tokens := findAttr(attrs, oidTimestampToken)
	if len(tokens) == 0 {
		return invalid("the repository's certificate has expired and the signature has no timestamp"), false
	}

	tok, err := parseCMS(tokens[0].FullBytes)
	if err != nil || len(tok.signers) != 1 || len(tok.content) == 0 {
		return invalid("the repository's certificate has expired and its timestamp is unreadable"), false
	}
	tsa := tok.certFor(tok.signers[0].SID)
	if tsa == nil {
		return invalid("the timestamp authority's certificate is not in the timestamp"), false
	}
	if err := verifySigner(tok.signers[0], tsa, tok.content); err != nil {
		return invalid("the timestamp is not validly signed: %v", err), false
	}

	var info tstInfo
	if _, err := asn1.Unmarshal(tok.content, &info); err != nil {
		return invalid("the timestamp is unreadable"), false
	}
	h, hashed := hashOf(info.MessageImprint.HashAlgorithm.Algorithm)
	if !hashed {
		return invalid("the timestamp uses a hash weaker than SHA-256"), false
	}
	hasher := h.New()
	hasher.Write(s.Signature)
	if !equalBytes(hasher.Sum(nil), info.MessageImprint.HashedMessage) {
		return invalid("the timestamp does not cover this signature"), false
	}
	if info.GenTime.Before(cert.NotBefore) || info.GenTime.After(cert.NotAfter) {
		return invalid("the signature was timestamped outside its certificate's validity"), false
	}

	if roots == nil {
		roots = embeddedTimestampRoots()
	}
	intermediates := x509.NewCertPool()
	for _, c := range tok.certs {
		if c != tsa {
			intermediates.AddCert(c)
		}
	}
	if _, err := tsa.Verify(x509.VerifyOptions{
		Roots:         roots,
		Intermediates: intermediates,
		CurrentTime:   info.GenTime,
		KeyUsages:     []x509.ExtKeyUsage{x509.ExtKeyUsageTimeStamping},
	}); err != nil {
		return invalid("the timestamp authority's certificate does not chain to a trusted root"), false
	}
	return judgement{}, true
}
