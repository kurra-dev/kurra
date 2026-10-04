package signingkeys

import (
	"bytes"
	"crypto"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/ProtonMail/go-crypto/openpgp"
	"github.com/ProtonMail/go-crypto/openpgp/armor"
	"github.com/ProtonMail/go-crypto/openpgp/clearsign"
	pgperrors "github.com/ProtonMail/go-crypto/openpgp/errors"
	"github.com/ProtonMail/go-crypto/openpgp/packet"
)

// Why a key or signature is refused.
var (
	ErrInvalidKey  = errors.New("signingkeys: not a usable public key")
	ErrPrivateKey  = errors.New("signingkeys: private key material is not accepted")
	ErrKeyExpired  = errors.New("signingkeys: key is expired")
	ErrKeyRevoked  = errors.New("signingkeys: key is revoked")
	ErrWeakKey     = errors.New("signingkeys: key algorithm or size is too weak")
	ErrWeakHash    = errors.New("signingkeys: SHA-1, MD5 and RIPEMD-160 signatures are not accepted")
	ErrUnknownSign = errors.New("signingkeys: signed by a key that is not registered")
	ErrBadSig      = errors.New("signingkeys: signature does not verify")
)

const (
	minRSABits = 2048
	// MaxKeyringBytes bounds the keyring Parse reads.
	MaxKeyringBytes = 256 << 10
	// MaxKeysPerKeyring bounds how many primary keys one keyring may hold.
	MaxKeysPerKeyring = 20
)

// ParsedKey is a validated primary key ready to register.
type ParsedKey struct {
	// KeyType is KeyTypeOpenPGP or KeyTypeRSA; empty means OpenPGP.
	KeyType     string
	Fingerprint string
	KeyID       string
	Algorithm   string
	Bits        int
	CreatedAt   time.Time
	ExpiresAt   *time.Time
	// PublicKey is the armored public key with its identities and
	// subkeys, re-serialized from the parsed key so nothing else the
	// caller sent is kept.
	PublicKey string
	// SigningSubkeys are the fingerprints of the signing-capable subkeys
	// that are neither revoked nor expired. A signature by one of them
	// verifies against this key.
	SigningSubkeys []string
}

// Parse reads an armored or binary public keyring and returns every primary
// key in it. It refuses the whole keyring on private key material, a
// revoked or expired key, RSA below 2048 bits, DSA or any other algorithm
// that is not RSA, ECDSA or EdDSA, and binding signatures made with SHA-1,
// MD5 or RIPEMD-160.
func Parse(data []byte) ([]ParsedKey, error) {
	return parseAt(data, time.Now())
}

func parseAt(data []byte, now time.Time) ([]ParsedKey, error) {
	if len(data) > MaxKeyringBytes {
		return nil, fmt.Errorf("%w: keyring is larger than %d bytes", ErrInvalidKey, MaxKeyringBytes)
	}
	bin := data
	if bytes.HasPrefix(bytes.TrimSpace(data), []byte("-----BEGIN")) {
		block, err := armor.Decode(bytes.NewReader(data))
		if err != nil {
			return nil, fmt.Errorf("%w: %v", ErrInvalidKey, err)
		}
		if block.Type == openpgp.PrivateKeyType {
			return nil, ErrPrivateKey
		}
		if block.Type != openpgp.PublicKeyType {
			return nil, fmt.Errorf("%w: expected a public key block, got %q", ErrInvalidKey, block.Type)
		}
		if bin, err = io.ReadAll(io.LimitReader(block.Body, MaxKeyringBytes+1)); err != nil {
			return nil, fmt.Errorf("%w: %v", ErrInvalidKey, err)
		}
		if len(bin) > MaxKeyringBytes {
			return nil, fmt.Errorf("%w: keyring is larger than %d bytes", ErrInvalidKey, MaxKeyringBytes)
		}
	}
	if err := rejectSecretPackets(bin); err != nil {
		return nil, err
	}

	entities, err := openpgp.ReadKeyRing(bytes.NewReader(bin))
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidKey, err)
	}
	if len(entities) == 0 {
		return nil, fmt.Errorf("%w: no keys found", ErrInvalidKey)
	}
	if len(entities) > MaxKeysPerKeyring {
		return nil, fmt.Errorf("%w: more than %d keys in one keyring", ErrInvalidKey, MaxKeysPerKeyring)
	}
	out := make([]ParsedKey, 0, len(entities))
	for _, e := range entities {
		pk, err := parseEntity(e, now)
		if err != nil {
			return nil, err
		}
		out = append(out, pk)
	}
	return out, nil
}

