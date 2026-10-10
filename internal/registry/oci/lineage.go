package oci

import (
	"context"
	"sync"
)

// Lineage remembers which manifests a verified index lists, so a manifest with
// no signature of its own can inherit the verification of the signed index that
// names it. cosign signs a multi-platform image's index, not each platform's
// manifest, and a client pulls the index first and then each manifest it needs
// by digest. The index lists those digests, so a signature over the index
// vouches for exactly those bytes.
//
// It is keyed by registry, which belongs to one tenant, so a record is never
// shared across tenants.
type Lineage interface {
	// NoteChildren records that parent, a verified index in repo, lists
	// children, and who signed it.
	NoteChildren(ctx context.Context, registryID, repo, parent, signer string, children []string) error
	// SignedParent returns the verified index that lists child in repo.
	SignedParent(ctx context.Context, registryID, repo, child string) (parent, signer string, ok bool, err error)
}

// maxIndexChildren bounds how many entries of one index are remembered.
const maxIndexChildren = 1024

// MemoryLineage is a Lineage held in memory: for tests, and for a process with
// no database.
type MemoryLineage struct {
	mu sync.Mutex
	m  map[string]memoryParent
}

type memoryParent struct{ parent, signer string }

// NewMemoryLineage returns an empty MemoryLineage.
func NewMemoryLineage() *MemoryLineage { return &MemoryLineage{m: map[string]memoryParent{}} }

func lineageKey(registryID, repo, child string) string {
	return registryID + "\x00" + repo + "\x00" + child
}

// NoteChildren implements Lineage.
func (l *MemoryLineage) NoteChildren(_ context.Context, registryID, repo, parent, signer string, children []string) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, c := range children {
		l.m[lineageKey(registryID, repo, c)] = memoryParent{parent: parent, signer: signer}
	}
	return nil
}

// SignedParent implements Lineage.
func (l *MemoryLineage) SignedParent(_ context.Context, registryID, repo, child string) (string, string, bool, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	p, ok := l.m[lineageKey(registryID, repo, child)]
	return p.parent, p.signer, ok, nil
}
