package rpmheader

import (
	"bytes"
	"encoding/base64"
	"errors"
	"fmt"
	"io"

	"github.com/ProtonMail/go-crypto/openpgp"
	"github.com/ProtonMail/go-crypto/openpgp/packet"
	rpmutils "github.com/sassoftware/go-rpmutils"
)

// Signature header tags carrying OpenPGP signatures (rpm rpmtag.h).
const (
	TagDSA     = 267  // v4, header only
	TagRSA     = 268  // v4, header only
	TagOpenPGP = 278  // v6, header only, base64 string array
	TagPGP     = 1002 // v3, header + payload
	TagGPG     = 1005 // v3, header + payload
)

var (
	// ErrUnsigned is returned by Verify for an rpm with no signature.
	ErrUnsigned = errors.New("rpm is not signed")
	// ErrSignature wraps every signature Verify could not verify.
	ErrSignature = errors.New("rpm signature verification failed")
)

// Signature is one OpenPGP signature from the signature header.
type Signature struct {
	Tag         int
	HeaderOnly  bool
	KeyID       uint64
	Fingerprint []byte
	Algorithm   packet.PublicKeyAlgorithm
	// Err is set when the packet doesn't parse, e.g. a v3 signature
	// packet (CentOS 7 and older), which go-crypto doesn't read.
	Err error
	// Signer is set by Verify.
	Signer *openpgp.Entity
	// Raw is the OpenPGP signature packet (base64-decoded for OPENPGP).
	Raw []byte
}

func signatures(hdr *rpmutils.RpmHeader) []Signature {
	var out []Signature
	for _, tag := range []int{TagDSA, TagRSA} {
		if b, err := hdr.GetBytes(tag); err == nil {
			out = append(out, parseSignature(tag, b))
		} else if !isNoSuchTag(err) {
			out = append(out, Signature{Tag: tag, HeaderOnly: true, Err: err})
		}
	}
	if encoded, err := hdr.GetStrings(TagOpenPGP); err == nil {
		for _, s := range encoded {
			b, err := base64.StdEncoding.DecodeString(s)
			if err != nil {
				out = append(out, Signature{Tag: TagOpenPGP, HeaderOnly: true, Err: err})
				continue
			}
			out = append(out, parseSignature(TagOpenPGP, b))
		}
	} else if !isNoSuchTag(err) {
		out = append(out, Signature{Tag: TagOpenPGP, HeaderOnly: true, Err: err})
	}
	for _, tag := range []int{TagPGP, TagGPG} {
		// go-rpmutils addresses signature-header tags >= 1000 as 16384+tag.
		if b, err := hdr.GetBytes(16384 + tag); err == nil {
			out = append(out, parseSignature(tag, b))
		} else if !isNoSuchTag(err) {
			out = append(out, Signature{Tag: tag, Err: err})
		}
	}
	return out
}

func parseSignature(tag int, raw []byte) Signature {
	s := Signature{Tag: tag, HeaderOnly: tag != TagPGP && tag != TagGPG, Raw: raw}
	pr := packet.NewReader(bytes.NewReader(raw))
	p, err := pr.Next()
	if err != nil {
		s.Err = err
		return s
	}
	sig, ok := p.(*packet.Signature)
	if !ok {
		s.Err = errors.New("not an OpenPGP signature packet")
		return s
	}
	if _, err := pr.Next(); err != io.EOF {
		s.Err = errors.New("trailing data after the OpenPGP signature packet")
		return s
	}
	if sig.IssuerKeyId != nil {
		s.KeyID = *sig.IssuerKeyId
	}
	s.Fingerprint = sig.IssuerFingerprint
	if s.KeyID == 0 && len(s.Fingerprint) == 0 {
		s.Err = errors.New("OpenPGP signature names no issuer")
	}
	s.Algorithm = sig.PubKeyAlgo
	return s
}

// Verify checks every signature in the rpm against keyring and fails
// closed: ErrUnsigned when there is none, ErrSignature when any one is
// unparseable, from an unknown key, or invalid.
//
// Header-only signatures, including v6 OPENPGP ones, are verified here
// over the main header bytes; go-rpmutils' Verify fails on every v6
// package (it needs the obsolete PAYLOADDIGESTALGO tag) and never reads
// OPENPGP. It is used only for v3 header+payload signatures.
func Verify(r io.ReaderAt, size int64, keyring openpgp.EntityList) ([]Signature, error) {
	p, err := Parse(r, size)
	if err != nil {
		return nil, err
	}
	if len(p.Signatures) == 0 {
		return nil, ErrUnsigned
	}
	sigs := p.Signatures
	payloadSigned := false
	for i := range sigs {
		s := &sigs[i]
		if s.Err != nil {
			return nil, fmt.Errorf("%w: tag %d: %v", ErrSignature, s.Tag, s.Err)
		}
		if !s.HeaderOnly {
			payloadSigned = true
			continue
		}
		header := io.NewSectionReader(r, p.HeaderStart, p.HeaderEnd-p.HeaderStart)
		_, signer, err := openpgp.VerifyDetachedSignature(keyring, header, bytes.NewReader(s.Raw), nil)
		if err != nil {
			return nil, fmt.Errorf("%w: tag %d key %016X: %v", ErrSignature, s.Tag, s.KeyID, err)
		}
		s.Signer = signer
	}
	if payloadSigned {
		if err := verifyPayloadSignatures(r, size, keyring, sigs); err != nil {
			return nil, err
		}
	}
	return sigs, nil
}

func verifyPayloadSignatures(r io.ReaderAt, size int64, keyring openpgp.EntityList, sigs []Signature) (err error) {
	defer func() {
		if rec := recover(); rec != nil {
			err = fmt.Errorf("%w: malformed rpm", ErrSignature)
		}
	}()
	_, verified, err := rpmutils.Verify(io.NewSectionReader(r, 0, size), keyring)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrSignature, err)
	}
	for i := range sigs {
		if sigs[i].HeaderOnly {
			continue
		}
		for _, v := range verified {
			if !v.HeaderOnly && v.KeyId == sigs[i].KeyID && v.Signer != nil {
				sigs[i].Signer = v.Signer
			}
		}
		if sigs[i].Signer == nil {
			return fmt.Errorf("%w: tag %d key %016X: not verified", ErrSignature, sigs[i].Tag, sigs[i].KeyID)
		}
	}
	return nil
}
