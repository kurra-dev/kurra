package typosquat

import (
	"slices"
	"testing"
)

func testIndex() *PopularityIndex {
	return NewPopularityIndex(map[string][]string{
		"npm": {"requests", "powershell", "chalk", "lodash"},
	})
}

func TestPopularityIndex_Contains(t *testing.T) {
	idx := testIndex()
	if !idx.Contains("npm", "requests") {
		t.Error("expected exact match")
	}
	if !idx.Contains("npm", "REQUESTS") {
		t.Error("expected case-insensitive match")
	}
	if idx.Contains("npm", "reqeusts") {
		t.Error("typo should not be a Contains hit")
	}
	if idx.Contains("pypi", "requests") {
		t.Error("wrong ecosystem should not match")
	}
	if idx.Contains("unknown-ecosystem", "requests") {
		t.Error("unconfigured ecosystem should never match")
	}
}

func TestPopularityIndex_Candidates_NoFalseNegative(t *testing.T) {
	idx := testIndex()
	// "reqeusts" (8 chars) must appear in the candidate set for
	// "requests" (8 chars, same length) at maxDistance 2.
	cands := idx.Candidates("npm", "reqeusts", 2)
	if !slices.Contains(cands, "requests") {
		t.Errorf("expected %q in candidates for %q, got %v", "requests", "reqeusts", cands)
	}

	// A one-character insertion/deletion changes length by 1 — still
	// within the length band for maxDistance 2.
	cands = idx.Candidates("npm", "requestss", 2)
	if !slices.Contains(cands, "requests") {
		t.Errorf("expected %q in candidates for %q, got %v", "requests", "requestss", cands)
	}
}

func TestPopularityIndex_Candidates_ExcludesOutOfBand(t *testing.T) {
	idx := testIndex()
	// "requests" is 8 chars; a 20-char name is far outside any
	// maxDistance-2 length band and must not pull it in.
	cands := idx.Candidates("npm", "a-very-long-unrelated-name", 2)
	if slices.Contains(cands, "requests") {
		t.Errorf("candidate list should not include out-of-length-band names, got %v", cands)
	}
}

func TestPopularityIndex_SkeletonMatch(t *testing.T) {
	idx := testIndex()
	if cand, ok := idx.SkeletonMatch("npm", Skeleton("p0wer-shell")); !ok || cand != "powershell" {
		t.Errorf("SkeletonMatch(p0wer-shell) = (%q, %v), want (powershell, true)", cand, ok)
	}
	if _, ok := idx.SkeletonMatch("npm", Skeleton("totally-unrelated")); ok {
		t.Error("unrelated skeleton should not match")
	}
}

func TestPopularityIndex_SameLength(t *testing.T) {
	idx := testIndex()
	same := idx.SameLength("npm", "chalj") // same length as "chalk"
	if !slices.Contains(same, "chalk") {
		t.Errorf("expected chalk in same-length bucket, got %v", same)
	}
}

func TestPopularityIndex_Refresh(t *testing.T) {
	idx := testIndex()
	if !idx.Contains("npm", "requests") {
		t.Fatal("precondition failed")
	}
	idx.Refresh("npm", []string{"only-this-one"})
	if idx.Contains("npm", "requests") {
		t.Error("Refresh should have replaced the old snapshot entirely")
	}
	if !idx.Contains("npm", "only-this-one") {
		t.Error("Refresh should have installed the new snapshot")
	}
	// Untouched ecosystems are unaffected.
	idx2 := NewPopularityIndex(map[string][]string{"npm": {"a"}, "pypi": {"b"}})
	idx2.Refresh("npm", []string{"c"})
	if !idx2.Contains("pypi", "b") {
		t.Error("Refresh of one ecosystem should not disturb another")
	}
}