// rejectSecretPackets fails on any secret key or secret subkey packet.
func rejectSecretPackets(bin []byte) error {
	r := packet.NewReader(bytes.NewReader(bin))
	for {
		p, err := r.Next()
		if err == io.EOF {
			return nil
		}
		var unsupported pgperrors.UnsupportedError
		if errors.As(err, &unsupported) {
			continue
		}
		if err != nil {
			return fmt.Errorf("%w: %v", ErrInvalidKey, err)
		}
		if _, ok := p.(*packet.PrivateKey); ok {
			return ErrPrivateKey
		}
	}
}

func parseEntity(e *openpgp.Entity, now time.Time) (ParsedKey, error) {
	if e.PrivateKey != nil {
		return ParsedKey{}, ErrPrivateKey
	}
	self, ident := e.PrimarySelfSignature()
	if self == nil {
		return ParsedKey{}, fmt.Errorf("%w: no valid self-signature", ErrInvalidKey)
	}
	if e.Revoked(now) || (ident != nil && ident.Revoked(now)) {
		return ParsedKey{}, ErrKeyRevoked
	}
	if e.PrimaryKey.KeyExpired(self, now) {
		return ParsedKey{}, ErrKeyExpired
	}
	algorithm, bits, err := checkAlgorithm(e.PrimaryKey)
	if err != nil {
		return ParsedKey{}, err
	}
	if err := checkBindingHashes(e); err != nil {
		return ParsedKey{}, err
	}

	var subkeys []string
	for _, sk := range e.Subkeys {
		if sk.Sig == nil || !sk.Sig.FlagsValid || !sk.Sig.FlagSign {
			continue
		}
		if _, _, err := checkAlgorithm(sk.PublicKey); err != nil {
			return ParsedKey{}, err
		}
		if sk.Revoked(now) || sk.PublicKey.KeyExpired(sk.Sig, now) {
			continue
		}
		subkeys = append(subkeys, fingerprintHex(sk.PublicKey))
	}

	var buf bytes.Buffer
	w, err := armor.Encode(&buf, openpgp.PublicKeyType, nil)
	if err != nil {
		return ParsedKey{}, err
	}
	if err := e.Serialize(w); err != nil {
		return ParsedKey{}, fmt.Errorf("%w: %v", ErrInvalidKey, err)
	}
	if err := w.Close(); err != nil {
		return ParsedKey{}, err
	}

	pk := ParsedKey{
		KeyType:        KeyTypeOpenPGP,
		Fingerprint:    fingerprintHex(e.PrimaryKey),
		KeyID:          strings.ToUpper(fmt.Sprintf("%016x", e.PrimaryKey.KeyId)),
		Algorithm:      algorithm,
		Bits:           bits,
		CreatedAt:      e.PrimaryKey.CreationTime.UTC(),
		PublicKey:      buf.String(),
		SigningSubkeys: subkeys,
	}
	if self.KeyLifetimeSecs != nil && *self.KeyLifetimeSecs != 0 {
		exp := e.PrimaryKey.CreationTime.Add(time.Duration(*self.KeyLifetimeSecs) * time.Second).UTC()
		pk.ExpiresAt = &exp
	}
	return pk, nil
}

func fingerprintHex(pk *packet.PublicKey) string {
	return strings.ToUpper(fmt.Sprintf("%x", pk.Fingerprint))
}

