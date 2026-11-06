package homebrewpackage

import (
	"crypto"
	"crypto/rsa"
	"crypto/sha512"
	"crypto/x509"
	_ "embed"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"strings"
)

// homebrewKeyPEM is the public key brew verifies its API files with, as brew
// ships it (Library/Homebrew/api/homebrew-1.pem).
//
//go:embed homebrew-1.pem
var homebrewKeyPEM []byte

const homebrewKeyID = "homebrew-1"

var homebrewKey = mustParseKey(homebrewKeyPEM)

func mustParseKey(b []byte) *rsa.PublicKey {
	block, _ := pem.Decode(b)
	if block == nil {
		panic("homebrewpackage: no PEM block in homebrew-1.pem")
	}
	k, err := x509.ParsePKIXPublicKey(block.Bytes)
	if err != nil {
		panic("homebrewpackage: " + err.Error())
	}
	rk, ok := k.(*rsa.PublicKey)
	if !ok {
		panic("homebrewpackage: homebrew-1.pem is not an RSA key")
	}
	return rk
}

// ErrSignature wraps every reason VerifyJWS refuses a file.
var ErrSignature = errors.New("homebrew metadata signature")

type jwsFile struct {
	Payload    *string `json:"payload"`
	Signatures []struct {
		Protected string `json:"protected"`
		Header    struct {
			Kid string `json:"kid"`
		} `json:"header"`
		Signature string `json:"signature"`
	} `json:"signatures"`
}

type jwsHeader struct {
	Alg string `json:"alg"`
	B64 *bool  `json:"b64"`
}

// VerifyJWS checks a Homebrew .jws.json file as brew does and returns its
// payload: the signature with key id homebrew-1 must be PS512 (SHA-512, salt
// the hash's length) over the protected header and the unencoded payload
// (b64 false), under the key brew ships.
func VerifyJWS(body []byte) ([]byte, error) {
	var f jwsFile
	if err := json.Unmarshal(body, &f); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrSignature, err)
	}
	if f.Payload == nil {
		return nil, fmt.Errorf("%w: no payload", ErrSignature)
	}
	for _, s := range f.Signatures {
		if s.Header.Kid != homebrewKeyID {
			continue
		}
		raw, err := urlsafeDecode(s.Protected)
		if err != nil {
			return nil, fmt.Errorf("%w: protected header: %v", ErrSignature, err)
		}
		var h jwsHeader
		if err := json.Unmarshal(raw, &h); err != nil || h.Alg != "PS512" || h.B64 == nil || *h.B64 {
			return nil, fmt.Errorf("%w: not a PS512 signature over an unencoded payload", ErrSignature)
		}
		sig, err := urlsafeDecode(s.Signature)
		if err != nil {
			return nil, fmt.Errorf("%w: signature: %v", ErrSignature, err)
		}
		digest := sha512.Sum512([]byte(s.Protected + "." + *f.Payload))
		if err := rsa.VerifyPSS(homebrewKey, crypto.SHA512, digest[:], sig, &rsa.PSSOptions{SaltLength: rsa.PSSSaltLengthEqualsHash}); err != nil {
			return nil, fmt.Errorf("%w: %v", ErrSignature, err)
		}
		return []byte(*f.Payload), nil
	}
	return nil, fmt.Errorf("%w: no %s signature", ErrSignature, homebrewKeyID)
}

// urlsafeDecode decodes base64url with or without padding, as brew's
// urlsafe_decode64 does: Homebrew pads its signatures.
func urlsafeDecode(s string) ([]byte, error) {
	return base64.RawURLEncoding.DecodeString(strings.TrimRight(s, "="))
}
