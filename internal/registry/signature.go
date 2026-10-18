package registry

import (
	"context"
	"errors"
	"time"
)

// ErrNoSigningKeys is returned by SigningKeys for an upstream that publishes
// none, as a private registry does.
var ErrNoSigningKeys = errors.New("registry: upstream publishes no signing keys")

// SignatureAdapter is implemented by adapters whose registry signs the
// metadata it publishes (npm's dist.signatures). It backs the enterprise
// registry signature policy; an adapter that does not implement it is simply
// not covered by that policy.
type SignatureAdapter interface {
	Adapter
	// SignatureMetadata names the metadata document that carries art's
	// signatures, without I/O. It is the document DigestAdapter names too,
	// so the signed digest is the one the fetched bytes are held to. ok is
	// false when art is not a package file.
	SignatureMetadata(art Artifact) (metadata Artifact, ok bool)
	// SignedVersion reads art's signed message and signatures out of body,
	// the document SignatureMetadata named. A version with no signatures
	// yields an empty Signatures, not an error.
	SignedVersion(art Artifact, body []byte) (SignedVersion, error)
	// SigningKeys fetches the keys the upstream publishes for verifying its
	// signatures. cred is nil for an anonymous request. A registry that
	// publishes none answers ErrNoSigningKeys.
	SigningKeys(ctx context.Context, art Artifact, cred *Credential) ([]SigningKey, error)
	// KeysExpected reports whether the upstream is known to publish signing
	// keys, as the public registry does. For it, an answer that there are
	// none is a failure rather than a private registry that signs nothing.
	KeysExpected(art Artifact) bool
}

// SignedVersion is what an upstream signed for one artifact.
type SignedVersion struct {
	// Message is the exact bytes the signatures cover.
	Message []byte
	// Signatures are the signatures the upstream attached.
	Signatures []Signature
	// PublishedAt is the version's publish time when the document states it;
	// zero otherwise.
	PublishedAt time.Time
	// Integrity is the subresource-integrity value ("sha512-<base64>", several
	// space-separated allowed) the message names for the file. A signature over
	// it vouches for the stored file only when it names those bytes; empty
	// when the message names none.
	Integrity string
}

// Signature is one signature and the id of the key that made it.
type Signature struct {
	KeyID string
	Sig   []byte
}

// SigningKey is a public key an upstream verifies its signatures with.
type SigningKey struct {
	ID string
	// Algorithm is the registry's own name for the key type, such as
	// "ecdsa-sha2-nistp256".
	Algorithm string
	// PublicKey is the PKIX DER encoding.
	PublicKey []byte
	// Expires is when the key stops signing; zero means it does not expire.
	// Signatures made before then stay valid.
	Expires time.Time
}