// checkAlgorithm accepts RSA of at least 2048 bits, ECDSA and EdDSA, and
// names the algorithm.
func checkAlgorithm(pk *packet.PublicKey) (string, int, error) {
	bits, err := pk.BitLength()
	if err != nil {
		return "", 0, fmt.Errorf("%w: %v", ErrInvalidKey, err)
	}
	switch pk.PubKeyAlgo {
	case packet.PubKeyAlgoRSA, packet.PubKeyAlgoRSASignOnly:
		if bits < minRSABits {
			return "", 0, fmt.Errorf("%w: RSA key is %d bits, the minimum is %d", ErrWeakKey, bits, minRSABits)
		}
		return "rsa", int(bits), nil
	case packet.PubKeyAlgoECDSA:
		curve, err := pk.Curve()
		if err != nil {
			return "", 0, fmt.Errorf("%w: %v", ErrInvalidKey, err)
		}
		return "ecdsa-" + strings.ToLower(string(curve)), int(bits), nil
	case packet.PubKeyAlgoEdDSA, packet.PubKeyAlgoEd25519:
		return "ed25519", 256, nil
	case packet.PubKeyAlgoEd448:
		return "ed448", 456, nil
	case packet.PubKeyAlgoDSA:
		return "", 0, fmt.Errorf("%w: DSA keys are not accepted", ErrWeakKey)
	default:
		return "", 0, fmt.Errorf("%w: public key algorithm %d is not accepted for signing", ErrWeakKey, pk.PubKeyAlgo)
	}
}

// checkBindingHashes refuses a key whose self-signatures or subkey binding
// signatures use a weak hash.
func checkBindingHashes(e *openpgp.Entity) error {
	sigs := []*packet.Signature{e.SelfSignature}
	for _, id := range e.Identities {
		sigs = append(sigs, id.SelfSignature)
	}
	for _, sk := range e.Subkeys {
		sigs = append(sigs, sk.Sig)
	}
	for _, s := range sigs {
		if s != nil && !hashAllowed(s.Hash) {
			return fmt.Errorf("%w: a key binding signature uses %s", ErrWeakHash, s.Hash)
		}
	}
	return nil
}

func hashAllowed(h crypto.Hash) bool {
	switch h {
	case crypto.SHA256, crypto.SHA384, crypto.SHA512, crypto.SHA3_256, crypto.SHA3_512:
		return true
	}
	return false
}

// Verified says which registered key a signature verified against.
type Verified struct {
	Key Key
	// SignerFingerprint is the key that made the signature: the primary
	// key's fingerprint, or a signing subkey's.
	SignerFingerprint string
	Hash              string
}

// VerifyDetached checks a detached signature over data against the
// registered keys and returns the key it verified against. sig may be
// armored (apt Release.gpg) or binary (Terraform .sig). Revoked registered
// keys are ignored; keys that are expired or revoked inside their own
// OpenPGP data, and signatures made with SHA-1, MD5 or RIPEMD-160, are
// refused.
func VerifyDetached(keys []Key, data, sig []byte) (Verified, error) {
	return verifyDetachedAt(time.Now(), keys, bytes.NewReader(data), sig)
}

// VerifyDetachedReader is VerifyDetached for signed data too large to hold in
// memory: it reads data once, to the end.
func VerifyDetachedReader(keys []Key, data io.Reader, sig []byte) (Verified, error) {
	return verifyDetachedAt(time.Now(), keys, data, sig)
}

// loadRing reads the registered keys that are not revoked, and maps each
// primary fingerprint back to its registered key.
func loadRing(keys []Key) (openpgp.EntityList, map[string]Key) {
	var ring openpgp.EntityList
	byPrimary := map[string]Key{}
	for _, k := range keys {
		if k.RevokedAt != nil || k.KeyType == KeyTypeRSA {
			continue
		}
		es, err := openpgp.ReadArmoredKeyRing(strings.NewReader(k.PublicKey))
		if err != nil || len(es) != 1 {
			continue
		}
		ring = append(ring, es[0])
		byPrimary[fingerprintHex(es[0].PrimaryKey)] = k
	}
	return ring, byPrimary
}

// ErrNotClearSigned is returned by VerifyClearSigned for a document that is
// not exactly one cleartext signed message.
var ErrNotClearSigned = errors.New("signingkeys: not a single cleartext signed message")

