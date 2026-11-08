package oci

import (
	"context"
	"sync"

	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/signingkeys"
)

// signerIsActive reports whether a lineage record's stored signer (a key
// fingerprint) is still one of the registry's currently-active keys. A lineage
// entry outlives the key that made it, so it must be re-checked against the
// live key set on every fill; a revoked key vouches for nothing. See
// the 2026-10-18 security audit Finding 7.
func signerIsActive(signer string, keys []signingkeys.Key) bool {
	for _, k := range keys {
		if k.Fingerprint == signer {
			return true
		}
	}
	return false
}

// Lineage remembers which manifests a verified index lists, so a manifest with
// no signature of its own can inherit the verification of the signed index that
// names it. cosign signs a multi-platform image's index, not each platform's
// manifest, and a client pulls the index first and then each manifest it needs
// by digest. The index lists those digests, so a signature over the index
// vouches for exactly those bytes.
//
// It is keyed by registry, which belongs to one tenant, so a record is never
// shared across tenants. An index can be signed two ways, keylessly (the build
// attestation) and with a registered key (the registry signature), and a child
// is vouched for by each separately: a kind says which.
type Lineage interface {
	// NoteChildren records that parent, an index in repo verified in the way
	// kind says, lists children.
	NoteChildren(ctx context.Context, registryID, repo string, kind LineageKind, parent SignedIndex, children []string) error
	// SignedParent returns the index, verified in the way kind says, that lists
	// child in repo.
	SignedParent(ctx context.Context, registryID, repo string, kind LineageKind, child string) (parent SignedIndex, ok bool, err error)
}

// SignedIndex is a verified index as its children inherit it: who signed it,
// and for a build attestation where and how its certificate says it was built,
// so a child shows the same provenance.
type SignedIndex struct {
	Digest     string
	Signer     string
	Provenance *registry.Provenance
}

// LineageKind is how a signed index was verified.
type LineageKind string

const (
	// LineageAttestation is a keyless cosign signature, judged as the build
	// attestation.
	LineageAttestation LineageKind = "attestation"
	// LineageSignature is a key-based cosign signature, judged as the registry
	// signature.
	LineageSignature LineageKind = "signature"
	// LineageNotation is a Notation signature. It is kept apart from
	// LineageSignature so a Notation check never inherits a cosign-vouched
	// child and vice versa — the two schemes have independent key sets, and a
	// key revoked under one must not keep vouching through the other. See
	// the 2026-10-18 security audit Finding 7.
	LineageNotation LineageKind = "notation"
)

// maxIndexChildren bounds how many entries of one index are remembered.
const maxIndexChildren = 1024

// MemoryLineage is a Lineage held in memory: for tests, and for a process with
// no database.
type MemoryLineage struct {
	mu sync.Mutex
	m  map[string]SignedIndex
}

// NewMemoryLineage returns an empty MemoryLineage.
func NewMemoryLineage() *MemoryLineage { return &MemoryLineage{m: map[string]SignedIndex{}} }

func lineageKey(registryID, repo string, kind LineageKind, child string) string {
	return registryID + "\x00" + repo + "\x00" + string(kind) + "\x00" + child
}

// NoteChildren implements Lineage.
func (l *MemoryLineage) NoteChildren(_ context.Context, registryID, repo string, kind LineageKind, parent SignedIndex, children []string) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, c := range children {
		l.m[lineageKey(registryID, repo, kind, c)] = parent
	}
	return nil
}

// SignedParent implements Lineage.
func (l *MemoryLineage) SignedParent(_ context.Context, registryID, repo string, kind LineageKind, child string) (SignedIndex, bool, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	p, ok := l.m[lineageKey(registryID, repo, kind, child)]
	return p, ok, nil
}
