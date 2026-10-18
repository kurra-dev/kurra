package oci

import (
	"sync"
	"time"
)

// A manifest's registry signature and its build attestation are judged one
// after the other, and each looks for the same signature image and the same
// referrers. The reads are kept for a short while so the second does not repeat
// the first. Only an answer the registry gave is kept, never a failure to get
// one, so a registry that was briefly down is asked again.
const (
	sigMemoTTL = 30 * time.Second
	sigMemoMax = 512
)

type sigMemo struct {
	mu      sync.Mutex
	entries map[string]*sigEntry
}

// sigEntry is what is known about one manifest's signatures. Its lock is held
// while a read is made, so two callers of one manifest make it once.
type sigEntry struct {
	mu       sync.Mutex
	at       time.Time
	image    *imageLookup
	refs     *refLookup
	bundles  *bundleLookup
	notation *notationLookup
}

// entry returns the entry for key, a fresh one when there is none or it has
// expired.
func (m *sigMemo) entry(key string, now time.Time) *sigEntry {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.entries == nil {
		m.entries = map[string]*sigEntry{}
	}
	if e, ok := m.entries[key]; ok && now.Sub(e.at) < sigMemoTTL {
		return e
	}
	if len(m.entries) >= sigMemoMax {
		for k, e := range m.entries {
			if now.Sub(e.at) >= sigMemoTTL {
				delete(m.entries, k)
			}
		}
		if len(m.entries) >= sigMemoMax {
			m.entries = map[string]*sigEntry{}
		}
	}
	e := &sigEntry{at: now}
	m.entries[key] = e
	return e
}