// VerifyClearSigned checks a cleartext signed document (apt's InRelease)
// against the registered keys and returns the signed text and the key it
// verified against. The document must start with the signed message header
// and end with its signature: text before or after the block is refused, as
// apt refuses it, so nothing unsigned can ride along. The returned text has
// its dash escaping removed and trailing whitespace of each line stripped,
// which is what the signature covers; compare it with the original document
// through those same rules, not byte for byte. The same key and hash
// policy as VerifyDetached applies.
func VerifyClearSigned(keys []Key, document []byte) (text []byte, v Verified, err error) {
	return verifyClearSignedAt(time.Now(), keys, document)
}

func verifyClearSignedAt(now time.Time, keys []Key, document []byte) ([]byte, Verified, error) {
	ring, byPrimary := loadRing(keys)
	if len(ring) == 0 {
		return nil, Verified{}, ErrUnknownSign
	}
	if !bytes.HasPrefix(document, []byte("-----BEGIN PGP SIGNED MESSAGE-----")) {
		return nil, Verified{}, fmt.Errorf("%w: it does not start with a signed message block", ErrNotClearSigned)
	}
	block, rest := clearsign.Decode(document)
	if block == nil {
		return nil, Verified{}, fmt.Errorf("%w: no signed message block", ErrNotClearSigned)
	}
	if len(bytes.TrimSpace(rest)) != 0 {
		return nil, Verified{}, fmt.Errorf("%w: text follows the signature", ErrNotClearSigned)
	}
	v, err := verifyReader(now, ring, byPrimary, bytes.NewReader(block.Bytes), block.ArmoredSignature.Body)
	if err != nil {
		return nil, Verified{}, err
	}
	return block.Plaintext, v, nil
}

func verifyDetachedAt(now time.Time, keys []Key, data io.Reader, sig []byte) (Verified, error) {
	ring, byPrimary := loadRing(keys)
	if len(ring) == 0 {
		return Verified{}, ErrUnknownSign
	}

	var body io.Reader = bytes.NewReader(sig)
	if bytes.HasPrefix(bytes.TrimSpace(sig), []byte("-----BEGIN")) {
		block, err := armor.Decode(bytes.NewReader(sig))
		if err != nil || block.Type != openpgp.SignatureType {
			return Verified{}, fmt.Errorf("%w: not an armored signature", ErrBadSig)
		}
		body = block.Body
	}
	return verifyReader(now, ring, byPrimary, data, body)
}

// verifyReader checks the binary signature in sig over data against ring.
func verifyReader(now time.Time, ring openpgp.EntityList, byPrimary map[string]Key, data, body io.Reader) (Verified, error) {
	s, signer, err := openpgp.VerifyDetachedSignature(ring, data, body, &packet.Config{Time: func() time.Time { return now }})
	switch {
	case errors.Is(err, pgperrors.ErrKeyRevoked):
		return Verified{}, ErrKeyRevoked
	case errors.Is(err, pgperrors.ErrKeyExpired):
		return Verified{}, ErrKeyExpired
	case errors.Is(err, pgperrors.ErrUnknownIssuer):
		return Verified{}, ErrUnknownSign
	case err != nil:
		return Verified{}, fmt.Errorf("%w: %v", ErrBadSig, err)
	}
	if !hashAllowed(s.Hash) {
		return Verified{}, fmt.Errorf("%w: signature uses %s", ErrWeakHash, s.Hash)
	}

	out := Verified{Key: byPrimary[fingerprintHex(signer.PrimaryKey)], SignerFingerprint: fingerprintHex(signer.PrimaryKey), Hash: s.Hash.String()}
	if s.IssuerKeyId != nil && *s.IssuerKeyId != signer.PrimaryKey.KeyId {
		for _, sk := range signer.Subkeys {
			if sk.PublicKey.KeyId == *s.IssuerKeyId {
				out.SignerFingerprint = fingerprintHex(sk.PublicKey)
			}
		}
	}
	return out, nil
}
