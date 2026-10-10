package nuget

import (
	"context"
	"crypto"
	"crypto/sha256"
	"crypto/x509"
	"encoding/asn1"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"math/big"
	"os"
	"strings"
	"time"

	"github.com/kurra-dev/kurra/internal/registry"
)

// A NuGet feed can sign every package it serves: a repository signature, kept
// in the package as .signature.p7s. A package its author signed carries the
// repository's signature as a countersignature on the author's. Either way the
// repository's certificate is one the feed publishes, and that list is what is
// trusted here, as it is for NuGet's own client.

var _ registry.ContentVerifier = (*Adapter)(nil)

// VerifiesContent implements registry.ContentVerifier: a feed signs the
// packages themselves, not its other documents.
func (a *Adapter) VerifiesContent(art registry.Artifact) bool {
	return strings.HasSuffix(strings.ToLower(art.Path), ".nupkg")
}

// VerificationScheme implements registry.ContentVerifier.
func (a *Adapter) VerificationScheme() string { return registry.SchemeSignature }

// VerifyContent implements registry.ContentVerifier.
func (a *Adapter) VerifyContent(ctx context.Context, _ registry.Artifact, content registry.ContentFile) registry.Verification {
	v := registry.Verification{Scheme: registry.SchemeSignature}
	unverifiable := func(reason string) registry.Verification {
		v.State, v.Reason = registry.VerificationUnverifiable, reason
		return v
	}

	res, err := a.resources(ctx)
	if err != nil {
		return unverifiable("the feed's service index could not be read")
	}
	if res.RepositorySignatures == "" {
		v.State = registry.VerificationNotApplicable
		return v
	}
	certs, err := a.repositoryCerts(ctx, res.RepositorySignatures)
	if err != nil {
		return unverifiable("the feed's repository certificates could not be read")
	}

	f, err := os.Open(content.Path)
	if err != nil {
		return unverifiable("the package could not be read to check it")
	}
	defer func() { _ = f.Close() }()
	st, err := f.Stat()
	if err != nil {
		return unverifiable("the package could not be read to check it")
	}
	pkg, err := openSignedPackage(f, st.Size())
	switch {
	case errors.Is(err, ErrNoSignature):
		v.State, v.Reason = registry.VerificationUnsigned, "the package carries no repository signature"
		return v
	case err != nil:
		return unverifiable("the package's layout is not one its signature can be checked against")
	}

	now := time.Now()
	if a.Now != nil {
		now = a.Now()
	}
	roots := a.TimestampRoots
	out := judgePackage(pkg, certs.fingerprints, now, roots)
	v.State, v.KeyID, v.Reason = out.state, out.keyID, out.reason
	return v
}

// judgement is what judgePackage found.
type judgement struct {
	state  registry.VerificationState
	keyID  string
	reason string
}

func invalid(format string, args ...any) judgement {
	return judgement{state: registry.VerificationInvalid, reason: fmt.Sprintf(format, args...)}
}

// judgePackage decides whether pkg carries a signature by one of the pinned
// repository certificates over exactly this package. roots is where a
// timestamp authority's certificate must chain to; nil means the system's.
func judgePackage(pkg *signedPackage, pinned map[string]bool, now time.Time, roots *x509.CertPool) judgement {
	c, err := parseCMS(pkg.signature)
	if err != nil {
		return invalid("the signature file is not a valid signature: %v", err)
	}
	if len(c.signers) != 1 {
		return invalid("the signature file does not have exactly one signer")
	}

	// The signature covers a hash of the package as it was before signing.
	h, covered, err := signedHash(c.content)
	if err != nil {
		return invalid("%v", err)
	}
	hasher := h.New()
	if err := pkg.writeUnsignedContent(hasher); err != nil {
		return judgement{state: registry.VerificationUnverifiable, reason: "the package could not be read to check it"}
	}
	if !equalBytes(hasher.Sum(nil), covered) {
		return invalid("the package differs from what was signed")
	}

	primary := c.signers[0]
	pAttrs, err := attributes(primary.SignedAttrs)
	if err != nil {
		return invalid("the signature file is not a valid signature")
	}

	repo, repoContent := primary, c.content
	if !primary.isRepository(pAttrs) {
		// An author's signature: it must hold on its own, and the repository's
		// is a countersignature on it.
		author := c.certFor(primary.SID)
		if author == nil {
			return invalid("the signer's certificate is not in the signature file")
		}
		if err := verifySigner(primary, author, c.content); err != nil {
			return invalid("the author's signature is not valid: %v", err)
		}
		counter, ok := repositoryCountersignature(primary)
		if !ok {
			return judgement{state: registry.VerificationUnsigned, reason: "the package is signed by its author but carries no repository signature"}
		}
		repo, repoContent = counter, primary.Signature
	}

	cert := c.certFor(repo.SID)
	if cert == nil {
		return invalid("the repository's certificate is not in the signature file")
	}
	sum := sha256.Sum256(cert.Raw)
	fp := hex.EncodeToString(sum[:])
	if !pinned[fp] {
		return invalid("the repository signature was made with a certificate the feed does not publish")
	}
	if err := verifySigner(repo, cert, repoContent); err != nil {
		return invalid("the repository's signature is not valid: %v", err)
	}
	if now.Before(cert.NotBefore) || now.After(cert.NotAfter) {
		if j, ok := checkTimestamp(repo, cert, roots); !ok {
			return j
		}
	}
	return judgement{state: registry.VerificationVerified, keyID: "sha256:" + fp}
}

// repositoryCountersignature finds the countersignature a repository made on
// the author's signature.
func repositoryCountersignature(author signer) (signer, bool) {
	attrs, err := attributes(author.UnsignedAttrs)
	if err != nil {
		return signer{}, false
	}
	for _, v := range findAttr(attrs, oidCounterSig) {
		var s signer
		if _, err := asn1.Unmarshal(v.FullBytes, &s); err != nil {
			continue
		}
		sAttrs, err := attributes(s.SignedAttrs)
		if err == nil && s.isRepository(sAttrs) {
			return s, true
		}
	}
	return signer{}, false
}

// signedHash reads "Version:1", then "<hash algorithm OID>-Hash:<base64>", from
// the signed content.
func signedHash(content []byte) (crypto.Hash, []byte, error) {
	for line := range strings.SplitSeq(string(content), "\n") {
		oid, b64, ok := strings.Cut(strings.TrimSpace(line), "-Hash:")
		if !ok {
			continue
		}
		var alg asn1.ObjectIdentifier
		for part := range strings.SplitSeq(oid, ".") {
			n, ok := new(big.Int).SetString(part, 10)
			if !ok || !n.IsInt64() {
				return 0, nil, errors.New("the signed content names an unreadable hash algorithm")
			}
			alg = append(alg, int(n.Int64()))
		}
		h, ok := hashOf(alg)
		if !ok {
			return 0, nil, errors.New("the signed content uses a hash weaker than SHA-256")
		}
		sum, err := base64.StdEncoding.DecodeString(b64)
		if err != nil {
			return 0, nil, errors.New("the signed content has an unreadable hash")
		}
		return h, sum, nil
	}
	return 0, nil, errors.New("the signed content states no hash")
}

func equalBytes(a, b []byte) bool {
	if len(a) != len(b) {
		return false
	}
	var d byte
	for i := range a {
		d |= a[i] ^ b[i]
	}
	return d == 0
}
