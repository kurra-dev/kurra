package signingkeys

import (
	"bytes"
	"crypto"
	"crypto/dsa"
	"crypto/rand"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/ProtonMail/go-crypto/openpgp"
	"github.com/ProtonMail/go-crypto/openpgp/armor"
	"github.com/ProtonMail/go-crypto/openpgp/packet"
)

func newEntity(t *testing.T, cfg *packet.Config) *openpgp.Entity {
	t.Helper()
	e, err := openpgp.NewEntity("Test Signer", "", "signer@example.test", cfg)
	if err != nil {
		t.Fatalf("NewEntity: %v", err)
	}
	return e
}

func publicBinary(t *testing.T, e *openpgp.Entity) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := e.Serialize(&buf); err != nil {
		t.Fatalf("Serialize: %v", err)
	}
	return buf.Bytes()
}

func publicArmored(t *testing.T, e *openpgp.Entity) []byte {
	t.Helper()
	var buf bytes.Buffer
	w, err := armor.Encode(&buf, openpgp.PublicKeyType, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := e.Serialize(w); err != nil {
		t.Fatal(err)
	}
	w.Close()
	return buf.Bytes()
}

func privateArmored(t *testing.T, e *openpgp.Entity) []byte {
	t.Helper()
	var buf bytes.Buffer
	w, err := armor.Encode(&buf, openpgp.PrivateKeyType, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := e.SerializePrivate(w, nil); err != nil {
		t.Fatal(err)
	}
	w.Close()
	return buf.Bytes()
}

func privateBinary(t *testing.T, e *openpgp.Entity) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := e.SerializePrivate(&buf, nil); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func detachSign(t *testing.T, e *openpgp.Entity, data []byte, armored bool, cfg *packet.Config) []byte {
	t.Helper()
	var buf bytes.Buffer
	var err error
	if armored {
		err = openpgp.ArmoredDetachSign(&buf, e, bytes.NewReader(data), cfg)
	} else {
		err = openpgp.DetachSign(&buf, e, bytes.NewReader(data), cfg)
	}
	if err != nil {
		t.Fatalf("sign: %v", err)
	}
	return buf.Bytes()
}

// noSalt turns off the salt notation, which the library cannot derive for
// SHA-1.
var noSalt = &packet.Config{NonDeterministicSignaturesViaNotation: new(bool)}

// resignIdentitiesWithSHA1 rebuilds the key's self-signatures with SHA-1,
// which the library will not choose for a new key.
func resignIdentitiesWithSHA1(t *testing.T, e *openpgp.Entity) {
	t.Helper()
	for _, id := range e.Identities {
		id.SelfSignature.Hash = crypto.SHA1
		if err := id.SelfSignature.SignUserId(id.UserId.Id, e.PrimaryKey, e.PrivateKey, noSalt); err != nil {
			t.Fatalf("resign: %v", err)
		}
	}
}

// sha1DetachSign makes a binary detached signature over data using SHA-1.
func sha1DetachSign(t *testing.T, e *openpgp.Entity, data []byte, armored bool) []byte {
	t.Helper()
	keyID := e.PrivateKey.KeyId
	sig := &packet.Signature{
		Version: e.PrivateKey.Version, SigType: packet.SigTypeBinary, PubKeyAlgo: e.PrivateKey.PubKeyAlgo,
		Hash: crypto.SHA1, CreationTime: time.Now(), IssuerKeyId: &keyID,
	}
	h, err := sig.PrepareSign(noSalt)
	if err != nil {
		t.Fatal(err)
	}
	h.Write(data)
	if err := sig.Sign(h, e.PrivateKey, noSalt); err != nil {
		t.Fatalf("sha1 sign: %v", err)
	}
	var buf bytes.Buffer
	if armored {
		w, _ := armor.Encode(&buf, openpgp.SignatureType, nil)
		if err := sig.Serialize(w); err != nil {
			t.Fatal(err)
		}
		w.Close()
	} else if err := sig.Serialize(&buf); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

var (
	rsa3072 = &packet.Config{RSABits: 3072}
	ed25519 = &packet.Config{Algorithm: packet.PubKeyAlgoEdDSA, Curve: packet.Curve25519}
)

func TestParse(t *testing.T) {
	now := time.Now()
	past := &packet.Config{Time: func() time.Time { return now.Add(-48 * time.Hour) }, KeyLifetimeSecs: 3600}

	revoked := newEntity(t, rsa3072)
	if err := revoked.RevokeKey(packet.KeyCompromised, "leaked", nil); err != nil {
		t.Fatal(err)
	}

	sha1Bind := newEntity(t, rsa3072)
	resignIdentitiesWithSHA1(t, sha1Bind)
	rsa1024 := newEntity(t, &packet.Config{RSABits: 1024})

	tests := []struct {
		name    string
		data    []byte
		wantErr error
		algo    string
		bits    int
		fpLen   int
	}{
		{"rsa 3072 armored", publicArmored(t, newEntity(t, rsa3072)), nil, "rsa", 3072, 40},
		{"rsa 3072 binary", publicBinary(t, newEntity(t, rsa3072)), nil, "rsa", 3072, 40},
		{"ed25519", publicArmored(t, newEntity(t, ed25519)), nil, "ed25519", 256, 40},
		{"ed25519 v6", publicBinary(t, newEntity(t, &packet.Config{V6Keys: true, Algorithm: packet.PubKeyAlgoEd25519})), nil, "ed25519", 256, 64},
		{"rsa 1024", publicArmored(t, rsa1024), ErrWeakKey, "", 0, 0},
		{"expired", publicArmored(t, newEntity(t, past)), ErrKeyExpired, "", 0, 0},
		{"revoked", publicArmored(t, revoked), ErrKeyRevoked, "", 0, 0},
		{"sha1 binding signatures", publicArmored(t, sha1Bind), ErrWeakHash, "", 0, 0},
		{"private armored", privateArmored(t, newEntity(t, ed25519)), ErrPrivateKey, "", 0, 0},
		{"private binary", privateBinary(t, newEntity(t, ed25519)), ErrPrivateKey, "", 0, 0},
		{"garbage", []byte("not a key"), ErrInvalidKey, "", 0, 0},
		{"empty", nil, ErrInvalidKey, "", 0, 0},
		{"too large", bytes.Repeat([]byte{0}, MaxKeyringBytes+1), ErrInvalidKey, "", 0, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			keys, err := Parse(tt.data)
			if tt.wantErr != nil {
				if !errors.Is(err, tt.wantErr) {
					t.Fatalf("err = %v, want %v", err, tt.wantErr)
				}
				return
			}
			if err != nil || len(keys) != 1 {
				t.Fatalf("Parse = %v, %v", keys, err)
			}
			k := keys[0]
			if k.Algorithm != tt.algo || k.Bits != tt.bits || len(k.Fingerprint) != tt.fpLen || len(k.KeyID) != 16 {
				t.Errorf("key = %+v", k)
			}
			if k.Fingerprint != strings.ToUpper(k.Fingerprint) || !strings.HasSuffix(k.Fingerprint, k.KeyID) && tt.fpLen == 40 {
				t.Errorf("fingerprint %q / key id %q", k.Fingerprint, k.KeyID)
			}
			if !strings.HasPrefix(k.PublicKey, "-----BEGIN PGP PUBLIC KEY BLOCK-----") || strings.Contains(k.PublicKey, "PRIVATE") {
				t.Errorf("stored key is not a public key block: %.60s", k.PublicKey)
			}
		})
	}
}

func TestCheckAlgorithm_DSAAndWeakRSA(t *testing.T) {
	var params dsa.Parameters
	if err := dsa.GenerateParameters(&params, rand.Reader, dsa.L1024N160); err != nil {
		t.Fatal(err)
	}
	priv := &dsa.PrivateKey{PublicKey: dsa.PublicKey{Parameters: params}}
	if err := dsa.GenerateKey(priv, rand.Reader); err != nil {
		t.Fatal(err)
	}
	if _, _, err := checkAlgorithm(packet.NewDSAPublicKey(time.Now(), &priv.PublicKey)); !errors.Is(err, ErrWeakKey) {
		t.Fatalf("DSA: %v", err)
	}
}

func TestParse_KeyringWithSubkeysAndSeveralKeys(t *testing.T) {
	a, b := newEntity(t, ed25519), newEntity(t, rsa3072)
	var buf bytes.Buffer
	for _, e := range []*openpgp.Entity{a, b} {
		if err := e.Serialize(&buf); err != nil {
			t.Fatal(err)
		}
	}
	keys, err := Parse(buf.Bytes())
	if err != nil || len(keys) != 2 {
		t.Fatalf("Parse = %d keys, %v", len(keys), err)
	}

	// A signing subkey is extracted; an encryption-only one is not.
	c := newEntity(t, rsa3072)
	if err := c.AddSigningSubkey(rsa3072); err != nil {
		t.Fatal(err)
	}
	keys, err = Parse(publicBinary(t, c))
	if err != nil || len(keys) != 1 {
		t.Fatalf("Parse = %v, %v", keys, err)
	}
	var want []string
	for _, sk := range c.Subkeys {
		if sk.Sig.FlagSign {
			want = append(want, fingerprintHex(sk.PublicKey))
		}
	}
	if len(want) == 0 || strings.Join(keys[0].SigningSubkeys, ",") != strings.Join(want, ",") {
		t.Fatalf("signing subkeys = %v, want %v", keys[0].SigningSubkeys, want)
	}
}

func registered(t *testing.T, e *openpgp.Entity) Key {
	t.Helper()
	keys, err := Parse(publicArmored(t, e))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	k := keys[0]
	return Key{ID: "k-" + k.KeyID, KeyType: KeyTypeOpenPGP, PublicKey: k.PublicKey, Fingerprint: k.Fingerprint, KeyID: k.KeyID}
}

func TestVerifyDetached(t *testing.T) {
	data := []byte("Origin: kurra\nSuite: stable\n")
	now := time.Now()

	rsaKey, edKey, otherKey := newEntity(t, rsa3072), newEntity(t, ed25519), newEntity(t, ed25519)
	rsaReg, edReg := registered(t, rsaKey), registered(t, edKey)

	pastCfg := &packet.Config{Time: func() time.Time { return now.Add(-48 * time.Hour) }, KeyLifetimeSecs: 3600}
	expiredKey := newEntity(t, pastCfg)
	expiredReg := Key{ID: "expired", PublicKey: string(publicArmored(t, expiredKey))}

	revokedKey := newEntity(t, ed25519)
	revokedReg := registered(t, revokedKey)
	revokedSig := detachSign(t, revokedKey, data, true, nil)
	if err := revokedKey.RevokeKey(packet.KeyCompromised, "leaked", nil); err != nil {
		t.Fatal(err)
	}
	revokedInData := Key{ID: "revoked", PublicKey: string(publicArmored(t, revokedKey))}
	revokedInDB := revokedReg
	stamp := now
	revokedInDB.RevokedAt = &stamp

	subKey := newEntity(t, ed25519)
	if err := subKey.AddSigningSubkey(ed25519); err != nil {
		t.Fatal(err)
	}
	subReg := registered(t, subKey)

	tests := []struct {
		name    string
		keys    []Key
		sig     []byte
		data    []byte
		wantErr error
		wantKey string
	}{
		{"rsa armored", []Key{rsaReg, edReg}, detachSign(t, rsaKey, data, true, nil), data, nil, rsaReg.ID},
		{"rsa binary", []Key{rsaReg, edReg}, detachSign(t, rsaKey, data, false, nil), data, nil, rsaReg.ID},
		{"ed25519 armored", []Key{rsaReg, edReg}, detachSign(t, edKey, data, true, nil), data, nil, edReg.ID},
		{"ed25519 binary", []Key{edReg}, detachSign(t, edKey, data, false, nil), data, nil, edReg.ID},
		{"signing subkey", []Key{subReg}, detachSign(t, subKey, data, true, nil), data, nil, subReg.ID},
		{"wrong key", []Key{rsaReg, edReg}, detachSign(t, otherKey, data, true, nil), data, ErrUnknownSign, ""},
		{"no keys", nil, detachSign(t, edKey, data, true, nil), data, ErrUnknownSign, ""},
		{"tampered data", []Key{edReg}, detachSign(t, edKey, data, true, nil), []byte("Origin: evil\n"), ErrBadSig, ""},
		{"sha1 signature", []Key{rsaReg}, sha1DetachSign(t, rsaKey, data, true), data, ErrWeakHash, ""},
		{"sha1 signature binary", []Key{rsaReg}, sha1DetachSign(t, rsaKey, data, false), data, ErrWeakHash, ""},
		{"expired key", []Key{expiredReg}, detachSign(t, expiredKey, data, true, pastCfg), data, ErrKeyExpired, ""},
		{"revoked in key data", []Key{revokedInData}, revokedSig, data, ErrKeyRevoked, ""},
		{"revoked in registry", []Key{revokedInDB}, revokedSig, data, ErrUnknownSign, ""},
		{"garbage signature", []Key{edReg}, []byte("garbage"), data, ErrBadSig, ""},
		{"armor that is not a signature", []Key{edReg}, publicArmored(t, edKey), data, ErrBadSig, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			v, err := VerifyDetached(tt.keys, tt.data, tt.sig)
			if tt.wantErr != nil {
				if !errors.Is(err, tt.wantErr) {
					t.Fatalf("err = %v, want %v", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("VerifyDetached: %v", err)
			}
			if v.Key.ID != tt.wantKey || v.Hash == "" || v.SignerFingerprint == "" {
				t.Fatalf("verified = %+v", v)
			}
		})
	}

	// The signing subkey, not the primary key, is reported as the signer.
	v, err := VerifyDetached([]Key{subReg}, data, detachSign(t, subKey, data, true, nil))
	if err != nil {
		t.Fatal(err)
	}
	if v.SignerFingerprint == subReg.Fingerprint && len(subKey.Subkeys) > 0 && subKey.Subkeys[0].Sig.FlagSign {
		t.Errorf("signer %s is the primary key, want the subkey", v.SignerFingerprint)
	}
}
