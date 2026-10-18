package fixture

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/pem"
	"sync"
)

var (
	cosignKeyOnce        sync.Once
	cosignGood, cosignNo *ecdsa.PrivateKey
)

// cosignKeys are the two cosign key pairs the suite signs images with: the one
// a mirror is given, and one it is not. They are derived from fixed seeds so
// the test and the fixture, which are different processes, agree on them.
func cosignKeys() (good, other *ecdsa.PrivateKey) {
	cosignKeyOnce.Do(func() {
		make := func(seed string) *ecdsa.PrivateKey {
			scalar := sha256.Sum256([]byte("conformance cosign key " + seed))
			k, err := ecdsa.ParseRawPrivateKey(elliptic.P256(), scalar[:])
			if err != nil {
				panic(err)
			}
			return k
		}
		cosignGood, cosignNo = make("good"), make("other")
	})
	return cosignGood, cosignNo
}

// CosignPublicKey is the PEM public key, the cosign.pub of a key pair, that a
// mirror is given to check the images signed with the suite's key.
func CosignPublicKey() string {
	good, _ := cosignKeys()
	der, err := x509.MarshalPKIXPublicKey(&good.PublicKey)
	if err != nil {
		panic(err)
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der}))
}

// cosignSign signs payload as cosign does with a key: ASN.1 DER ECDSA over its
// SHA-256.
func cosignSign(key *ecdsa.PrivateKey, payload []byte) []byte {
	sum := sha256.Sum256(payload)
	sig, err := ecdsa.SignASN1(rand.Reader, key, sum[:])
	if err != nil {
		panic(err)
	}
	return sig
}
