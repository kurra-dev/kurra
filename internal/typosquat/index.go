package typosquat

import (
	"sync"
)

// PopularityIndex is the fast-path's in-memory reference list of known-
// popular package names, one snapshot per ecosystem — see
// docs/squatting.md's "Local caching strategy" section. Safe for
// concurrent use: reads take only a read lock, and Refresh swaps in an
// entirely new per-ecosystem snapshot under the write lock, so a refresh
// never blocks or partially-mutates a concurrent lookup.
type PopularityIndex struct {
	mu         sync.RWMutex
	byEco      map[string]*ecosystemIndex
	targetRank int
}

// DefaultTargetRank is how many of an ecosystem's most popular names a name is
// compared with as a possible imitation. Squatters aim at the packages everyone
// installs, and against thousands of names an ordinary package is a few edits
// from one at random, so the rest of a list only vouches for its names: a name
// that is on it is never taken for a lookalike of another.
const DefaultTargetRank = 500

// IndexOption configures NewPopularityIndex.
type IndexOption func(*PopularityIndex)

// WithTargetRank sets how many of each list's first names are compared with as
// imitation targets (see DefaultTargetRank); 0 or less means all of them.
func WithTargetRank(n int) IndexOption {
	return func(idx *PopularityIndex) { idx.targetRank = n }
}

// ecosystemIndex is one ecosystem's built snapshot: an exact-name set
// for the O(1) common case, a skeleton->canonical-name map for
// homoglyph/leetspeak matching, and names bucketed by exact length so a
// fuzzy lookup only scans candidates that could possibly be within the
// caller's distance bound — see bucketing note on Candidates.
type ecosystemIndex struct {
	exact      map[string]bool
	bySkeleton map[string]string
	byLength   map[int][]string
}

// NewPopularityIndex builds an index from a fixed set of popular names
// per ecosystem — see LoadEmbeddedSeed for kurra's shipped seed data.
func NewPopularityIndex(names map[string][]string, opts ...IndexOption) *PopularityIndex {
	idx := &PopularityIndex{byEco: make(map[string]*ecosystemIndex, len(names)), targetRank: DefaultTargetRank}
	for _, opt := range opts {
		opt(idx)
	}
	for eco, list := range names {
		idx.byEco[eco] = buildEcosystemIndex(eco, list, idx.targetRank)
	}
	return idx
}

// buildEcosystemIndex indexes names, most popular first, under their Normalize
// form, so a request is compared with each popular package by the name the
// registry knows it by. Every name is in the exact set; the first targetRank
// (all, when it is not positive) are also what a lookalike is matched against.
func buildEcosystemIndex(ecosystem string, names []string, targetRank int) *ecosystemIndex {
	ei := &ecosystemIndex{
		exact:      make(map[string]bool, len(names)),
		bySkeleton: make(map[string]string, len(names)),
		byLength:   make(map[int][]string),
	}
	rank := 0
	for _, raw := range names {
		n := Normalize(ecosystem, raw)
		if n == "" || ei.exact[n] {
			continue
		}
		ei.exact[n] = true
		rank++
		if targetRank > 0 && rank > targetRank {
			continue
		}
		l := len([]rune(n))
		ei.byLength[l] = append(ei.byLength[l], n)
		if sk := Skeleton(n); ei.bySkeleton[sk] == "" {
			ei.bySkeleton[sk] = n
		}
	}
	return ei
}

// Has reports whether the index holds any popular names for ecosystem. For one
// it does not, every lookup finds nothing, which says nothing about a name.
func (idx *PopularityIndex) Has(ecosystem string) bool {
	idx.mu.RLock()
	defer idx.mu.RUnlock()
	ei := idx.byEco[ecosystem]
	return ei != nil && len(ei.exact) > 0
}

// Contains reports whether name is a known-popular package in ecosystem,
// however it is written (see Normalize).
func (idx *PopularityIndex) Contains(ecosystem, name string) bool {
	return idx.containsNormalized(ecosystem, Normalize(ecosystem, name))
}

// containsNormalized is Contains for a name already passed through Normalize.
func (idx *PopularityIndex) containsNormalized(ecosystem, normalized string) bool {
	idx.mu.RLock()
	defer idx.mu.RUnlock()
	ei := idx.byEco[ecosystem]
	if ei == nil {
		return false
	}
	return ei.exact[normalized]
}

// SkeletonMatch looks up skeleton (see Skeleton) against ecosystem's
// popular names, returning the canonical popular name it collides with,
// if any.
func (idx *PopularityIndex) SkeletonMatch(ecosystem, skeleton string) (string, bool) {
	idx.mu.RLock()
	defer idx.mu.RUnlock()
	ei := idx.byEco[ecosystem]
	if ei == nil {
		return "", false
	}
	n, ok := ei.bySkeleton[skeleton]
	return n, ok
}

// Candidates returns every popular name in ecosystem whose length is
// within maxDistance of len(name) — a necessary (not sufficient)
// condition for DamerauLevenshtein(name, candidate) <= maxDistance,
// since one edit changes length by at most one. Bucketing by exact
// length rather than, say, a shared prefix is deliberate: a
// transposition or substitution can change the first character, and a
// tighter filter risks a false negative, which this feature can't
// afford — see docs/squatting.md.
func (idx *PopularityIndex) Candidates(ecosystem, name string, maxDistance int) []string {
	idx.mu.RLock()
	defer idx.mu.RUnlock()
	ei := idx.byEco[ecosystem]
	if ei == nil {
		return nil
	}
	n := len([]rune(name))
	var out []string
	for l := n - maxDistance; l <= n+maxDistance; l++ {
		out = append(out, ei.byLength[l]...)
	}
	return out
}

// SameLength returns the popular names in ecosystem with exactly
// len(name) characters — the strict subset both bit-squat and keyboard-
// proximity substitution checks need, since both only make sense
// between equal-length strings. Bucketed by rune count, so a bitsquat
// candidate list for a name containing non-ASCII runes is only
// approximate (IsBitSquat's own byte-wise length check is the real
// guard) — bitsquatting is inherently an ASCII-byte-level attack in
// practice, so this doesn't lose real coverage.
func (idx *PopularityIndex) SameLength(ecosystem, name string) []string {
	idx.mu.RLock()
	defer idx.mu.RUnlock()
	ei := idx.byEco[ecosystem]
	if ei == nil {
		return nil
	}
	return ei.byLength[len(name)]
}

// Refresh atomically replaces ecosystem's snapshot with one built from
// names — see docs/squatting.md's "Local caching strategy" for the
// intended caller (a periodic job, not built yet).
func (idx *PopularityIndex) Refresh(ecosystem string, names []string) {
	ei := buildEcosystemIndex(ecosystem, names, idx.targetRank)
	idx.mu.Lock()
	idx.byEco[ecosystem] = ei
	idx.mu.Unlock()
}
