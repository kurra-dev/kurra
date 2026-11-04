package registry

import (
	"crypto/sha256"
	"encoding/hex"
	"sync"
	"time"
)

// IndexMemo remembers what an adapter read from a repository's index, briefly.
// An index is large and answers for every package of its directory, so the
// publish times of versions first seen in a burst share one read. Safe for
// concurrent use; the zero value is not usable, build one with NewIndexMemo.
type IndexMemo[T any] struct {
	ttl          time.Duration
	refreshAfter time.Duration
	max          int
	mu           sync.Mutex
	entries      map[string]indexMemoEntry[T]
}

type indexMemoEntry[T any] struct {
	value   T
	loaded  time.Time
	expires time.Time
}

// NewIndexMemo returns a memo that keeps up to max values for ttl each. A
// value that lacks what a caller wants (see Get) is read again once it is
// refreshAfter old.
func NewIndexMemo[T any](ttl, refreshAfter time.Duration, max int) *IndexMemo[T] {
	m := &IndexMemo[T]{ttl: ttl, refreshAfter: refreshAfter, max: max, entries: map[string]indexMemoEntry[T]{}}
	allMemosMu.Lock()
	allMemos = append(allMemos, m)
	allMemosMu.Unlock()
	return m
}

var (
	allMemosMu sync.Mutex
	allMemos   []interface{ reset() }
)

func (m *IndexMemo[T]) reset() {
	m.mu.Lock()
	defer m.mu.Unlock()
	clear(m.entries)
}

// ForgetIndexMemos empties every IndexMemo of the process. Memos are keyed by
// upstream URL, and a test's fake upstream is often given the loopback port
// of the one the previous test closed: tests that read an index through a fake
// call it on cleanup, so the next test never sees their entries.
func ForgetIndexMemos() {
	allMemosMu.Lock()
	defer allMemosMu.Unlock()
	for _, m := range allMemos {
		m.reset()
	}
}

// Get returns the value remembered under key, or calls load and remembers what
// it returns. A load that fails is not remembered.
//
// has says whether a remembered value holds what the caller is after (nil: it
// always does). A value that does not is read again if it is at least
// refreshAfter old, because the index may have gained what is missing since it
// was read: an answer of "not listed" from a stale index must not stand for a
// package published after it, which is exactly the one a minimum age is about.
// Within refreshAfter the remembered value is returned as it is, so a request
// for something that does not exist cannot make the index be read over and over.
func (m *IndexMemo[T]) Get(key string, has func(T) bool, load func() (T, error)) (T, error) {
	m.mu.Lock()
	if e, ok := m.entries[key]; ok && time.Now().Before(e.expires) {
		if has == nil || has(e.value) || time.Since(e.loaded) < m.refreshAfter {
			m.mu.Unlock()
			return e.value, nil
		}
	}
	m.mu.Unlock()

	v, err := load()
	if err != nil {
		var zero T
		return zero, err
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	now := time.Now()
	if _, replacing := m.entries[key]; !replacing && len(m.entries) >= m.max {
		for k, e := range m.entries {
			if !now.Before(e.expires) {
				delete(m.entries, k)
			}
		}
		for k := range m.entries {
			if len(m.entries) < m.max {
				break
			}
			delete(m.entries, k)
		}
	}
	m.entries[key] = indexMemoEntry[T]{value: v, loaded: now, expires: now.Add(m.ttl)}
	return v, nil
}

// MemoKey is a key for an IndexMemo value that depends on which upstream and
// which credential read it, so that what a credential could read is never
// answered to a request without it. cred may be nil. The credential is hashed,
// not kept.
func MemoKey(upstream, path string, cred *Credential) string {
	who := "anonymous"
	if cred != nil {
		sum := sha256.Sum256([]byte(cred.Scheme + "\x00" + cred.Token + "\x00" + cred.Username + "\x00" + cred.Password))
		who = hex.EncodeToString(sum[:])
	}
	return upstream + "\x00" + path + "\x00" + who
}
