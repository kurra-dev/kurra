package rpm

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/sha512"
	"errors"
	"io"
	"net/http"
	"os"
	"sync"

	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/signingkeys"
)

// A repository can sign its repomd.xml (repomd.xml.asc, the repo_gpgcheck of
// dnf). repomd.xml lists the checksum of the primary metadata, and the primary
// metadata lists the checksum of every package, so a repomd.xml that verifies
// against a key the tenant registered vouches for the packages it reaches.
// That holds for a package that carries no signature of its own, and it counts
// against a package that does, when the package is not the one listed.

// repomdSignature is whether the repository publishes a signature for its
// repomd.xml, as far as it could be read.
type repomdSignature int

const (
	signatureAbsent repomdSignature = iota
	signaturePresent
	signatureUnreadable
)

// repomdSig is a repomd.xml's detached signature, read once on first use and
// shared by every copy of the index it belongs to.
type repomdSig struct {
	mu    sync.Mutex
	read  bool
	state repomdSignature
	asc   []byte
}

// get returns the signature, calling load to read it the first time. A read
// that failed is not kept, so the next package tries again.
func (s *repomdSig) get(load func() (repomdSignature, []byte)) (repomdSignature, []byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.read {
		state, asc := load()
		if state == signatureUnreadable {
			return state, nil
		}
		s.state, s.asc, s.read = state, asc, true
	}
	return s.state, s.asc
}

// armoredSignature is how a detached signature in repomd.xml.asc begins.
var armoredSignature = []byte("-----BEGIN PGP SIGNATURE-----")

// readRepomdSignature reads repodata/repomd.xml.asc. A body that is not an
// armored signature (a CDN's page for a file it does not have, answered 200) is
// no signature, not a bad one.
func (a *Adapter) readRepomdSignature(ctx context.Context, cred *registry.Credential) (repomdSignature, []byte) {
	res, err := a.FetchMetadata(ctx, registry.Artifact{Ecosystem: "rpm", Path: "repodata/repomd.xml.asc"}, cred, "")
	switch {
	case err != nil:
		return signatureUnreadable, nil
	case res.StatusCode == http.StatusOK:
		if !bytes.HasPrefix(bytes.TrimSpace(res.Body), armoredSignature) {
			return signatureAbsent, nil
		}
		return signaturePresent, res.Body
	case res.StatusCode == http.StatusNotFound || res.StatusCode == http.StatusGone:
		return signatureAbsent, nil
	}
	return signatureUnreadable, nil
}

// indexOutcome is what the repository's signed repomd.xml says about one
// package.
type indexOutcome int

const (
	// indexNoOpinion: the repository publishes no signature, it could not be
	// read, it is by a key the mirror does not hold, or the chain from
	// repomd.xml to the package is not complete.
	indexNoOpinion indexOutcome = iota
	// indexVouches: a verified repomd.xml reaches exactly this package.
	indexVouches
	// indexRefutes: repomd.xml does not match its signature, or the package is
	// not the one the verified metadata lists.
	indexRefutes
)

// judgeIndex says what the repository's signed index says about the package at
// content.Path, and for a verified chain the key that signed repomd.xml. reason
// explains a refusal.
func (a *Adapter) judgeIndex(ctx context.Context, art registry.Artifact, content registry.ContentFile, keys []signingkeys.Key) (outcome indexOutcome, signer, reason string) {
	if a.Client == nil || a.Upstream == "" || !ValidPath(art.Path) {
		return indexNoOpinion, "", "" // not bound to a repository
	}
	var cred *registry.Credential
	if content.Credential != nil {
		c, err := content.Credential(ctx)
		if err != nil {
			return indexNoOpinion, "", ""
		}
		cred = c
	}
	idx, err := a.primaryRecords(ctx, cred, art.Path)
	if err != nil {
		return indexNoOpinion, "", ""
	}
	state, asc := idx.sig.get(func() (repomdSignature, []byte) { return a.readRepomdSignature(ctx, cred) })
	if state != signaturePresent {
		return indexNoOpinion, "", ""
	}

	ver, err := signingkeys.VerifyDetached(keys, idx.repomd, asc)
	if err != nil && !errors.Is(err, signingkeys.ErrUnknownSign) {
		// The repository may have been republished since repomd.xml was read,
		// which leaves the signature of one and the text of the other. Only a
		// pair read together that still does not verify is held against it.
		ver, err = a.verifyFresh(ctx, cred, keys, idx.repomd)
	}
	switch {
	case errors.Is(err, errStaleRepomd), errors.Is(err, signingkeys.ErrUnknownSign):
		return indexNoOpinion, "", ""
	case err != nil:
		return indexRefutes, "", "the repository's repomd.xml does not match its signature"
	}

	// The chain needs a checksum at each step; a link without one proves
	// nothing about the next.
	rec, listed := idx.packages[art.Path]
	if !idx.listsChecksum || !idx.matchesList || !listed || rec.sum.alg == 0 {
		return indexNoOpinion, "", ""
	}
	s256, s512, err := fileSums(content.Path)
	if err != nil {
		return indexNoOpinion, "", ""
	}
	if !rec.sum.matches(s256, s512) {
		return indexRefutes, "", "the package differs from the one the signed repository metadata lists"
	}
	return indexVouches, ver.SignerFingerprint, ""
}

// errStaleRepomd means the repomd.xml remembered is no longer the repository's,
// or the current one could not be read, so it cannot be judged.
var errStaleRepomd = errors.New("rpm: repomd.xml changed since it was read")

// verifyFresh reads repomd.xml and its signature again, together, and verifies
// them. It is errStaleRepomd when repomd.xml is no longer the text remembered.
func (a *Adapter) verifyFresh(ctx context.Context, cred *registry.Credential, keys []signingkeys.Key, remembered []byte) (signingkeys.Verified, error) {
	res, err := a.FetchMetadata(ctx, registry.Artifact{Ecosystem: "rpm", Path: "repodata/repomd.xml"}, cred, "")
	if err != nil || res.StatusCode != http.StatusOK || !bytes.Equal(res.Body, remembered) {
		return signingkeys.Verified{}, errStaleRepomd
	}
	state, asc := a.readRepomdSignature(ctx, cred)
	if state != signaturePresent {
		return signingkeys.Verified{}, errStaleRepomd
	}
	return signingkeys.VerifyDetached(keys, res.Body, asc)
}

// withIndex folds what the signed repomd.xml says into own, the result of
// judging the package by its own signature. joins is false when own is a
// failure to read the package, which the index cannot repair.
func (a *Adapter) withIndex(ctx context.Context, art registry.Artifact, content registry.ContentFile, keys []signingkeys.Key, own registry.Verification, joins bool) registry.Verification {
	if !joins {
		return own
	}
	outcome, signer, reason := a.judgeIndex(ctx, art, content, keys)
	switch outcome {
	case indexRefutes:
		return registry.Verification{State: registry.VerificationInvalid, Scheme: own.Scheme, Reason: reason}
	case indexVouches:
		if own.State != registry.VerificationVerified {
			return registry.Verification{State: registry.VerificationVerified, Scheme: own.Scheme, KeyID: signer}
		}
	}
	return own
}

func fileSums(path string) (s256, s512 []byte, err error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, nil, err
	}
	defer func() { _ = f.Close() }()
	h256, h512 := sha256.New(), sha512.New()
	if _, err := io.Copy(io.MultiWriter(h256, h512), f); err != nil {
		return nil, nil, err
	}
	return h256.Sum(nil), h512.Sum(nil), nil
}
